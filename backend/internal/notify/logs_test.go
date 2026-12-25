package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// notifyLogKeys is every line the service logs, with the kind of each value
// (docs/OPERATIONS.md → Data protection (logs)): which push went where, never
// the score in it, the readiness, a device token or an APNs error's free text.
var notifyLogKeys = logcheck.Lines{
	"push decision": {
		"trigger":  logcheck.Enum(triggerScored, triggerMorningCheck, triggerStaleCheck),
		"category": logcheck.Enum(Refresh, model.NotifyMorningScore, model.NotifySyncStale),
		"outcome":  logcheck.Enum(OutcomeSent, OutcomeSkipped, OutcomeDeferred, OutcomeFailed),
		"reason": logcheck.Enum(ReasonAccepted, ReasonAPNsUnconfigured, ReasonNoAccount, ReasonNoDevice,
			ReasonNotToday, ReasonMuted, ReasonQuietHours, ReasonOutsideHours, ReasonNoScore, ReasonNoRecovery,
			ReasonAlreadyClaimed, ReasonPushDisabled, ReasonFlagUnreadable, ReasonNoConsent, ReasonBindingChanged,
			ReasonBindingBusy, ReasonAPNsRefused, ReasonAPNsError, ReasonError, ReasonPaused, ReasonPauseUnknown, ReasonBlocked),
		"day": logcheck.Day,
		"apns": logcheck.StringList(logcheck.Pattern(regexp.MustCompile(
			`^(sandbox|production|unknown):(held|error|[1-5][0-9]{2}(:(` + strings.Join(decisionAPNsReasons, "|") + `))?)$`))),
	},
	"push token dropped": {
		"category": logcheck.Enum(Refresh, model.NotifyMorningScore, model.NotifySessionScored, model.NotifyPR,
			model.NotifySyncStale, model.NotifyActivityScored),
		"env":    logcheck.Enum(apns.Sandbox, apns.Production, "unknown"),
		"status": logcheck.IntBetween(100, 599), "reason": logcheck.Enum(decisionAPNsReasons...),
	},
	"push": {"category": categories, "day": logcheck.Day, "devices": logcheck.Count, "of": logcheck.Count},
	// A device's refusal carries its device_id; the auth probe's (category auth_probe) has an env and no device.
	"apns refused": {"category": logcheck.Enum(model.NotifyMorningScore, model.NotifySessionScored, model.NotifyPR, model.NotifySyncStale,
		Refresh, ProbeCategory), "status": logcheck.IntBetween(100, 599),
		"reason": logcheck.Pattern(apnsReason), "device_id": logcheck.UUID, "env": logcheck.Enum(apns.Sandbox, apns.Production)},
	// The auth probe's answer per environment: status 0 and no reason when APNs did not answer.
	"apns auth": {"env": logcheck.Enum(apns.Sandbox, apns.Production), "status": logcheck.IntBetween(0, 599),
		"reason": logcheck.Pattern(apnsReason), "result": logcheck.Enum(string(apns.AuthOK), string(apns.AuthRefused), string(apns.AuthUnknown))},
	"sync stale":            {"err": logcheck.Text(256)},
	"record send":           {"err": logcheck.Text(256)},
	"record push delivered": {"err": logcheck.Text(256)},
	"drop push token":       {"err": logcheck.Text(256)},
	"refresh push":          {"err": logcheck.Text(256)},
	"push binding changed":  {"category": categories, "device_id": logcheck.UUID},
	"check push binding":    {"err": logcheck.Text(256)},

	// No account and no error text: see accountFree; the error's class or SQLSTATE only (coach.ErrorAttribute).
	"release claim": {"category": categories, "class": logcheck.Enum("timeout", "canceled", "other"),
		"sqlstate": logcheck.Pattern(regexp.MustCompile(`^[0-9A-Z]{5}$`))},
	// D469: the push pause could not be read (nothing claimed or sent); the scope and the error's class only.
	"maintenance state unknown": {"scope": logcheck.Enum(model.ScopePush), "class": logcheck.Enum("timeout", "canceled", "other"),
		"sqlstate": logcheck.Pattern(regexp.MustCompile(`^[0-9A-Z]{5}$`))},
}

