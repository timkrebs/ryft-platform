package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const decisionDay = "2026-12-17"

type decisionStore struct {
	*fakeStore
	recipientErr, morningErr, slotErr error
}

func (st *decisionStore) Recipient(ctx context.Context, id uuid.UUID) (store.Recipient, error) {
	if st.recipientErr != nil {
		return store.Recipient{}, st.recipientErr
	}
	return st.fakeStore.Recipient(ctx, id)
}

func (st *decisionStore) MorningScore(ctx context.Context, id uuid.UUID, day string) (store.Morning, error) {
	if st.morningErr != nil {
		return store.Morning{}, st.morningErr
	}
	return st.fakeStore.MorningScore(ctx, id, day)
}

func (st *decisionStore) PushBindingSlot(ctx context.Context) (func(), error) {
	if st.slotErr != nil {
		return nil, st.slotErr
	}
	return st.fakeStore.PushBindingSlot(ctx)
}

type decisionCoachStore struct {
	coach.Store
	flagsErr error
}

func (st decisionCoachStore) Flags(context.Context) ([]model.FeatureFlag, error) {
	return nil, st.flagsErr
}

type decisionSender func(context.Context, apns.Notification) (apns.Result, error)

func (send decisionSender) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	return send(ctx, n)
}

type decisionFixture struct {
	s       *Service
	st      *decisionStore
	ap      *fakeAPNs
	now     time.Time
	ev      events.NotifyMessage
	calls   int
	buf     bytes.Buffer
	ctx     context.Context
	secrets []string
}

func newDecisionFixture(t *testing.T, hour int) *decisionFixture {
	t.Helper()
	now := time.Date(2026, 12, 17, hour, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	f := &decisionFixture{s: s, st: &decisionStore{fakeStore: st}, ap: ap, now: now, ev: morningEvent(decisionDay)}
	f.ev.Scored.UserID = st.recipient.ID
	// A leading zero keeps this valid hex token out of fakeAPNs's "dead" fixture path.
	token := "0" + strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", "")[1:]
	device, req := uuid.New(), uuid.NewString()
	st.recipient.Tokens = []model.PushToken{{DeviceID: device, Token: token, Env: apns.Sandbox, Locale: "en"}}
	trace := strings.ReplaceAll(uuid.NewString(), "-", "")
	f.ctx = logx.WithFields(t.Context(), &logx.Fields{
		UserID: st.recipient.ID.String(), RequestID: req, Trace: trace,
		Route: "POST /push/scored", ClientRequestID: "external-request-id",
	})
	f.secrets = []string{token, device.String(), req, trace, st.recipient.ID.String(), "tester@example.test",
		"MORNING_SCORE_TITLE", "MORNING_NO_NIGHT_TITLE", "SYNC_STALE_TITLE", "content-available",
		"No recovery score yet", "82%", "Readiness 78"}
	s.St = f.st
	s.Log = logx.NewCloud(&f.buf, "notify", slog.LevelDebug, "ryft-test")
	f.respond(ap.Send)
	return f
}

func (f *decisionFixture) respond(send decisionSender) {
	f.s.apns = decisionSender(func(ctx context.Context, n apns.Notification) (apns.Result, error) {
		f.calls++
		return send(ctx, n)
	})
}

func (f *decisionFixture) quiet(from, to string) {
	f.st.recipient.Prefs.QuietHours = &model.QuietHours{From: from, To: to}
}

func (f *decisionFixture) mute(category string) {
	f.st.recipient.Prefs.Categories = map[string]bool{category: false}
}

func (f *decisionFixture) morningCheck(day string) error {
	f.st.noNight = []store.NoNightCandidate{{Recipient: f.st.recipient, Day: day}}
	return f.s.CheckMorning(f.ctx)
}

func (f *decisionFixture) staleCheck(age time.Duration) error {
	last := f.now.Add(-age)
	f.st.recipient.LastSample = &last
	f.st.stale = []store.Recipient{f.st.recipient}
	return f.s.CheckStale(f.ctx)
}

func (f *decisionFixture) logs(t *testing.T) map[string][]map[string]any {
	t.Helper()
	var selected []string
	for _, line := range strings.Split(f.buf.String(), "\n") {
		if !strings.Contains(line, `"message":"push decision"`) && !strings.Contains(line, `"message":"push token dropped"`) {
			continue
		}
		if privateDecisionLog.MatchString(line) {
			t.Errorf("identifying field or value in %s", line)
		}
		line = strings.Replace(line, `"message":`, `"msg":`, 1)
		line = strings.Replace(line, `"severity":`, `"level":`, 1)
		selected = append(selected, line)
	}
	if len(selected) == 0 {
		return nil
	}
	lines, problems := logcheck.Check(strings.Join(selected, "\n"), notifyStandardKeys, notifyLogKeys,
		logcheck.Forbidden{Texts: f.secrets, Numbers: []float64{82, 78}})
	for _, problem := range problems {
		t.Error(problem)
	}
	return lines
}

var privateDecisionLog = regexp.MustCompile(`"(user_id|request_id|client_request_id|route|trace|logging\.googleapis\.com/trace|device_id)"\s*:|[0-9a-fA-F]{64}|[\w.+-]+@[\w.-]+\.[A-Za-z]+`)

func checkDecision(t *testing.T, line map[string]any, trigger, category, day, outcome, reason string, apns []string) {
	t.Helper()
	devices := make([]any, len(apns))
	for i, entry := range apns {
		devices[i] = entry
	}
	for k, want := range map[string]any{
		"level": "INFO", "trigger": trigger, "category": category, "day": day,
		"outcome": outcome, "reason": reason, "apns": devices,
	} {
		if !reflect.DeepEqual(line[k], want) {
			t.Errorf("%s = %v, want %v", k, line[k], want)
		}
	}
}

func requireOnlyDecisionLogs(t *testing.T, out string, want int) []map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != want {
		t.Fatalf("want %d push decision lines, got %s", want, out)
	}
	decisions := make([]map[string]any, 0, want)
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil || rec["msg"] != "push decision" {
			t.Fatalf("unexpected log: %s", line)
		}
		decisions = append(decisions, rec)
	}
	return decisions
}

func TestPushDecisions(t *testing.T) {
	const (
		scored       = "scored"
		morning      = "morning check"
		stale        = "stale check"
		morningScore = model.NotifyMorningScore
		syncStale    = model.NotifySyncStale
	)
	cases := []struct {
		name, outcome, reason string
		trigger               string
		hour                  int
		setup                 func(*decisionFixture)
		apns                  []string
		calls, refresh        int
		dropped               string
	}{
		{name: "accepted", outcome: "sent", reason: "accepted", apns: []string{"sandbox:200"}, calls: 2, refresh: 1},
		{name: "absentPushFlag", outcome: "sent", reason: "accepted", trigger: stale, apns: []string{"sandbox:200"}, calls: 1},
		{name: "unknownFlagDoesNotHoldPush", outcome: "sent", reason: "accepted", trigger: stale,
			setup: func(f *decisionFixture) { f.st.flags = []model.FeatureFlag{{Key: "unknown.flag", Enabled: false}} },
			apns:  []string{"sandbox:200"}, calls: 1},
		{name: "apnsUnconfigured", outcome: "skipped", reason: "apns_unconfigured", setup: func(f *decisionFixture) { f.s.apns = nil }, refresh: 1},
		{name: "noAccount", outcome: "skipped", reason: "no_account", setup: func(f *decisionFixture) { f.st.recipientErr = store.ErrNotFound }},
		{name: "noDevice", outcome: "skipped", reason: "no_device", setup: func(f *decisionFixture) { f.st.recipient.Tokens = nil }},
		{name: "morningCheckNoDevice", outcome: "skipped", reason: "no_device", trigger: morning, setup: func(f *decisionFixture) { f.st.recipient.Tokens = nil }},
		{name: "notToday", outcome: "skipped", reason: "not_today", setup: func(f *decisionFixture) { f.ev.Scored.Day = "2026-12-16" }},
		{name: "muted", outcome: "skipped", reason: "muted", setup: func(f *decisionFixture) { f.mute(morningScore) }, calls: 1, refresh: 1},
		{name: "morningCheckMuted", outcome: "skipped", reason: "muted", trigger: morning, setup: func(f *decisionFixture) { f.mute(morningScore) }},
		{name: "staleMuted", outcome: "skipped", reason: "muted", trigger: stale, setup: func(f *decisionFixture) { f.mute(syncStale) }},
		{name: "quietHours", outcome: "deferred", reason: "quiet_hours", setup: func(f *decisionFixture) { f.quiet("11:00", "13:00") }, calls: 1, refresh: 1},
		{name: "quietHoursUntilTomorrow", outcome: "skipped", reason: "quiet_hours", hour: 23, setup: func(f *decisionFixture) { f.quiet("22:00", "07:00") }, calls: 1, refresh: 1},
		{name: "morningCheckQuietHours", outcome: "deferred", reason: "quiet_hours", trigger: morning, setup: func(f *decisionFixture) { f.quiet("11:00", "13:00") }},
		{name: "staleQuietHours", outcome: "skipped", reason: "quiet_hours", trigger: stale, setup: func(f *decisionFixture) { f.quiet("11:00", "13:00") }},
		{name: "morningCheckOutsideHours", outcome: "skipped", reason: "outside_hours", trigger: morning, hour: 9},
		{name: "staleOutsideHours", outcome: "skipped", reason: "outside_hours", trigger: stale, hour: 21},
		{name: "noScore", outcome: "skipped", reason: "no_score", setup: func(f *decisionFixture) { f.st.morningErr = store.ErrNotFound }, calls: 1, refresh: 1},
		{name: "emptiedDay", outcome: "skipped", reason: "no_score", trigger: morning, setup: func(f *decisionFixture) { f.st.morning = store.Morning{} }},
		{name: "noRecovery", outcome: "skipped", reason: "no_recovery", setup: func(f *decisionFixture) { f.st.morning.Recovery = nil }, calls: 1, refresh: 1},
		{name: "alreadyClaimed", outcome: "skipped", reason: "already_claimed", setup: func(f *decisionFixture) { f.st.claims[key(decisionDay, morningScore)] = 1 }, calls: 1, refresh: 1},
		{name: "morningCheckAlreadyClaimed", outcome: "skipped", reason: "already_claimed", trigger: morning, setup: func(f *decisionFixture) { f.s.St = decisionClaimRace{f.st} }},
		{name: "pushDisabled", outcome: "skipped", reason: "push_disabled",
			setup: func(f *decisionFixture) {
				f.st.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
			},
			apns: []string{"sandbox:held"}, refresh: 1},
		{name: "flagUnreadable", outcome: "failed", reason: "flag_unreadable", trigger: stale,
			setup: func(f *decisionFixture) { f.st.flagsErr = errDB }, apns: []string{"sandbox:held"}},
		{name: "refreshFlagUnreadable", outcome: "failed", reason: "flag_unreadable", setup: func(f *decisionFixture) { f.st.flagsErr = errDB }, refresh: 1},
		{name: "coachFlagUnreadable", outcome: "failed", reason: "flag_unreadable",
			setup: func(f *decisionFixture) { f.s.Coach = &coach.Coach{St: decisionCoachStore{flagsErr: errDB}} }},
		{name: "morningCheckFlagUnreadable", outcome: "failed", reason: "flag_unreadable", trigger: morning,
			setup: func(f *decisionFixture) { f.s.Coach = &coach.Coach{Policy: pushPolicy()}; f.st.flagsErr = errDB }},
		{name: "noConsent", outcome: "skipped", reason: "no_consent", setup: func(f *decisionFixture) { f.st.withdrawAt = 1 },
			apns: []string{"sandbox:held"}, calls: 1, refresh: 1},
		{name: "bindingChanged", outcome: "skipped", reason: "binding_changed", trigger: morning,
			setup: func(f *decisionFixture) { f.st.move(f.st.recipient.Tokens[0].Token) }, apns: []string{"sandbox:held"}},
		{name: "bindingBusy", outcome: "failed", reason: "binding_busy", trigger: morning,
			setup: func(f *decisionFixture) { f.st.checkErr = store.ErrPushBindingBusy }, apns: []string{"sandbox:held"}},
		{name: "bindingSlotDeferred", outcome: "deferred", reason: "binding_busy", trigger: morning,
			setup: func(f *decisionFixture) { f.st.slotErr = store.ErrPushBindingDeferred }},
		{name: "apnsRefused", outcome: "failed", reason: "apns_refused", trigger: morning,
			setup: func(f *decisionFixture) {
				f.respond(func(context.Context, apns.Notification) (apns.Result, error) {
					return apns.Result{Status: 400, Reason: "BadDeviceToken"}, nil
				})
			}, apns: []string{"sandbox:400:BadDeviceToken"}, calls: 1, dropped: "BadDeviceToken"},
		{name: "apnsError", outcome: "failed", reason: "apns_error", trigger: morning,
			setup: func(f *decisionFixture) { f.ap.down = true }, apns: []string{"sandbox:error"}, calls: 1},
		{name: "apnsRetryableStatus", outcome: "failed", reason: "apns_error", trigger: morning,
			setup: func(f *decisionFixture) { f.ap.refuse, f.ap.status = true, 429 }, apns: []string{"sandbox:429:TooManyRequests"}, calls: 1},
		{name: "acceptanceWithMixedResults", outcome: "sent", reason: "accepted", trigger: morning,
			setup: func(f *decisionFixture) {
				f.st.move(f.st.recipient.Tokens[0].Token)
				f.st.recipient.Tokens = append(f.st.recipient.Tokens, tokens[1], model.PushToken{
					DeviceID: uuid.New(), Token: uuid.NewString(), Env: apns.Sandbox, Locale: "en",
				})
				f.st.withdrawAt = 3
			}, apns: []string{"sandbox:held", "production:200", "sandbox:held"}, calls: 1},
		{name: "refreshTransportError", outcome: "failed", reason: "apns_error",
			setup: func(f *decisionFixture) { f.ap.down = true }, calls: 1, refresh: 1},
		{name: "morningScoreReadError", outcome: "failed", reason: "error", setup: func(f *decisionFixture) { f.st.morningErr = errDB }, calls: 1, refresh: 1},
		{name: "bindingReadError", outcome: "failed", reason: "error", trigger: morning,
			setup: func(f *decisionFixture) { f.st.checkErr = errDB }, apns: []string{"sandbox:held"}},
		// D469: a push pause, a pause state that cannot be read and a blocked account claim and send nothing.
		{name: "pushPaused", outcome: "skipped", reason: "paused", setup: func(f *decisionFixture) { f.s.Pauses = pausedScopes(model.ScopePush) }},
		{name: "allPaused", outcome: "skipped", reason: "paused", setup: func(f *decisionFixture) { f.s.Pauses = pausedScopes(model.ScopeAll) }},
		{name: "pauseUnknown", outcome: "failed", reason: "pause_unknown", setup: func(f *decisionFixture) { f.s.Pauses = failedPauses }},
		{name: "blocked", outcome: "skipped", reason: "blocked", setup: func(f *decisionFixture) { f.st.recipientErr = store.ErrAccountBlocked }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hour := tc.hour
			if hour == 0 {
				hour = 12
			}
			f := newDecisionFixture(t, hour)
			if tc.setup != nil {
				tc.setup(f)
			}
			trigger, category, day := tc.trigger, morningScore, f.ev.Scored.Day
			switch trigger {
			case morning:
				_ = f.morningCheck(day)
			case stale:
				category = syncStale
				_ = f.staleCheck(StaleAfter + time.Hour)
			default:
				trigger = scored
				_ = f.s.Handle(f.ctx, f.ev)
			}
			if f.calls != tc.calls {
				t.Errorf("APNs calls = %d, want %d", f.calls, tc.calls)
			}
			lines := f.logs(t)
			var decisions, refresh []map[string]any
			for _, line := range lines["push decision"] {
				if line["category"] == Refresh {
					refresh = append(refresh, line)
				} else {
					decisions = append(decisions, line)
				}
			}
			if len(refresh) != tc.refresh {
				t.Errorf("REFRESH decisions = %d, want %d", len(refresh), tc.refresh)
			}
			if len(decisions) != 1 {
				t.Fatalf("want exactly one %s decision, got %v", category, decisions)
			}
			checkDecision(t, decisions[0], trigger, category, day, tc.outcome, tc.reason, tc.apns)
			drops := lines["push token dropped"]
			switch {
			case tc.dropped == "" && len(drops) != 0:
				t.Errorf("unexpected token drops: %v", drops)
			case tc.dropped != "":
				if len(drops) != 1 || drops[0]["reason"] != tc.dropped || drops[0]["category"] != category ||
					drops[0]["env"] != apns.Sandbox || drops[0]["status"] != 400.0 || drops[0]["level"] != "INFO" {
					t.Errorf("unexpected token drops: %v", drops)
				}
				if len(f.st.dropped) != 1 {
					t.Errorf("store received %d token drops, want 1", len(f.st.dropped))
				}
			}
		})
	}
	t.Run("reasonCoverage", func(t *testing.T) {
		covered := map[string]bool{}
		for _, tc := range cases {
			covered[tc.reason] = true
		}
		// Read the declarations so a new constant needs a case even if it is absent from the log schema.
		src, err := parser.ParseFile(token.NewFileSet(), "decision.go", nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range src.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if !strings.HasPrefix(name.Name, "Reason") {
						continue
					}
					if i >= len(value.Values) {
						t.Errorf("%s must declare its own value", name.Name)
						continue
					}
					literal, ok := value.Values[i].(*ast.BasicLit)
					if !ok {
						t.Errorf("%s must be a string literal", name.Name)
						continue
					}
					reason, err := strconv.Unquote(literal.Value)
					if err != nil || !covered[reason] {
						t.Errorf("no test case for %s (%s)", name.Name, literal.Value)
					}
				}
			}
		}
	})
}