// accountFree are the lines that carry no user, request, device or trace. The auth probe's lines are too
// ("apns refused" only with category auth_probe: see isAccountFree).
var accountFree = map[string]bool{"release claim": true, "push decision": true, "push token dropped": true, "apns auth": true,
	"maintenance state unknown": true}

func isAccountFree(msg string, rec map[string]any) bool {
	return accountFree[msg] || (msg == "apns refused" && rec["category"] == ProbeCategory)
}

var (
	notifyStandardKeys = logcheck.Standard("notify")
	categories         = logcheck.Enum(model.NotifyMorningScore, model.NotifySessionScored, model.NotifyPR, model.NotifySyncStale, Refresh)
	apnsReason         = regexp.MustCompile(`^[A-Za-z]{1,64}$`)
)

// logStore fails the writes after a send on demand.
type logStore struct {
	*fakeStore
	failDelivered, failDrop, failSent, failRelease bool
	failCheck                                      string // the token whose binding check fails
}

func (s *logStore) HoldPushBinding(ctx context.Context, userID uuid.UUID, token model.PushToken) (func(), error) {
	if token.Token == s.failCheck {
		return nil, errDB
	}
	return s.fakeStore.HoldPushBinding(ctx, userID, token)
}

var errDB = errors.New("db down")

func (s *logStore) PushDelivered(ctx context.Context, token string) error {
	if s.failDelivered {
		return errDB
	}
	return s.fakeStore.PushDelivered(ctx, token)
}
func (s *logStore) DropPushToken(ctx context.Context, userID uuid.UUID, token model.PushToken, invalidSince time.Time) (bool, error) {
	if s.failDrop {
		return false, errDB
	}
	return s.fakeStore.DropPushToken(ctx, userID, token, invalidSince)
}
func (s *logStore) NotificationSent(ctx context.Context, u uuid.UUID, day, category string, devices int) error {
	if s.failSent {
		return errDB
	}
	return s.fakeStore.NotificationSent(ctx, u, day, category, devices)
}
func (s *logStore) ReleaseNotification(ctx context.Context, u uuid.UUID, day, category string) error {
	if s.failRelease {
		return errDB
	}
	return s.fakeStore.ReleaseNotification(ctx, u, day, category)
}
func (s *logStore) NotificationUndelivered(ctx context.Context, u uuid.UUID, day, category string) error {
	if s.failRelease {
		return errDB
	}
	return s.fakeStore.NotificationUndelivered(ctx, u, day, category)
}

// logAPNs refuses the tokens in refuse with a non-final 403.
type logAPNs struct {
	*fakeAPNs
	refuse map[string]bool
}

func (a *logAPNs) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	if a.refuse[n.Token] {
		return apns.Result{Status: 403, Reason: "InvalidProviderToken"}, nil
	}
	return a.fakeAPNs.Send(ctx, n)
}