func TestPushDecisionDeviceOrder(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, reason, response string
		res                             apns.Result
		err                             error
	}{
		{name: "accepted", outcome: "sent", reason: "accepted", response: "production:200", res: apns.Result{Status: 200}},
		{name: "disabled", outcome: "skipped", reason: "push_disabled", response: "production:held", err: errPushDisabled},
		{name: "flagUnreadable", outcome: "failed", reason: "flag_unreadable", response: "production:held", err: errPushFlagRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("changedFirst", func(t *testing.T) {
				tr := &pushTrace{}
				tr.device(apns.Sandbox, apns.Result{}, errBindingChanged, false)
				tr.device(apns.Production, tc.res, tc.err, tc.err == nil)
				checkPushTrace(t, tr, tc.outcome, tc.reason, []string{"sandbox:held", tc.response})
			})
			t.Run("changedLast", func(t *testing.T) {
				tr := &pushTrace{}
				tr.device(apns.Production, tc.res, tc.err, tc.err == nil)
				tr.device(apns.Sandbox, apns.Result{}, errBindingChanged, false)
				checkPushTrace(t, tr, tc.outcome, tc.reason, []string{tc.response, "sandbox:held"})
			})
		})
	}
}

func checkPushTrace(t *testing.T, tr *pushTrace, outcome, reason string, devices []string) {
	t.Helper()
	f := newDecisionFixture(t, 12)
	f.s.decide(f.ctx, "morning check", model.NotifyMorningScore, decisionDay, tr, nil)
	lines := f.logs(t)["push decision"]
	if len(lines) != 1 {
		t.Fatalf("want one decision, got %v", lines)
	}
	checkDecision(t, lines[0], "morning check", model.NotifyMorningScore, decisionDay, outcome, reason, devices)
}

func TestPushDecisionBlockedResend(t *testing.T) {
	for _, tc := range []struct {
		reason string
		block  func(*decisionFixture)
	}{
		{"push_disabled", func(f *decisionFixture) {
			f.st.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
		}},
		{"binding_changed", func(f *decisionFixture) {
			f.st.move(f.st.recipient.Tokens[0].Token)
		}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			f := newDecisionFixture(t, 12)
			sender := &expiringSender{fakeAPNs: f.ap, during: func() { tc.block(f) }}
			f.respond(sender.Send)
			if err := f.morningCheck(decisionDay); err != nil {
				t.Fatal(err)
			}
			if got := f.ap.count(apns.PushAlert); got != 1 {
				t.Errorf("APNs alert requests = %d, want 1", got)
			}
			lines := f.logs(t)["push decision"]
			if len(lines) != 1 {
				t.Fatalf("want one decision, got %v", lines)
			}
			checkDecision(t, lines[0], "morning check", model.NotifyMorningScore, decisionDay, "skipped", tc.reason,
				[]string{"sandbox:403:ExpiredProviderToken"})
		})
	}
}

type decisionClaimRace struct{ *decisionStore }

func (decisionClaimRace) ClaimNotificationAt(context.Context, uuid.UUID, string, string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func TestPushDecisionScopes(t *testing.T) {
	t.Run("endOfDay", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		f.s.Coach = &coach.Coach{St: decisionCoachStore{flagsErr: errDB}}
		f.ev.Scored.Due = model.CoachDueEndOfDay
		if err := f.s.Handle(f.ctx, f.ev); err == nil {
			t.Fatal("expected the flag read to fail")
		}
		if lines := f.logs(t); len(lines) != 0 {
			t.Fatalf("unexpected push logs: %v", lines)
		}
	})
	t.Run("pastMorningCandidate", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		if err := f.morningCheck("2026-12-16"); err != nil {
			t.Fatal(err)
		}
		if lines := f.logs(t); len(lines) != 0 {
			t.Fatalf("unexpected push logs: %v", lines)
		}
	})
	for _, noDevice := range []bool{false, true} {
		t.Run(map[bool]string{false: "recentSample", true: "staleWithoutDevice"}[noDevice], func(t *testing.T) {
			f := newDecisionFixture(t, 12)
			age := time.Hour
			if noDevice {
				f.st.recipient.Tokens = nil
				age = StaleAfter + time.Hour
			}
			if err := f.staleCheck(age); err != nil {
				t.Fatal(err)
			}
			if lines := f.logs(t); len(lines) != 0 {
				t.Fatalf("unexpected push logs: %v", lines)
			}
		})
	}
	t.Run("standaloneRefresh", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		f.respond(func(context.Context, apns.Notification) (apns.Result, error) {
			return apns.Result{Status: 410, Reason: "Unregistered"}, nil
		})
		err := f.s.Handle(f.ctx, events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: f.st.recipient.ID, Day: decisionDay}})
		if err != nil {
			t.Fatal(err)
		}
		lines := f.logs(t)
		drops := lines["push token dropped"]
		if len(lines["push decision"]) != 0 || len(drops) != 1 || drops[0]["category"] != Refresh ||
			drops[0]["status"] != 410.0 || drops[0]["reason"] != "Unregistered" {
			t.Fatalf("expected only a token drop: %v", lines)
		}
	})
	t.Run("activity", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		f.st.activities = []store.ScoredActivity{{ID: uuid.New(), StartAt: f.now.Add(-time.Hour), Strain: 9}}
		err := f.s.Handle(f.ctx, events.NotifyMessage{Refresh: &model.RefreshEvent{
			UserID: f.st.recipient.ID, Day: decisionDay, Reason: model.ReasonSync,
		}})
		if err != nil || f.calls != 2 {
			t.Fatalf("expected the refresh and the activity alert, got %d calls and %v", f.calls, err)
		}
		if lines := f.logs(t); len(lines) != 0 {
			t.Fatalf("unexpected push logs: %v", lines)
		}
	})
	t.Run("guardrailGoneToken", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		f.respond(func(context.Context, apns.Notification) (apns.Result, error) {
			return apns.Result{Status: 410, Reason: "Unregistered"}, nil
		})
		err := f.s.deliver(f.ctx, &f.st.recipient, model.NotifyCoachGuardrail, decisionDay, apns.PushAlert,
			func(string) ([]byte, string, time.Time) { return SilentPayload(decisionDay), "", apns.Immediately })
		if err != nil || len(f.st.dropped) != 1 {
			t.Fatalf("expected the guardrail token to be pruned, got %d drops and %v", len(f.st.dropped), err)
		}
		if lines := f.logs(t); len(lines) != 0 {
			t.Fatalf("unexpected push logs: %v", lines)
		}
	})
	t.Run("redelivery", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		for range 2 {
			if err := f.s.Handle(f.ctx, f.ev); err != nil {
				t.Fatal(err)
			}
		}
		lines := f.logs(t)["push decision"]
		if f.calls != 2 || len(lines) != 4 {
			t.Fatalf("got %d APNs calls and %d decisions, want 2 and 4", f.calls, len(lines))
		}
		checkDecision(t, lines[0], "scored", Refresh, decisionDay, "sent", "accepted", []string{"sandbox:200"})
		checkDecision(t, lines[1], "scored", model.NotifyMorningScore, decisionDay, "sent", "accepted", []string{"sandbox:200"})
		checkDecision(t, lines[2], "scored", Refresh, decisionDay, "skipped", "already_claimed", nil)
		checkDecision(t, lines[3], "scored", model.NotifyMorningScore, decisionDay, "skipped", "already_claimed", nil)
	})
}