// A morning score, a silent refresh and the stale check, with every failure
// path the service logs (a refused push, a pruned token, the writes after a
// send, an unreachable APNs), log which category went to how many devices and
// nothing of the person: not the recovery (82, and 80 in the event), not the
// readiness (78), not a device token. The tokens are built at run time.
func TestNotifyLogsNoHealthValuesOrTokens(t *testing.T) {
	hex := func() string { return strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", "") }
	live, dead, refused := "live"+hex(), "dead"+hex(), "refused"+hex()
	toks := []model.PushToken{
		{DeviceID: uuid.New(), Token: live, Env: apns.Sandbox, Locale: "en"},
		{DeviceID: uuid.New(), Token: dead, Env: apns.Sandbox, Locale: "de"},
		{DeviceID: uuid.New(), Token: refused, Env: apns.Production, Locale: "en"},
	}
	var buf bytes.Buffer
	log := logx.NewWriter(&buf, "notify", slog.LevelDebug)
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, berlin)

	// build a service on the shared fakes: a fresh user, the three tokens
	build := func() (*Service, *logStore, *logAPNs) {
		s, st, ap := service(now, model.NotificationPrefs{})
		st.recipient.Tokens = toks
		ls, la := &logStore{fakeStore: st}, &logAPNs{fakeAPNs: ap, refuse: map[string]bool{refused: true, ProbeToken: true}}
		s.St, s.apns, s.Log = ls, la, log
		return s, ls, la
	}
	// An event's context as cmd/notify builds it: the request and the user. The
	// lines then must not log user_id themselves, or it would be there twice.
	handle := func(s *Service, user uuid.UUID, m events.NotifyMessage) error {
		return s.Handle(logx.WithFields(context.Background(), &logx.Fields{RequestID: uuid.NewString(), UserID: user.String()}), m)
	}

	// 1. everything works, and one device refuses
	s, ls, _ := build()
	ls.failDelivered, ls.failDrop, ls.failSent = true, true, true
	ev := morningEvent("2026-10-19")
	ev.Scored.UserID = ls.recipient.ID
	if err := handle(s, ls.recipient.ID, ev); err != nil {
		t.Fatal(err)
	}
	// 2. APNs down and the release fails
	s, ls, la := build()
	la.down, ls.failRelease = true, true
	ev = morningEvent("2026-10-19")
	ev.Scored.UserID = ls.recipient.ID
	if err := handle(s, ls.recipient.ID, ev); err == nil {
		t.Fatal("APNs unreachable: the event is retried")
	}
	// 3. a refresh to an unreachable APNs
	s, st, la := build()
	la.down = true
	if err := handle(s, st.recipient.ID, events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: "2026-10-19"}}); err == nil {
		t.Fatal("APNs unreachable: the refresh is retried")
	}
	// 4. the stale check to an unreachable APNs, in the loop's context: no user in it
	s, st, la = build()
	la.down = true
	old := now.Add(-21 * time.Hour)
	stale := st.recipient
	stale.LastSample = &old
	st.stale = []store.Recipient{stale}
	if err := s.CheckStale(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 5. a refresh after a handoff of one install, with an unreadable binding on another
	s, ls, _ = build()
	ls.move(live)
	ls.failCheck = refused
	if err := handle(s, ls.recipient.ID, events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: ls.recipient.ID, Day: "2026-10-19"}}); !errors.Is(err, errDB) {
		t.Fatalf("unreadable binding: want a retry, got %v", err)
	}
	// 6. the auth probe, in the loop's context, with both environments' key refused
	s, _, _ = build()
	// The tick's context may carry a request and a user (as an event's does): the probe's lines must not.
	if err := s.CheckAPNsAuth(logx.WithFields(context.Background(), &logx.Fields{RequestID: uuid.NewString(), UserID: uuid.NewString()})); err != nil {
		t.Fatal(err)
	}
	// 7. a morning whose push pause cannot be read (D469): retried, nothing sent, and the line names no account
	s, ls, _ = build()
	s.Pauses = failedPauses
	ev = morningEvent("2026-10-19")
	ev.Scored.UserID = ls.recipient.ID
	if err := handle(s, ls.recipient.ID, ev); err == nil {
		t.Fatal("an unreadable pause state: the event is retried")
	}

	forbid := logcheck.Forbidden{
		Texts:   []string{live, dead, refused},
		Numbers: []float64{82, 78, 80},
	}
	lines, problems := logcheck.Check(buf.String(), notifyStandardKeys, notifyLogKeys, forbid)
	for _, p := range problems {
		t.Error(p)
	}
	// whose it is stays on every line, from the context, except on the lines that name no account (class 8)
	for msg, recs := range lines {
		for _, r := range recs {
			_, ok := r["user_id"].(string)
			if isAccountFree(msg, r) {
				if ok || r["request_id"] != nil || r["client_request_id"] != nil || r["device_id"] != nil ||
					r["route"] != nil || r[logx.TraceKey] != nil || (msg != "push decision" && r["day"] != nil) {
					t.Errorf("%q carries private fields: %v", msg, r)
				}
				continue
			}
			if !ok {
				t.Errorf("%q has no user_id: %v", msg, r)
			}
		}
	}
	// every line the service writes was reached, or the test proves nothing
	for msg := range notifyLogKeys {
		if len(lines[msg]) == 0 {
			t.Errorf("no %q line: the scenario no longer reaches it", msg)
		}
	}
	// the silent refresh goes first and prunes the dead token: the morning
	// alert then reaches one of the two that are left
	if p := lines["push"]; len(p) == 0 || p[0]["category"] != Refresh || p[0]["devices"] != 1.0 || p[0]["of"] != 2.0 {
		t.Errorf("the refresh reached one of two devices: %v", p)
	}
	if r := lines["apns refused"]; len(r) == 0 || r[0]["status"] != 403.0 || r[0]["reason"] != "InvalidProviderToken" ||
		r[0]["device_id"] != toks[2].DeviceID.String() {
		t.Errorf("the refusal names the device by its id: %v", r)
	}
	// the probe's two refusals name an environment and no device; each environment has one auth line
	probes := 0
	for _, r := range lines["apns refused"] {
		if r["category"] == ProbeCategory {
			probes++
			if r["device_id"] != nil || r["env"] == nil || r["reason"] != "InvalidProviderToken" {
				t.Errorf("a probe refusal has an env and no device: %v", r)
			}
		}
	}
	if probes != 2 || len(lines["apns auth"]) != 2 {
		t.Errorf("the probe logs %d refusals and %d auth lines, want 2 and 2", probes, len(lines["apns auth"]))
	}
}