func TestPushDecisionRedactsUntrustedValues(t *testing.T) {
	t.Run("eventDay", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		f.ev.Scored.Day = "tester@example.test"
		if err := f.s.Handle(f.ctx, f.ev); err != nil {
			t.Fatal(err)
		}
		lines := f.logs(t)["push decision"]
		if len(lines) != 1 {
			t.Fatalf("want one decision, got %v", lines)
		}
		checkDecision(t, lines[0], "scored", model.NotifyMorningScore, "0001-01-01", "skipped", "not_today", nil)
	})
	for _, tc := range []struct{ name, reason string }{
		{"apnsReasonAlphabetic", "Lunchrun"},
		{"apnsReasonEmail", "tester@example.test"},
		{"apnsReasonHex", strings.Repeat("abcdefAB", 8)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDecisionFixture(t, 12)
			f.respond(func(context.Context, apns.Notification) (apns.Result, error) {
				return apns.Result{Status: 410, Reason: tc.reason}, nil
			})
			if err := f.morningCheck(decisionDay); err != nil {
				t.Fatal(err)
			}
			lines := f.logs(t)
			drops, decisions := lines["push token dropped"], lines["push decision"]
			if len(drops) != 1 || drops[0]["reason"] != "unrecognised" || len(decisions) != 1 {
				t.Fatalf("unexpected logs: %v", lines)
			}
			checkDecision(t, decisions[0], "morning check", model.NotifyMorningScore, decisionDay, "failed", "apns_refused",
				[]string{"sandbox:410:unrecognised"})
		})
	}
	t.Run("transportErrorAndEnvironment", func(t *testing.T) {
		f := newDecisionFixture(t, 12)
		f.st.recipient.Tokens[0].Env = "tester@example.test"
		f.respond(func(context.Context, apns.Notification) (apns.Result, error) {
			return apns.Result{}, errors.New(f.st.recipient.Tokens[0].Token)
		})
		if err := f.morningCheck(decisionDay); err != nil {
			t.Fatal(err)
		}
		lines := f.logs(t)["push decision"]
		if len(lines) != 1 {
			t.Fatalf("want one decision, got %v", lines)
		}
		checkDecision(t, lines[0], "morning check", model.NotifyMorningScore, decisionDay, "failed", "apns_error", []string{"unknown:error"})
	})
}