// The checker rejects, for the key it mutates, what these lines could leak.
func TestNotifyLogKindsRejectMutations(t *testing.T) {
	const stamp = `"time":"2026-10-23T07:38:47.3Z","level":"WARN","service":"notify"`
	user, device := uuid.NewString(), uuid.NewString()
	line := func(msg, rest string) string {
		return `{` + stamp + `,"msg":"` + msg + `","user_id":"` + user + `",` + rest + `}`
	}
	pushOK := `"category":"MORNING_SCORE","day":"2026-10-19","devices":2,"of":3`
	refusedOK := `"category":"REFRESH","status":403,"reason":"InvalidProviderToken","device_id":"` + device + `"`
	decisionOK := `"trigger":"scored","category":"MORNING_SCORE","day":"2026-10-19","outcome":"failed",` +
		`"reason":"apns_refused","apns":["sandbox:400:BadDeviceToken","production:held"]`
	dropOK := `"category":"REFRESH","env":"sandbox","status":410,"reason":"Unregistered"`
	forbid := logcheck.Forbidden{Texts: []string{"tok-secret"}, Numbers: []float64{82, 78}}

	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, line("push", pushOK))
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, line("apns refused", refusedOK))
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, line("refresh push", `"err":"connection refused"`))
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, line("push decision", decisionOK))
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, line("push token dropped", dropOK))
	// the auth probe's lines name no account: logx adds none outside a request
	probe := func(msg, rest string) string { return `{` + stamp + `,"msg":"` + msg + `",` + rest + `}` }
	authOK := `"env":"production","status":400,"reason":"BadDeviceToken","result":"ok"`
	probeRefusedOK := `"category":"auth_probe","status":403,"reason":"InvalidProviderToken","env":"sandbox"`
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, probe("apns auth", authOK))
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, probe("apns auth", `"env":"sandbox","status":0,"result":"unknown"`))
	logcheck.Accepts(t, notifyStandardKeys, notifyLogKeys, forbid, probe("apns refused", probeRefusedOK))

	key := logcheck.Key
	for _, m := range []struct{ name, line, want string }{
		{"recovery as devices", line("push", strings.Replace(pushOK, `"devices":2`, `"devices":82`, 1)), "value 82"},
		{"float as devices", line("push", strings.Replace(pushOK, `"devices":2`, `"devices":82.5`, 1)), key("devices")},
		{"readiness under a new key", line("push", pushOK+`,"readiness":78`), key("readiness")},
		{"score under a new key", line("push", pushOK+`,"recovery":71`), key("recovery")},
		{"category outside the enum", line("push", strings.Replace(pushOK, `"MORNING_SCORE"`, `"recovery 82"`, 1)), key("category")},
		{"day that is not a day", line("push", strings.Replace(pushOK, `"2026-10-19"`, `"82"`, 1)), key("day")},
		{"free text as the reason", line("apns refused", strings.Replace(refusedOK, `InvalidProviderToken`, `bad token tok-secret`, 1)), key("reason")},
		{"a token as the device", line("apns refused", strings.Replace(refusedOK, device, "tok-secret", 1)), key("device_id")},
		{"decision APNs must be a list", line("push decision", strings.Replace(decisionOK,
			`["sandbox:400:BadDeviceToken","production:held"]`, `"sandbox:400:BadDeviceToken"`, 1)), key("apns")},
		{"decision APNs rejects an arbitrary environment", line("push decision",
			strings.Replace(decisionOK, "sandbox:", device+":", 1)), key("apns")},
		{"decision APNs rejects reason text", line("push decision",
			strings.Replace(decisionOK, "BadDeviceToken", "untrusted text", 1)), key("apns")},
		{"decision APNs rejects an unknown alphabetic reason", line("push decision",
			strings.Replace(decisionOK, "BadDeviceToken", "Lunchrun", 1)), key("apns")},
		{"token drop rejects an unknown alphabetic reason", line("push token dropped",
			strings.Replace(dropOK, "Unregistered", "Lunchrun", 1)), key("reason")},
		{"guardrail decision category", line("push decision",
			strings.Replace(decisionOK, "MORNING_SCORE", "COACH_GUARDRAIL", 1)), key("category")},
		{"float status", line("apns refused", strings.Replace(refusedOK, `403`, `82.5`, 1)), key("status")},
		{"a token in an error", line("refresh push", `"err":"send to tok-secret failed"`), `holds "tok-secret"`},
		{"user_id twice, a score first", line("push", `"user_id":82.5,`+pushOK), `key "user_id" twice`},
		{"non-UUID user_id", `{` + stamp + `,"msg":"push","user_id":"u-82",` + pushOK + `}`, key("user_id")},
		{"probe result outside the enum", probe("apns auth", strings.Replace(authOK, `"ok"`, `"fine tok-secret"`, 1)), key("result")},
		{"probe env free text", probe("apns auth", strings.Replace(authOK, `production`, `tok-secret`, 1)), key("env")},
		{"probe float status", probe("apns auth", strings.Replace(authOK, `400`, `82.5`, 1)), key("status")},
		{"probe reason text", probe("apns auth", strings.Replace(authOK, `BadDeviceToken`, `bad token tok-secret`, 1)), key("reason")},
		{"probe error text", probe("apns auth", authOK+`,"err":"dial tcp: no such host"`), key("err")},
		{"probe line naming a token", probe("apns auth", authOK+`,"token":"tok-secret"`), key("token")},
		{"probe refusal with a free category", probe("apns refused", strings.Replace(probeRefusedOK, `auth_probe`, `recovery 82`, 1)), key("category")},
		{"probe refusal env free text", probe("apns refused", strings.Replace(probeRefusedOK, `sandbox`, `tok-secret`, 1)), key("env")},
		{"unknown message", line("morning score sent", pushOK), "a new log line"},
	} {
		logcheck.Rejects(t, notifyStandardKeys, notifyLogKeys, forbid, m.name, m.line, m.want)
	}
}
