package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

var berlin, _ = time.LoadLocation("Europe/Berlin")

func TestMorningPayload(t *testing.T) {
	r := 78
	m := Morning("2026-10-19", 82, &r, model.StateBalanced, berlin, "en", false)
	var p struct {
		APS struct {
			Alert struct {
				TitleKey  string   `json:"title-loc-key"`
				TitleArgs []string `json:"title-loc-args"`
				Key       string   `json:"loc-key"`
				Args      []string `json:"loc-args"`
			} `json:"alert"`
			Category string `json:"category"`
			Mutable  int    `json:"mutable-content"`
		} `json:"aps"`
		RYFT map[string]string `json:"ryft"`
	}
	if err := json.Unmarshal(m.Payload(), &p); err != nil {
		t.Fatal(err)
	}
	if p.APS.Alert.TitleKey != "MORNING_SCORE_TITLE" || p.APS.Alert.TitleArgs[0] != "82%" ||
		p.APS.Alert.Key != "MORNING_SCORE_BODY_BALANCED" || p.APS.Alert.Args[0] != "78" ||
		p.APS.Category != "MORNING_SCORE" || p.APS.Mutable != 1 || p.RYFT["url"] != "https://ryftlab.de/day/2026-10-19" {
		t.Fatalf("payload %s", m.Payload())
	}
	if got := Render(m.TitleKey, m.TitleArgs, "en"); got != "Your recovery is 82%" {
		t.Fatalf("title %q", got)
	}
	de := Morning("2026-10-19", 82, &r, model.StateDepleted, berlin, "de", false)
	if Render(de.TitleKey, de.TitleArgs, "de") != "Deine Erholung liegt bei 82\u00a0%" || de.BodyKey != "MORNING_SCORE_BODY_DEPLETED" {
		t.Fatalf("german: %+v", de)
	}
	if !de.Expires.Equal(time.Date(2026, 10, 20, 0, 0, 0, 0, berlin)) {
		t.Fatalf("expires at the end of the local day: %v", de.Expires)
	}
	if Morning("2026-10-19", 60, nil, model.StateCalibrating, berlin, "en", false).BodyArgs[0] != "60" {
		t.Fatal("without readiness the recovery stands in")
	}
}

func TestSessionAndRecordMessages(t *testing.T) {
	now := time.Now()
	for records, key := range map[int]string{0: "SESSION_SCORED_BODY", 1: "SESSION_SCORED_BODY_PR", 3: "SESSION_SCORED_BODY_PRS"} {
		m := Session("2026-10-19", "s1", "Upper A", 11.24, records, now, "en")
		if m.BodyKey != key {
			t.Errorf("%d records: %s", records, m.BodyKey)
		}
	}
	m := Session("2026-10-19", "s1", "Upper A", 11.24, 3, now, "de")
	if got := Render(m.BodyKey, m.BodyArgs, "de"); got != "Du hast 3 neue Bestleistungen aufgestellt! Deine Belastung lag bei 11,2." {
		t.Fatalf("german body %q", got)
	}
	if got := Render(m.TitleKey, m.TitleArgs, "en"); got != "Upper A · Workout summary" {
		t.Fatalf("title %q", got)
	}
	if u := Session("d", "s", " ", 9, 0, now, "en"); u.TitleKey != "SESSION_SCORED_TITLE_UNTITLED" || len(u.TitleArgs) != 0 {
		t.Fatalf("untitled: %+v", u)
	}
	if got := decimal(12.0, "en"); got != "12" {
		t.Fatalf("whole numbers without a decimal: %s", got)
	}
	pr := Record("d", "s", "Kniebeuge", model.PRMaxWeight, 122.5, now, "de")
	if got := Render(pr.BodyKey, pr.BodyArgs, "de"); got != "122,5 kg! Das ist dein bisher schwerster Satz." {
		t.Fatalf("record %q", got)
	}
	if reps := Record("d", "s", "Pull-up", model.PRMaxReps, 12, now, "en"); reps.BodyArgs[0] != "12" {
		t.Fatalf("reps: %v", reps.BodyArgs)
	}
}

// Every key a builder can produce has English and German text taking the
// same arguments.
func TestCatalog(t *testing.T) {
	placeholder := regexp.MustCompile(`%(\d\$)?@`)
	for key, texts := range Catalog {
		en, de := placeholder.FindAllString(texts[0], -1), placeholder.FindAllString(texts[1], -1)
		if len(en) != len(de) || texts[0] == "" || texts[1] == "" || texts[0] == texts[1] {
			t.Errorf("%s: en %q de %q", key, texts[0], texts[1])
		}
	}
	r := 70
	now := time.Now()
	for _, m := range []Message{Guardrail("d"), Morning("d", 1, &r, model.StateBalanced, berlin, "en", true), Morning("d", 1, &r, model.StateBalanced, berlin, "en", false), Morning("d", 1, &r, model.StateStrained, berlin, "en", false),
		Morning("d", 1, &r, model.StateDepleted, berlin, "en", false), Morning("d", 1, &r, model.StateCalibrating, berlin, "en", false),
		Session("d", "s", "t", 1, 0, now, "en"), Session("d", "s", "", 1, 1, now, "en"), Session("d", "s", "t", 1, 2, now, "en"),
		Record("d", "s", "x", model.PRE1RM, 1, now, "en"), Record("d", "s", "x", model.PRMaxWeight, 1, now, "en"),
		Record("d", "s", "x", model.PRMaxReps, 1, now, "en"), Record("d", "s", "x", model.PRMaxVolume, 1, now, "en"),
		Stale("d", 21, now), NoNight("2026-12-15", berlin), Activity("d", 9.5, now, "en")} {
		for _, k := range []struct {
			key  string
			args []string
		}{{m.TitleKey, m.TitleArgs}, {m.BodyKey, m.BodyArgs}} {
			texts, ok := Catalog[k.key]
			if !ok {
				t.Errorf("%s: no catalog entry", k.key)
				continue
			}
			if n := len(placeholder.FindAllString(texts[0], -1)); n != len(k.args) {
				t.Errorf("%s takes %d arguments, gets %d", k.key, n, len(k.args))
			}
			if strings.Contains(Render(k.key, k.args, "de"), "%") && !strings.Contains(k.key, "TITLE") {
				t.Errorf("%s: unfilled placeholder", k.key)
			}
		}
	}
}

// The revised reference texts (copy revision of 2026-12-21), rendered the way iOS fills them: one morning per
// state, the positional session body with a decimal comma, a single-rep record, and the rest of the catalog.
func TestRenderNewTexts(t *testing.T) {
	r, now := 70, time.Now()
	line := func(m Message, lang string) string {
		return Render(m.TitleKey, m.TitleArgs, lang) + " | " + Render(m.BodyKey, m.BodyArgs, lang)
	}
	deTitle := "Deine Erholung liegt bei " + pct(72, "de") + " | "
	for _, c := range []struct {
		name   string
		msg    func(lang string) Message
		en, de string
	}{
		{"morning balanced", func(l string) Message { return Morning("d", 72, &r, model.StateBalanced, berlin, l, false) },
			"Your recovery is 72% | Readiness 70. Feeling good? Try a slightly harder workout today.",
			deTitle + "Tagesform 70. Wenn du dich gut fühlst, kannst du heute etwas intensiver trainieren."},
		{"morning strained", func(l string) Message { return Morning("d", 72, &r, model.StateStrained, berlin, l, false) },
			"Your recovery is 72% | Readiness 70. Keep a steady pace and save a little energy for later.",
			deTitle + "Tagesform 70. Ein moderates Training passt heute gut."},
		{"morning depleted", func(l string) Message { return Morning("d", 72, &r, model.StateDepleted, berlin, l, false) },
			"Your recovery is 72% | Readiness 70. Take it easy today and give yourself time for a good night’s sleep.",
			deTitle + "Tagesform 70. Lass es heute ruhig angehen und nimm dir Zeit für eine erholsame Nacht."},
		{"morning calibrating", func(l string) Message { return Morning("d", 72, &r, model.StateCalibrating, berlin, l, false) },
			"Your recovery is 72% | Readiness 70. RYFT is still learning what’s typical for you.",
			deTitle + "Tagesform 70. RYFT lernt noch, welche Werte für dich typisch sind."},
		{"morning brief", func(l string) Message { return Morning("d", 72, &r, model.StateBalanced, berlin, l, true) },
			"Your recovery is 72% | Your daily brief is ready whenever you are.",
			deTitle + "Dein Tagesüberblick ist da. Schau rein, wenn du magst."},
		{"no night", func(l string) Message { return NoNight("2026-12-15", berlin) },
			"No recovery score yet | We need last night’s sleep data before we can show your recovery score.",
			"Noch kein Erholungswert | Für deinen Erholungswert fehlen noch die Schlafdaten der letzten Nacht."},
		{"guardrail", func(l string) Message { return Guardrail("d") },
			"Your plan for today has changed | See what’s changed and why in RYFT.",
			"Dein Tagesplan hat sich geändert | In RYFT siehst du, was neu ist und warum."},
		{"activity", func(l string) Message { return Activity("d", 14.2, now, l) },
			"Your activity summary | Your strain was 14.2. See the details in RYFT.",
			"Deine Aktivität im Überblick | Deine Belastung lag bei 14,2. In RYFT siehst du die Details."},
		{"session", func(l string) Message { return Session("d", "s", "Upper A", 14.2, 0, now, l) },
			"Upper A · Workout summary | Nice work! Your strain was 14.2.",
			"Upper A · Trainingsübersicht | Gut gemacht! Deine Belastung lag bei 14,2."},
		{"session untitled", func(l string) Message { return Session("d", "s", " ", 14.2, 0, now, l) },
			"Your workout summary | Nice work! Your strain was 14.2.",
			"Dein Training im Überblick | Gut gemacht! Deine Belastung lag bei 14,2."},
		{"session one record", func(l string) Message { return Session("d", "s", "Upper A", 14.2, 1, now, l) },
			"Upper A · Workout summary | You set a new personal record! Your strain was 14.2.",
			"Upper A · Trainingsübersicht | Du hast eine neue Bestleistung aufgestellt! Deine Belastung lag bei 14,2."},
		{"session three records (positional)", func(l string) Message { return Session("d", "s", "Upper A", 14.2, 3, now, l) },
			"Upper A · Workout summary | You set 3 new personal records! Your strain was 14.2.",
			"Upper A · Trainingsübersicht | Du hast 3 neue Bestleistungen aufgestellt! Deine Belastung lag bei 14,2."},
		{"record e1rm", func(l string) Message { return Record("d", "s", "Squat", model.PRE1RM, 122.5, now, l) },
			"New personal record · Squat | Your estimated one-rep max is now 122.5 kg.",
			"Neue Bestleistung · Squat | Dein geschätztes Maximalgewicht für eine Wiederholung liegt jetzt bei 122,5 kg."},
		{"record max reps of one", func(l string) Message { return Record("d", "s", "Pull-up", model.PRMaxReps, 1, now, l) },
			"New personal record · Pull-up | You’ve set a new single-set rep record of 1!",
			"Neue Bestleistung · Pull-up | Dein neuer Rekord für Wiederholungen in einem Satz liegt bei 1!"},
		{"record max volume", func(l string) Message { return Record("d", "s", "Squat", model.PRMaxVolume, 900, now, l) },
			"New personal record · Squat | 900 kg of volume in one set! That’s a new personal best.",
			"Neue Bestleistung · Squat | 900 kg Trainingsvolumen in einem Satz! Das ist deine neue Bestleistung."},
		{"record max weight", func(l string) Message { return Record("d", "s", "Squat", model.PRMaxWeight, 122.5, now, l) },
			"New personal record · Squat | 122.5 kg! That’s your heaviest set yet.",
			"Neue Bestleistung · Squat | 122,5 kg! Das ist dein bisher schwerster Satz."},
		{"stale", func(l string) Message { return Stale("d", 21, now) },
			"Time to sync | No new data has come through for 21 hours. Open RYFT to sync.",
			"Daten aktualisieren | Seit 21 Stunden sind keine neuen Daten angekommen. Öffne RYFT für den nächsten Sync."},
	} {
		if got := line(c.msg("en"), "en"); got != c.en {
			t.Errorf("%s en:\n got %q\nwant %q", c.name, got, c.en)
		}
		if got := line(c.msg("de"), "de"); got != c.de {
			t.Errorf("%s de:\n got %q\nwant %q", c.name, got, c.de)
		}
	}
}

func TestQuietUntil(t *testing.T) {
	night := model.NotificationPrefs{QuietHours: &model.QuietHours{From: "22:00", To: "07:00"}}
	at := func(d, h, m int) time.Time { return time.Date(2026, 10, 19+d, h, m, 0, 0, berlin) }
	for _, c := range []struct {
		now   time.Time
		quiet bool
		until time.Time
	}{
		{at(0, 23, 30), true, at(1, 7, 0)},
		{at(0, 6, 15), true, at(0, 7, 0)},
		{at(0, 7, 0), false, time.Time{}},
		{at(0, 21, 59), false, time.Time{}},
	} {
		until, quiet := QuietUntil(night, c.now)
		if quiet != c.quiet || !until.Equal(c.until) {
			t.Errorf("%v: quiet %v until %v", c.now, quiet, until)
		}
	}
	lunch := model.NotificationPrefs{QuietHours: &model.QuietHours{From: "13:00", To: "14:30"}}
	if until, quiet := QuietUntil(lunch, at(0, 13, 10)); !quiet || !until.Equal(at(0, 14, 30)) {
		t.Fatal("same-day quiet hours")
	}
	if _, quiet := QuietUntil(model.NotificationPrefs{QuietHours: &model.QuietHours{From: "08:00", To: "08:00"}}, at(0, 8, 0)); quiet {
		t.Fatal("from = to is no quiet time")
	}
	if _, quiet := QuietUntil(model.NotificationPrefs{}, at(0, 3, 0)); quiet {
		t.Fatal("no quiet hours set")
	}
}

// ---- the service, with a fake store and a fake APNs ----

type fakeStore struct {
	bindingSlotOnce sync.Once
	bindingSlot     chan struct{}

	mu        sync.Mutex
	recipient store.Recipient
	morning   store.Morning
	session   store.SessionNotice
	stale     []store.Recipient

	noNight      []store.NoNightCandidate // the morning check's candidates (D435)
	nightArrived bool                     // the day's night is in: an unclaimed day is no candidate any more
	activities   []store.ScoredActivity   // the workouts ScoredActivities lists while unclaimed
	folded       map[uuid.UUID]bool       // workouts a fold or a duplicate marking took after the list (ClaimActivity refuses)

	healthHolds int // HoldHealthPushBinding calls
	withdrawAt  int // > 0: the consent is withdrawn from this health hold on

	undelivered  map[string]bool      // claims a failed send gave back undelivered (store.NotificationUndelivered)
	releaseErr   error                // ReleaseNotification, NotificationUndelivered and RetryGiveback fail
	releaseLands bool                 // with releaseErr: the write lands and only its answer is lost
	claimedAt    map[string]time.Time // each claim's sent_at (its generation), from clock
	stamps       int                  // writes that set a sent_at, so each is unique
	clock        func() time.Time     // the service's clock
	regrantAt    int                  // > 0: from this health hold on, the consent is a new grant (withdrawn and given again)
	withdrawnAt  time.Time            // the account's last withdrawal (zero: none), given again since

	claims    map[string]int // day/category → devices
	dropped   []pushBinding
	dropSince []time.Time // the APNs invalidation time passed with each drop
	dropMiss  bool
	delivered []string
	moved     map[string]bool // tokens whose binding changed since Recipient read it
	checkErr  error           // HoldPushBinding fails
	checked   []string        // tokens HoldPushBinding was asked about, in order
	onRelease func(day, category string)
	flags     []model.FeatureFlag
	flagsErr  error
}

func (f *fakeStore) Flags(context.Context) ([]model.FeatureFlag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.flags, f.flagsErr
}

// move is a handoff: the token's install is now another account's.
func (f *fakeStore) move(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.moved == nil {
		f.moved = map[string]bool{}
	}
	f.moved[token] = true
}

type pushBinding struct {
	userID uuid.UUID
	token  model.PushToken
}

func key(day, category string) string { return day + "/" + category }

func (f *fakeStore) Recipient(context.Context, uuid.UUID) (store.Recipient, error) {
	return f.recipient, nil
}
func (f *fakeStore) MorningScore(context.Context, uuid.UUID, string) (store.Morning, error) {
	return f.morning, nil
}
func (f *fakeStore) SessionNotice(context.Context, uuid.UUID, uuid.UUID) (store.SessionNotice, error) {
	return f.session, nil
}
func (f *fakeStore) StaleCandidates(context.Context, time.Time) ([]store.Recipient, error) {
	return f.stale, nil
}

// ClaimNotification claims, or takes over a claim a failed send left undelivered (store.ClaimNotification).
// In the fake, -1 is a claim held and not yet settled (the store writes 0 and keeps -1 for undelivered,
// which the fake tracks in f.undelivered instead).
func (f *fakeStore) ClaimNotification(ctx context.Context, user uuid.UUID, day, category string) (bool, error) {
	_, ok, err := f.ClaimNotificationAt(ctx, user, day, category)
	return ok, err
}

// ClaimNotificationAt also returns the claim's generation. An undelivered claim older than the last withdrawal
// (f.withdrawnAt) is not taken over.
func (f *fakeStore) ClaimNotificationAt(_ context.Context, _ uuid.UUID, day, category string) (time.Time, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := key(day, category)
	if _, ok := f.claims[k]; ok && (!f.undelivered[k] || f.withdrawnAt.After(f.claimedAt[k])) {
		return time.Time{}, false, nil
	}
	delete(f.undelivered, k)
	f.claims[k] = -1
	f.stamp(k)
	return f.claimedAt[k], true, nil
}

// stamp is the claim's sent_at: set by a claim, a takeover and a settlement, from the service's clock and
// unique per write, as the database's now() is per transaction.
func (f *fakeStore) stamp(k string) {
	if f.claimedAt == nil {
		f.claimedAt = map[string]time.Time{}
	}
	f.stamps++
	at := time.Time{}
	if f.clock != nil {
		at = f.clock()
	}
	f.claimedAt[k] = at.Add(time.Duration(f.stamps) * time.Microsecond)
}
func (f *fakeStore) ReleaseNotification(_ context.Context, _ uuid.UUID, day, category string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.releaseErr != nil && !f.releaseLands {
		return f.releaseErr
	}
	delete(f.claims, key(day, category))
	if f.onRelease != nil {
		f.onRelease(day, category)
	}
	return f.releaseErr
}
func (f *fakeStore) NotificationUndelivered(_ context.Context, _ uuid.UUID, day, category string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.releaseErr != nil && !f.releaseLands {
		return f.releaseErr
	}
	f.markUndelivered(key(day, category))
	return f.releaseErr
}
func (f *fakeStore) markUndelivered(k string) {
	if _, ok := f.claims[k]; ok {
		if f.undelivered == nil {
			f.undelivered = map[string]bool{}
		}
		f.undelivered[k] = true
	}
}

// RetryGiveback touches only the claim still held unsettled with the same generation (store.RetryGiveback).
func (f *fakeStore) RetryGiveback(_ context.Context, _ uuid.UUID, day, category string, undelivered bool, claimedAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.releaseErr != nil {
		return f.releaseErr
	}
	k := key(day, category)
	if v, ok := f.claims[k]; !ok || v != -1 || f.undelivered[k] || !f.claimedAt[k].Equal(claimedAt) {
		return nil
	}
	if undelivered {
		f.markUndelivered(k)
	} else {
		delete(f.claims, k)
	}
	return nil
}

// held is the claims a sender holds or settled: an undelivered one is anybody's to take.
func (f *fakeStore) held() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for k, v := range f.claims {
		if !f.undelivered[k] {
			out[k] = v
		}
	}
	return out
}
func (f *fakeStore) NotificationSent(_ context.Context, _ uuid.UUID, day, category string, devices int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims[key(day, category)] = devices
	f.stamp(key(day, category))
	return nil
}
func (f *fakeStore) PushDelivered(_ context.Context, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, token)
	return nil
}
func (f *fakeStore) DropPushToken(_ context.Context, userID uuid.UUID, token model.PushToken, invalidSince time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped = append(f.dropped, pushBinding{userID, token})
	f.dropSince = append(f.dropSince, invalidSince)
	return !f.dropMiss, nil
}
func (f *fakeStore) PushBindingSlot(ctx context.Context) (func(), error) {
	f.bindingSlotOnce.Do(func() { f.bindingSlot = make(chan struct{}, 1) })
	timer := time.NewTimer(20 * time.Millisecond)
	defer timer.Stop()
	select {
	case f.bindingSlot <- struct{}{}:
		return sync.OnceFunc(func() { <-f.bindingSlot }), nil
	case <-timer.C:
		return nil, store.ErrPushBindingDeferred
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (f *fakeStore) HoldPushBinding(_ context.Context, _ uuid.UUID, token model.PushToken) (func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, token.Token)
	if f.checkErr != nil {
		return nil, f.checkErr
	}
	if f.moved[token.Token] {
		return nil, store.ErrPushBindingChanged
	}
	return func() {}, nil
}

type recordingBindingStore struct {
	*fakeStore
	trace            []string
	onBindingRelease func(string)
	onSlotRelease    func()
}

func (f *recordingBindingStore) PushBindingSlot(ctx context.Context) (func(), error) {
	release, err := f.fakeStore.PushBindingSlot(ctx)
	if err != nil {
		return nil, err
	}
	f.trace = append(f.trace, "slot")
	return sync.OnceFunc(func() {
		release()
		f.trace = append(f.trace, "slot release")
		if f.onSlotRelease != nil {
			f.onSlotRelease()
		}
	}), nil
}

func (f *recordingBindingStore) HoldPushBinding(ctx context.Context, user uuid.UUID, token model.PushToken) (func(), error) {
	release, err := f.fakeStore.HoldPushBinding(ctx, user, token)
	if err != nil {
		f.trace = append(f.trace, "binding failed "+token.Token)
		return nil, err
	}
	f.trace = append(f.trace, "hold "+token.Token)
	return sync.OnceFunc(func() {
		release()
		f.trace = append(f.trace, "release "+token.Token)
		if f.onBindingRelease != nil {
			f.onBindingRelease(token.Token)
		}
	}), nil
}

func (f *recordingBindingStore) PushDelivered(ctx context.Context, token string) error {
	f.trace = append(f.trace, "delivered "+token)
	return f.fakeStore.PushDelivered(ctx, token)
}

func (f *recordingBindingStore) DropPushToken(ctx context.Context, user uuid.UUID, token model.PushToken, invalidSince time.Time) (bool, error) {
	f.trace = append(f.trace, "drop "+token.Token)
	return f.fakeStore.DropPushToken(ctx, user, token, invalidSince)
}

type fakeAPNs struct {
	mu     sync.Mutex
	sent   []apns.Notification
	down   bool
	refuse bool                    // APNs answers 400 BadTopic: a refusal that keeps the token
	status int                     // with refuse: the status instead of 400 (429, 503 ...)
	gone   time.Time               // InvalidSince of a 410
	onSend func(apns.Notification) // runs after APNs took n (a handoff in between sends)
}

func (f *fakeAPNs) Send(ctx context.Context, n apns.Notification) (apns.Result, error) {
	if n.BeforeWrite != nil {
		release, err := n.BeforeWrite(ctx)
		if err != nil {
			return apns.Result{}, err
		}
		release()
	}
	f.mu.Lock()
	if f.down {
		f.mu.Unlock()
		return apns.Result{}, errors.New("connection refused")
	}
	f.sent = append(f.sent, n)
	hook, gone, refuse, status := f.onSend, f.gone, f.refuse, f.status
	f.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	if refuse {
		if status != 0 {
			return apns.Result{Status: status, Reason: "TooManyRequests"}, nil
		}
		return apns.Result{Status: 400, Reason: "BadTopic"}, nil
	}
	if strings.HasPrefix(n.Token, "dead") {
		return apns.Result{Status: 410, Reason: "Unregistered", InvalidSince: gone}, nil
	}
	return apns.Result{Status: 200}, nil
}

func (f *fakeAPNs) count(pushType string) int {
	n := 0
	for _, s := range f.sent {
		if s.PushType == pushType {
			n++
		}
	}
	return n
}

var tokens = []model.PushToken{{DeviceID: uuid.New(), Token: "aaaa", Env: apns.Sandbox, Locale: "en"},
	{DeviceID: uuid.New(), Token: "bbbb", Env: apns.Production, Locale: "de"}}

func service(now time.Time, prefs model.NotificationPrefs) (*Service, *fakeStore, *fakeAPNs) {
	rec, ready := 82, 78
	st := &fakeStore{claims: map[string]int{},
		recipient: store.Recipient{ID: uuid.New(), Loc: berlin, Prefs: prefs, Tokens: tokens},
		morning:   store.Morning{Recovery: &rec, Readiness: &ready, State: model.StateBalanced}}
	ap := &fakeAPNs{}
	s := &Service{St: st, apns: ap, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	st.clock = func() time.Time { return s.Now() }
	return s, st, ap
}

func morningEvent(day string) events.NotifyMessage {
	return events.NotifyMessage{Scored: &model.ScoredEvent{UserID: uuid.New(), Day: day}}
}

func TestPushKillSwitchForStaleReminder(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, berlin)
	last := now.Add(-StaleAfter - time.Hour)
	for _, tc := range []struct {
		name    string
		flag    *model.FeatureFlag
		listed  bool
		readErr error
		send    bool
		result  string
	}{
		{name: "missing", send: true, result: "sent"},
		{name: "disabled with allow-list", flag: &model.FeatureFlag{RolloutPct: 100}, listed: true, result: "disabled"},
		// The rollout and allow-list gate the app's prompt only: an enabled row at 0 % (a tester-only rollout)
		// must not silence the accounts that already registered a device.
		{name: "enabled outside rollout", flag: &model.FeatureFlag{Enabled: true}, send: true, result: "sent"},
		{name: "allow-listed", flag: &model.FeatureFlag{Enabled: true}, listed: true, send: true, result: "sent"},
		{name: "read error", readErr: errors.New("private flag read detail"), result: "flag_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, ap := service(now, model.NotificationPrefs{})
			st.recipient.LastSample = &last
			st.stale = []store.Recipient{st.recipient}
			st.flagsErr = tc.readErr
			if tc.flag != nil {
				flag := *tc.flag
				flag.Key = model.FlagPushEnabled
				if tc.listed {
					flag.AllowUserIDs = []uuid.UUID{st.recipient.ID}
				}
				st.flags = []model.FeatureFlag{flag}
			}
			var logs strings.Builder
			s.Log = logx.NewWriter(&logs, "notify", slog.LevelInfo)
			counter := metrics.PushNotifications.WithLabelValues(model.NotifySyncStale, tc.result)
			before := testutil.ToFloat64(counter)
			if err := s.CheckStale(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := len(ap.sent); (got > 0) != tc.send || (got > 0 && got != len(tokens)) {
				t.Fatalf("APNs received %d sends, want send = %t", got, tc.send)
			}
			if _, claimed := st.claims[key(now.Format(dayLayout), model.NotifySyncStale)]; claimed != tc.send {
				t.Fatalf("unexpected claims: %v", st.claims)
			}
			if want := before + 1; testutil.ToFloat64(counter) != want {
				t.Errorf("expected one %s result", tc.result)
			}
			if tc.readErr != nil && (!strings.Contains(logs.String(), `"level":"WARN"`) ||
				strings.Contains(logs.String(), tc.readErr.Error()) || strings.Contains(logs.String(), st.recipient.ID.String())) {
				t.Errorf("expected a warning without account or error details: %s", logs.String())
			}
			if tc.send {
				return
			}
			st.flags, st.flagsErr = nil, nil
			if err := s.CheckStale(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := len(ap.sent); got != len(tokens) {
				t.Errorf("later reminder sent to %d devices, want %d", got, len(tokens))
			}
		})
	}
}

func TestMorningSendsOncePerDay(t *testing.T) {
	now := time.Date(2026, 10, 19, 7, 30, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil {
		t.Fatal(err)
	}
	if ap.count(apns.PushAlert) != 2 || ap.count(apns.PushBackground) != 2 || st.claims[key("2026-10-19", model.NotifyMorningScore)] != 2 {
		t.Fatalf("sent %+v claims %v", ap.sent, st.claims)
	}
	var en, de []string
	for _, n := range ap.sent {
		if n.PushType == apns.PushAlert {
			var p struct {
				APS struct {
					Alert struct {
						Args []string `json:"title-loc-args"`
					} `json:"alert"`
				} `json:"aps"`
			}
			_ = json.Unmarshal(n.Payload, &p)
			if n.Token == "aaaa" {
				en = p.APS.Alert.Args
			} else {
				de = p.APS.Alert.Args
			}
		}
	}
	if en[0] != "82%" || de[0] != "82\u00a0%" {
		t.Fatalf("arguments per device language: en %v de %v", en, de)
	}
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil || len(ap.sent) != 4 {
		t.Fatalf("a redelivered event sends nothing: %v, %d sent", err, len(ap.sent))
	}
}

func TestMorningWaitsForQuietHoursAndRespectsPrefs(t *testing.T) {
	quiet := model.NotificationPrefs{QuietHours: &model.QuietHours{From: "22:30", To: "07:00"}}
	s, _, ap := service(time.Date(2026, 10, 19, 6, 20, 0, 0, berlin), quiet)
	err := s.Handle(context.Background(), morningEvent("2026-10-19"))
	if err == nil || err.Error() != events.Defer(40*time.Minute).Error() {
		t.Fatalf("deferred until 07:00: %v", err)
	}
	if ap.count(apns.PushBackground) != 2 || ap.count(apns.PushAlert) != 0 {
		t.Fatal("the silent refresh goes at once, the alert waits")
	}
	muted := model.NotificationPrefs{Categories: map[string]bool{model.NotifyMorningScore: false}}
	s, _, ap = service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), muted)
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil || ap.count(apns.PushAlert) != 0 {
		t.Fatalf("muted: %v %d", err, ap.count(apns.PushAlert))
	}
	s, _, ap = service(time.Date(2026, 10, 20, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil || len(ap.sent) != 0 {
		t.Fatal("yesterday's score is not sent today")
	}
}

func TestDeliveryPrunesAndRetries(t *testing.T) {
	s, st, _ := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	dead := model.PushToken{DeviceID: uuid.New(), Token: "dead1", Env: apns.Sandbox, UpdatedAt: s.Now().Add(-123456 * time.Microsecond)}
	st.recipient.Tokens = []model.PushToken{dead, {Token: "cccc", Env: apns.Sandbox}}
	before := testutil.ToFloat64(metrics.PushTokensPruned)
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil {
		t.Fatal(err)
	}
	if len(st.dropped) != 1 || st.dropped[0] != (pushBinding{st.recipient.ID, dead}) {
		t.Fatalf("a gone token is dropped (once, on the first send): %v", st.dropped)
	}
	if got := testutil.ToFloat64(metrics.PushTokensPruned) - before; got != 1 {
		t.Fatalf("pruned metric increased by %v, want 1", got)
	}

	s, st, _ = service(s.Now(), model.NotificationPrefs{})
	st.recipient.Tokens = []model.PushToken{dead, {Token: "cccc", Env: apns.Sandbox}}
	st.dropMiss = true
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil {
		t.Fatal(err)
	}
	if len(st.dropped) != 1 || st.dropped[0] != (pushBinding{st.recipient.ID, dead}) {
		t.Fatalf("a gone token still attempts to prune the loaded binding: %v", st.dropped)
	}
	if got := testutil.ToFloat64(metrics.PushTokensPruned) - before; got != 1 {
		t.Fatalf("pruned metric changed without a deletion: total increase %v", got)
	}

	s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	f := &recordingBindingStore{fakeStore: st}
	s.St = f
	ap.down = true
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err == nil {
		t.Fatal("APNs unreachable: the event is retried")
	}
	if len(st.claims) != 0 {
		t.Fatalf("and the claims are released for the retry: %v", st.claims)
	}
	if want := []string{"slot", "hold aaaa", "release aaaa", "hold bbbb", "release bbbb", "slot release"}; !slices.Equal(f.trace, want) {
		t.Fatalf("binding holds after transport failures = %v, want %v", f.trace, want)
	}
	ap.down = false
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil || ap.count(apns.PushAlert) != 2 {
		t.Fatalf("the retry sends: %v", err)
	}
	s.apns = nil
	st.claims = map[string]int{}
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil || len(st.claims) != 0 {
		t.Fatal("without APNs nothing is claimed")
	}
}

func TestSendAllHoldsBindingThroughEachSubmission(t *testing.T) {
	const day = "2026-10-19"
	s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	f := &recordingBindingStore{fakeStore: st}
	s.St = f
	r := st.recipient
	r.Tokens = []model.PushToken{tokens[0], {Token: "dead2", Env: apns.Sandbox}, tokens[1]}
	ap.onSend = func(n apns.Notification) {
		f.trace = append(f.trace, "send "+n.Token)
		if claim, ok := st.claims[key(day, Refresh)]; !ok || claim != -1 {
			t.Error("APNs received a request before the delivery had a claim")
		}
	}
	if err := s.deliver(t.Context(), &r, Refresh, day, apns.PushBackground, func(string) ([]byte, string, time.Time) {
		return SilentPayload(day), "", time.Time{}
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"slot",
		"hold aaaa", "send aaaa", "release aaaa", "delivered aaaa",
		"hold dead2", "send dead2", "release dead2", "drop dead2",
		"hold bbbb", "send bbbb", "release bbbb", "delivered bbbb",
		"slot release",
	}
	if !slices.Equal(f.trace, want) {
		t.Fatalf("submission trace = %v, want %v", f.trace, want)
	}
}

func requireBindingDeferred(t *testing.T, err error) {
	t.Helper()
	if after, ok := events.Deferred(err); !ok || after != time.Minute {
		t.Fatalf("want a one-minute deferral, got %v", err)
	}
}

func takeFakeBindingSlot(t *testing.T, st *fakeStore) func() {
	t.Helper()
	release, err := st.PushBindingSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return release
}

func TestStalledAPNsDefersConcurrentDeliveries(t *testing.T) {
	testStalledAPNsDefersDelivery(t, tokens[1:])
}

func TestDeferredDeliveryLeavesNoPartialClaim(t *testing.T) {
	testStalledAPNsDefersDelivery(t, []model.PushToken{tokens[1], {
		DeviceID: uuid.New(), Token: "cccc", Env: apns.Sandbox,
	}})
}

func testStalledAPNsDefersDelivery(t *testing.T, secondTokens []model.PushToken) {
	t.Helper()
	// Distinct days keep the two claims separate in the fake store.
	const firstDay, secondDay = "2026-10-19", "2026-10-20"
	now := time.Date(2026, 10, 20, 1, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	ended := now.Add(-90 * time.Minute)
	st.session = store.SessionNotice{Status: model.SessionCompleted, EndedAt: &ended}
	a, b := st.recipient, st.recipient
	a.Tokens, b.Tokens, b.ID = tokens[:1], secondTokens, uuid.New()
	owners := map[string]uuid.UUID{a.Tokens[0].Token: a.ID}
	for _, token := range b.Tokens {
		owners[token.Token] = b.ID
	}
	s.St = &accountPushStore{fakeStore: st, recipients: map[uuid.UUID]store.Recipient{a.ID: a, b.ID: b}, owners: owners}
	entered, resume := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	ap.onSend = func(n apns.Notification) {
		if n.Token == a.Tokens[0].Token {
			close(entered)
			<-resume
		}
	}
	ctx := t.Context()
	event := func(r store.Recipient, day string) events.NotifyMessage {
		return events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: r.ID, SessionID: uuid.New(), Day: day}}
	}
	first, second := event(a, firstDay), event(b, secondDay)
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- s.Handle(ctx, first) }()
	select {
	case <-entered:
	case err := <-firstDone:
		t.Fatalf("first delivery finished before reaching APNs: %v", err)
	case <-time.After(time.Second):
		t.Fatal("first delivery did not reach APNs")
	}

	const category = model.NotifySessionScored
	metric := metrics.PushNotifications.WithLabelValues(category, "binding_deferred")
	before := testutil.ToFloat64(metric)
	go func() { secondDone <- s.Handle(ctx, second) }()
	select {
	case err := <-secondDone:
		requireBindingDeferred(t, err)
	case <-time.After(time.Second):
		t.Fatal("second delivery did not defer while APNs was stalled")
	}
	if _, claimed := st.claims[key(secondDay, category)]; claimed || len(ap.sent) != 1 || len(st.checked) != 1 {
		t.Fatal("deferred delivery kept a claim, touched a binding, or submitted a push")
	}
	if got := testutil.ToFloat64(metric) - before; got != 1 {
		t.Errorf("binding_deferred increased by %v, want 1", got)
	}

	unblock()
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("first delivery did not finish")
	}
	if got := st.claims[key(firstDay, category)]; got != 1 {
		t.Fatalf("first delivery recorded %d devices, want 1", got)
	}
	for range 2 { // The retry sends. A repeat of the same event deduplicates.
		if err := s.Handle(ctx, second); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{a.Tokens[0].Token}
	for _, token := range b.Tokens {
		want = append(want, token.Token)
	}
	if got := st.claims[key(secondDay, category)]; got != len(b.Tokens) || !slices.Equal(st.delivered, want) || len(ap.sent) != len(want) {
		t.Fatalf("retry recorded %d devices and sent %d total pushes, want %d and %d", got, len(ap.sent), len(b.Tokens), len(want))
	}
}

func TestSendAllWithoutTokensDoesNotTakeBindingSlot(t *testing.T) {
	s, st, _ := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	f := &recordingBindingStore{fakeStore: st}
	s.St = f
	r := st.recipient
	r.Tokens = nil
	accepted, err, held := s.sendAll(t.Context(), &r, Refresh, apns.PushBackground, false, time.Time{}, nil, nil)
	if accepted != 0 || err != nil || held || len(f.trace) != 0 {
		t.Fatalf("no devices: accepted = %d, err = %v, held = %t, trace = %v", accepted, err, held, f.trace)
	}
}

func TestMorningBindingDeferralRetriesWithoutRepeatingRefresh(t *testing.T) {
	for _, deferAlert := range []bool{false, true} {
		name := "refresh"
		if deferAlert {
			name = "alert"
		}
		t.Run(name, func(t *testing.T) {
			const day = "2026-10-19"
			now := time.Date(2026, 10, 19, 8, 0, 0, 0, berlin)
			s, st, ap := service(now, model.NotificationPrefs{})
			st.recipient.Tokens = tokens[:1]
			var release func()
			if deferAlert {
				recording := &recordingBindingStore{fakeStore: st}
				recording.onSlotRelease = func() {
					recording.onSlotRelease = nil
					release = takeFakeBindingSlot(t, st)
				}
				s.St = recording
			} else {
				release = takeFakeBindingSlot(t, st)
			}
			ev := morningEvent(day)
			ev.Scored.UserID = st.recipient.ID
			requireBindingDeferred(t, s.Handle(t.Context(), ev))
			_, throttled := s.lastRefresh[refreshKey{user: st.recipient.ID}]
			_, refreshed := st.claims[key(day, Refresh)]
			_, alerted := st.held()[key(day, model.NotifyMorningScore)] // given back undelivered: the retry takes it over
			if throttled != deferAlert || refreshed != deferAlert || alerted || ap.count(apns.PushAlert) != 0 {
				t.Fatal("deferral left the wrong refresh window or claims, or sent the alert")
			}
			release()
			if err := s.Handle(t.Context(), ev); err != nil {
				t.Fatal(err)
			}
			if ap.count(apns.PushBackground) != 1 || ap.count(apns.PushAlert) != 1 {
				t.Fatal("retry must leave exactly one refresh and one alert sent")
			}
		})
	}
}

func TestBusyPushBindingReleasesClaimForRetry(t *testing.T) {
	const day = "2026-10-19"
	now := time.Date(2026, 10, 19, 8, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	st.recipient.Tokens = tokens[:1]
	st.session = store.SessionNotice{Status: model.SessionCompleted, EndedAt: &now}
	st.checkErr = store.ErrPushBindingBusy
	metric := metrics.PushNotifications.WithLabelValues(model.NotifySessionScored, "binding_busy")
	before := testutil.ToFloat64(metric)
	ev := events.NotifyMessage{SessionScored: &model.SessionScoredEvent{
		UserID: st.recipient.ID, SessionID: uuid.New(), Day: day,
	}}
	if err := s.Handle(t.Context(), ev); !errors.Is(err, store.ErrPushBindingBusy) {
		t.Fatalf("busy binding must return a retryable error, got %v", err)
	}
	if len(ap.sent) != 0 || len(st.claims) != 0 {
		t.Fatal("a busy binding must receive no push and leave no claim")
	}
	if got := testutil.ToFloat64(metric) - before; got != 1 {
		t.Errorf("binding_busy increased by %v, want 1", got)
	}

	st.checkErr = nil
	if err := s.Handle(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if got := ap.count(apns.PushAlert); got != 1 || st.claims[key(day, model.NotifySessionScored)] != 1 {
		t.Fatalf("retried alert requests = %d, claims = %v, want one delivery", got, st.claims)
	}
}

// D327: another account signs in on an install between the morning's silent
// refresh and its alert. The alert reads the binding again right before it goes
// and skips that install; the other device still gets it.
func TestMorningAlertSkipsAnInstallHandedOffAfterTheRefresh(t *testing.T) {
	s, st, ap := service(time.Date(2026, 10, 19, 7, 30, 0, 0, berlin), model.NotificationPrefs{})
	ap.onSend = func(n apns.Notification) {
		if n.PushType == apns.PushBackground && n.Token == "aaaa" {
			st.move("aaaa")
		}
	}
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil {
		t.Fatal(err)
	}
	if ap.count(apns.PushBackground) != 2 {
		t.Fatalf("the refresh went to both installs before the handoff: %+v", ap.sent)
	}
	for _, n := range ap.sent {
		if n.PushType == apns.PushAlert && n.Token == "aaaa" {
			t.Fatal("the alert went to the install another account signed in on")
		}
	}
	if ap.count(apns.PushAlert) != 1 || st.claims[key("2026-10-19", model.NotifyMorningScore)] != 1 {
		t.Fatalf("the other install still gets the alert: %+v claims %v", ap.sent, st.claims)
	}
	if want := []string{"aaaa", "bbbb", "aaaa", "bbbb"}; !slices.Equal(st.checked, want) {
		t.Fatalf("each send reads its binding first: checked %v, want %v", st.checked, want)
	}
}

// The per-sync silent refresh reads the binding before it goes as well, and a
// binding it cannot read is not sent to: the morning event is retried.
func TestSendsSkipMovedOrUnreadableBindings(t *testing.T) {
	s, st, ap := service(time.Date(2026, 10, 19, 12, 0, 0, 0, berlin), model.NotificationPrefs{})
	st.move("bbbb")
	ev := events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: "2026-10-19"}}
	if err := s.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(ap.sent) != 1 || ap.sent[0].Token != "aaaa" {
		t.Fatalf("refresh to the moved install: %+v", ap.sent)
	}

	s, st, ap = service(time.Date(2026, 10, 19, 7, 30, 0, 0, berlin), model.NotificationPrefs{})
	st.checkErr = errors.New("db down")
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err == nil {
		t.Fatal("an unreadable binding makes the event fail for a retry")
	}
	if len(ap.sent) != 0 || len(st.claims) != 0 {
		t.Fatalf("nothing is sent and the claim is released: %+v %v", ap.sent, st.claims)
	}
}

// D327: APNs' 410 carries when the token stopped being valid; notify passes it
// on, so a binding registered after that time is kept (the store's test pins the
// SQL). A 400 BadDeviceToken carries none.
func TestGoneTokenPassesTheInvalidationTime(t *testing.T) {
	s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	ap.gone = time.UnixMilli(1792386000123)
	st.recipient.Tokens = []model.PushToken{{DeviceID: uuid.New(), Token: "dead2", Env: apns.Sandbox}}
	if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil {
		t.Fatal(err)
	}
	if len(st.dropSince) != 1 || !st.dropSince[0].Equal(ap.gone) {
		t.Fatalf("drop got invalidation time %v, want %v", st.dropSince, ap.gone)
	}
}

func TestSessionNotifications(t *testing.T) {
	now := time.Date(2026, 10, 19, 19, 0, 0, 0, berlin)
	ended, strain := now.Add(-20*time.Minute), 11.2
	notice := store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain,
		PRs: []store.PRNotice{{ExerciseEN: "Bench press", ExerciseDE: "Bankdrücken", Kind: model.PRE1RM, Value: 101.3}}}
	ev := events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: uuid.New(), SessionID: uuid.New(), Day: "2026-10-19"}}

	s, st, ap := service(now, model.NotificationPrefs{})
	st.session = notice
	ev.SessionScored.UserID = st.recipient.ID
	if err := s.Handle(context.Background(), ev); err != nil || len(ap.sent) != 2 || !strings.Contains(string(ap.sent[0].Payload), "SESSION_SCORED_BODY_PR") {
		t.Fatalf("session scored: %v %+v", err, ap.sent)
	}
	want := map[string]string{"category": model.NotifySessionScored, "day": ev.SessionScored.Day,
		"url": site + "/train/session/" + ev.SessionScored.SessionID.String()}
	for _, n := range ap.sent {
		assertPushAccount(t, n.Payload, st.recipient.ID, want)
	}
	s, st, ap = service(now, model.NotificationPrefs{Categories: map[string]bool{model.NotifySessionScored: false}})
	st.session = notice
	ev.SessionScored.UserID = st.recipient.ID
	_ = s.Handle(context.Background(), ev)
	if len(ap.sent) != 2 || !strings.Contains(string(ap.sent[1].Payload), "Bankdrücken") || st.claims[key("2026-10-19", model.NotifyPR)] != 2 {
		t.Fatalf("records only: %+v", ap.sent)
	}
	want["category"] = model.NotifyPR
	for _, n := range ap.sent {
		assertPushAccount(t, n.Payload, st.recipient.ID, want)
	}
	s, st, ap = service(now, model.NotificationPrefs{})
	old := now.Add(-13 * time.Hour)
	st.session = notice
	st.session.EndedAt = &old
	if _ = s.Handle(context.Background(), ev); len(ap.sent) != 0 {
		t.Fatal("a session replayed long after is not announced")
	}
	s, st, ap = service(now, model.NotificationPrefs{QuietHours: &model.QuietHours{From: "18:00", To: "20:00"}})
	st.session = notice
	if _ = s.Handle(context.Background(), ev); len(ap.sent) != 0 {
		t.Fatal("quiet hours drop it")
	}
}

// D327: an alert with health values goes out deliver-now-or-never
// (apns-expiration 0), so APNs never stores it for an offline phone whose token
// another account may take over. Silent refreshes and SYNC_STALE keep theirs.
func TestExpirationPerKind(t *testing.T) {
	morningAt := time.Date(2026, 10, 19, 7, 30, 0, 0, berlin)
	sessionAt := time.Date(2026, 10, 19, 19, 0, 0, 0, berlin)
	ended, strain := sessionAt.Add(-20*time.Minute), 11.2
	notice := store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain,
		PRs: []store.PRNotice{{ExerciseEN: "Bench press", ExerciseDE: "Bankdrücken", Kind: model.PRE1RM, Value: 101.3}}}
	session := events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: uuid.New(), SessionID: uuid.New(), Day: "2026-10-19"}}

	// expect checks every push of a kind (category prefix of the collapse id).
	expect := func(t *testing.T, sent []apns.Notification, prefix string, want time.Time) {
		t.Helper()
		n := 0
		for _, s := range sent {
			if strings.HasPrefix(s.CollapseID, prefix) {
				n++
				if !s.Expiration.Equal(want) {
					t.Errorf("%s: expiration %v, want %v", s.CollapseID, s.Expiration, want)
				}
			}
		}
		if n == 0 {
			t.Errorf("no %s push sent: %+v", prefix, sent)
		}
	}

	t.Run("morning score and its refresh", func(t *testing.T) {
		s, _, ap := service(morningAt, model.NotificationPrefs{})
		if err := s.Handle(context.Background(), morningEvent("2026-10-19")); err != nil {
			t.Fatal(err)
		}
		expect(t, ap.sent, model.NotifyMorningScore+"-", apns.Immediately)
		expect(t, ap.sent, "refresh-", morningAt.Add(6*time.Hour))
	})
	t.Run("session scored", func(t *testing.T) {
		s, st, ap := service(sessionAt, model.NotificationPrefs{})
		st.session = notice
		if err := s.Handle(context.Background(), session); err != nil {
			t.Fatal(err)
		}
		expect(t, ap.sent, model.NotifySessionScored+"-", apns.Immediately)
	})
	t.Run("record", func(t *testing.T) {
		s, st, ap := service(sessionAt, model.NotificationPrefs{Categories: map[string]bool{model.NotifySessionScored: false}})
		st.session = notice
		if err := s.Handle(context.Background(), session); err != nil {
			t.Fatal(err)
		}
		expect(t, ap.sent, model.NotifyPR+"-", apns.Immediately)
	})
	t.Run("sync stale", func(t *testing.T) {
		now := time.Date(2026, 10, 19, 12, 0, 0, 0, berlin)
		s, st, ap := service(now, model.NotificationPrefs{})
		old := now.Add(-21 * time.Hour)
		r := st.recipient
		r.LastSample = &old
		st.stale = []store.Recipient{r}
		if err := s.CheckStale(context.Background()); err != nil {
			t.Fatal(err)
		}
		expect(t, ap.sent, model.NotifySyncStale+"-", now.Add(6*time.Hour))
	})
	t.Run("refresh after sync", func(t *testing.T) {
		now := time.Date(2026, 10, 21, 8, 0, 0, 0, berlin)
		s, st, ap := service(now, model.NotificationPrefs{})
		if err := s.Handle(context.Background(), events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: "2026-10-21"}}); err != nil {
			t.Fatal(err)
		}
		expect(t, ap.sent, "refresh-", now.Add(6*time.Hour))
	})
}

func TestCheckStale(t *testing.T) {
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	old, fresh := now.Add(-21*time.Hour), now.Add(-2*time.Hour)
	stale := st.recipient
	stale.LastSample = &old
	active := st.recipient
	active.ID, active.LastSample = uuid.New(), &fresh
	gone := st.recipient
	gone.ID, gone.LastSample = uuid.New(), nil
	st.stale = []store.Recipient{stale, active, gone}
	if err := s.CheckStale(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ap.sent) != 2 || !strings.Contains(string(ap.sent[0].Payload), `"loc-args":["21"]`) {
		t.Fatalf("only the stale user, both devices: %+v", ap.sent)
	}
	for _, n := range ap.sent {
		assertPushAccount(t, n.Payload, stale.ID, map[string]string{"category": model.NotifySyncStale, "day": "2026-10-19"})
	}
	_ = s.CheckStale(context.Background())
	if len(ap.sent) != 2 {
		t.Fatal("once per day")
	}
	s.Now = func() time.Time { return time.Date(2026, 10, 19, 22, 0, 0, 0, berlin) }
	st.claims = map[string]int{}
	_ = s.CheckStale(context.Background())
	if len(ap.sent) != 2 {
		t.Fatal("not at night")
	}
}

// The shutdown ends the stale check between two users: nothing is sent once the
// context has ended, the claims stay free for the next pass, and the error says why.
func TestCheckStaleRetriesBindingDeferralNextTick(t *testing.T) {
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	last := now.Add(-StaleAfter - time.Hour)
	st.recipient.LastSample, st.recipient.Tokens = &last, tokens[:1]
	st.stale = []store.Recipient{st.recipient}
	var logs bytes.Buffer
	s.Log = logx.NewWriter(&logs, "notify", slog.LevelDebug)
	release := takeFakeBindingSlot(t, st)
	if err := s.CheckStale(t.Context()); err != nil || len(st.claims) != 0 || len(ap.sent) != 0 {
		t.Fatalf("deferred tick: err %v, claims %d, sends %d", err, len(st.claims), len(ap.sent))
	}
	line := requireOnlyDecisionLogs(t, logs.String(), 1)[0]
	checkDecision(t, line, "stale check", model.NotifySyncStale, now.Format(time.DateOnly), "deferred", "binding_busy", nil)
	release()
	if err := s.CheckStale(t.Context()); err != nil || len(ap.sent) != 1 || st.claims[key(now.Format(time.DateOnly), model.NotifySyncStale)] != 1 {
		t.Fatalf("next tick: err %v, claims %d, sends %d", err, len(st.claims), len(ap.sent))
	}
}

func TestCheckStaleStopsWhenTheContextEnds(t *testing.T) {
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	old := now.Add(-21 * time.Hour)
	stale := st.recipient
	stale.LastSample = &old
	st.stale = []store.Recipient{stale, stale}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.CheckStale(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("CheckStale = %v, want context.Canceled", err)
	}
	if len(ap.sent) != 0 || len(st.claims) != 0 {
		t.Fatalf("sent %d, claimed %v after the context ended", len(ap.sent), st.claims)
	}
}

// D92: a silent refresh after a sync's days are scored. Redelivery within
// RefreshEvery is throttled, and the refresh does not need a daily claim.
func TestRefreshAfterSync(t *testing.T) {
	now := time.Date(2026, 10, 21, 8, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	clock := now
	s.Now = func() time.Time { return clock }
	ev := events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: "2026-10-21"}}
	if err := s.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if ap.count(apns.PushBackground) != len(tokens) || len(st.claims) != 0 {
		t.Fatalf("one silent push per device, no daily claim: %d sent, claims %v", ap.count(apns.PushBackground), st.claims)
	}
	for _, n := range ap.sent {
		assertPushAccount(t, n.Payload, st.recipient.ID, map[string]string{"kind": "refresh", "day": ev.Refresh.Day})
		if n.CollapseID != "refresh-2026-10-21" {
			t.Errorf("collapse id = %s", n.CollapseID)
		}
	}
	clock = now.Add(4 * time.Minute)
	_ = s.Handle(context.Background(), ev)
	if ap.count(apns.PushBackground) != len(tokens) {
		t.Fatal("within five minutes: throttled")
	}
	clock = now.Add(6 * time.Minute)
	_ = s.Handle(context.Background(), ev)
	if ap.count(apns.PushBackground) != 2*len(tokens) {
		t.Fatal("after five minutes: sent again")
	}
}

func TestRefreshThrottle(t *testing.T) {
	type step struct {
		minutes int
		reason  string
		sent    bool
	}
	for _, tc := range []struct {
		name    string
		morning bool
		steps   []step
	}{
		{"connect then sync", false, []step{{0, model.ReasonConnect, true}, {1, model.ReasonSync, true}}},
		{"sync then connect and sync", false, []step{{0, model.ReasonSync, true}, {1, model.ReasonConnect, false}, {2, model.ReasonSync, false}}},
		{"repeated connect", false, []step{{0, model.ReasonConnect, true}, {1, model.ReasonConnect, false}, {6, model.ReasonConnect, true}}},
		{"connect then legacy refresh", false, []step{{0, model.ReasonConnect, true}, {1, "", true}}},
		{"morning then sync", true, []step{{1, model.ReasonSync, false}}},
		{"disconnect then import and unknown reason", false, []step{{0, model.ReasonDisconnect, true}, {1, model.ReasonImport, true}, {2, "unknown", false}}},
		{"connect then unknown reason", false, []step{{0, model.ReasonConnect, true}, {1, "unknown", true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const day = "2026-10-21"
			now := time.Date(2026, 10, 21, 8, 0, 0, 0, berlin)
			s, st, ap := service(now, model.NotificationPrefs{})
			clock := now
			s.Now = func() time.Time { return clock }
			if tc.morning {
				morning := morningEvent(day)
				morning.Scored.UserID = st.recipient.ID
				if err := s.Handle(t.Context(), morning); err != nil {
					t.Fatal(err)
				}
				if got := ap.count(apns.PushBackground); got != len(tokens) {
					t.Fatalf("morning refresh sent %d pushes, want %d", got, len(tokens))
				}
			}
			for _, step := range tc.steps {
				clock = now.Add(time.Duration(step.minutes) * time.Minute)
				body := fmt.Sprintf(`{"user_id":%q,"day":%q}`, st.recipient.ID.String(), day)
				if step.reason != "" {
					body = fmt.Sprintf(`{"user_id":%q,"day":%q,"reason":%q}`, st.recipient.ID.String(), day, step.reason)
				}
				ev, err := events.DecodeNotify(events.KeyRefresh, []byte(body))
				if err != nil {
					t.Fatal(err)
				}
				before := ap.count(apns.PushBackground)
				if err := s.Handle(t.Context(), ev); err != nil {
					t.Fatal(err)
				}
				want := 0
				if step.sent {
					want = len(tokens)
				}
				if got := ap.count(apns.PushBackground) - before; got != want {
					t.Errorf("minute %d, reason %q: sent %d pushes, want %d", step.minutes, step.reason, got, want)
				}
			}
		})
	}
}

func TestRefreshNotAcknowledgedWithoutADevice(t *testing.T) {
	unreadable := errors.New("binding unreadable")
	for _, tc := range []struct {
		name       string
		bindingErr error
		slotBusy   bool
		down       bool
		flagsErr   bool
		disabled   bool
		status     int
		wantErr    bool
	}{
		{name: "slot deferred", slotBusy: true, wantErr: true},
		{name: "binding busy", bindingErr: store.ErrPushBindingBusy, wantErr: true},
		{name: "binding unreadable", bindingErr: unreadable, wantErr: true},
		{name: "transport failure", down: true, wantErr: true},
		{name: "APNs 503", status: http.StatusServiceUnavailable, wantErr: true},
		{name: "APNs 429", status: http.StatusTooManyRequests, wantErr: true},
		{name: "flag read", flagsErr: true, wantErr: true},
		{name: "push disabled", disabled: true},
		{name: "gone", status: http.StatusGone},
		{name: "final refusal", status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const day = "2026-10-21"
			s, st, ap := service(time.Date(2026, 10, 21, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
			st.recipient.Tokens = tokens[:1]
			if tc.status == http.StatusGone {
				st.recipient.Tokens = []model.PushToken{{Token: "dead1", Env: apns.Sandbox}}
			} else {
				ap.status, ap.refuse = tc.status, tc.status != 0
			}
			st.checkErr, ap.down = tc.bindingErr, tc.down
			if tc.flagsErr {
				st.flagsErr = errDB
			}
			if tc.disabled {
				st.flags = []model.FeatureFlag{{Key: model.FlagPushEnabled, Enabled: false}}
			}
			var release func()
			if tc.slotBusy {
				release = takeFakeBindingSlot(t, st)
			}
			ev := events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: day, Reason: model.ReasonConnect}}
			err := s.Handle(t.Context(), ev)
			if tc.slotBusy {
				requireBindingDeferred(t, err)
			} else if (err != nil) != tc.wantErr || tc.bindingErr != nil && !errors.Is(err, tc.bindingErr) {
				t.Fatalf("err = %v, want retryable error %t", err, tc.wantErr)
			}
			_, throttled := s.lastRefresh[refreshKey{user: st.recipient.ID, provider: true}]
			if throttled == tc.wantErr {
				t.Fatalf("provider throttle window recorded = %t after %s", throttled, tc.name)
			}
			st.checkErr, st.flagsErr, ap.down, ap.refuse = nil, nil, false, false
			if release != nil {
				release()
			}
			before := ap.count(apns.PushBackground)
			if tc.wantErr {
				if err := s.Handle(t.Context(), ev); err != nil || ap.count(apns.PushBackground) != before+1 {
					t.Fatalf("retry inside the throttle window did not send: %v", err)
				}
				return
			}
			want := 0
			if tc.status != 0 {
				want = 1
			}
			if before != want {
				t.Fatalf("after %s: got %d APNs requests, want %d", tc.name, before, want)
			}
		})
	}
}

func TestFailedRefreshKeepsNewerThrottleEntry(t *testing.T) {
	const day = "2026-10-21"
	now := time.Date(2026, 10, 21, 8, 0, 0, 0, berlin)
	s, st, ap := service(now, model.NotificationPrefs{})
	st.recipient.Tokens = tokens[:1]
	key := refreshKey{user: st.recipient.ID}
	newer := now.Add(RefreshEvery)
	ap.refuse, ap.status = true, http.StatusServiceUnavailable
	ap.onSend = func(apns.Notification) {
		if s.refreshed(st.recipient.ID, newer, false) {
			t.Error("newer refresh unexpectedly throttled")
		}
	}
	ev := events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: day}}
	if err := s.Handle(t.Context(), ev); err == nil {
		t.Fatal("want a retry after the failed refresh")
	}
	if got := s.lastRefresh[key]; got != newer {
		t.Fatalf("throttle entry = %v, want newer entry %v", got, newer)
	}
}

func TestRefreshAcknowledgesPartialDelivery(t *testing.T) {
	const day = "2026-10-21"
	s, st, ap := service(time.Date(2026, 10, 21, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	ap.onSend = func(apns.Notification) { // APNs accepts the first push and refuses the second.
		ap.refuse, ap.status = true, http.StatusServiceUnavailable
	}
	ev := events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: st.recipient.ID, Day: day}}
	for range 2 {
		if err := s.Handle(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(st.delivered) != 1 || ap.count(apns.PushBackground) != 2 {
		t.Fatal("one accepted refresh must keep the window even if the second device could retry")
	}
}

// D100: without publish dedup a session.scored can arrive twice; the claim per user,
// day and category keeps it to one push (scored: TestMorningSendsOncePerDay; refresh:
// the 5-minute throttle in TestRefreshAfterSync).
func TestDuplicateSessionScoredSendsOnce(t *testing.T) {
	now := time.Date(2026, 10, 19, 19, 0, 0, 0, berlin)
	ended, strain := now.Add(-20*time.Minute), 11.2
	s, st, ap := service(now, model.NotificationPrefs{})
	st.session = store.SessionNotice{Title: "Upper A", Status: model.SessionCompleted, EndedAt: &ended, Strain: &strain}
	ev := events.NotifyMessage{SessionScored: &model.SessionScoredEvent{UserID: uuid.New(), SessionID: uuid.New(), Day: "2026-10-19"}}
	for range 3 {
		if err := s.Handle(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(ap.sent) != len(tokens) {
		t.Fatalf("three deliveries, one push per device: %d sent", len(ap.sent))
	}
}

func TestMorningExpiresAtSkippedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	for i, day := range []string{"2026-09-05", "2026-09-06"} {
		want := time.Date(2026, 9, 6+i, 4-i, 0, 0, 0, time.UTC)
		if got := Morning(day, 80, nil, model.StateBalanced, loc, "en", false).Expires; !got.Equal(want) {
			t.Errorf("%s expiry = %s, want %s", day, got, want)
		}
	}
}

func TestQuietUntilSkippedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	prefs := model.NotificationPrefs{QuietHours: &model.QuietHours{From: "22:00", To: "00:00"}}
	now := time.Date(2026, 9, 5, 23, 30, 0, 0, loc)
	want := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)
	if got, quiet := QuietUntil(prefs, now); !quiet || !got.Equal(want) {
		t.Fatalf("quiet until %s (%t), want %s", got, quiet, want)
	}
}

const examplePushAccount = "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01"

func TestWithAccount(t *testing.T) {
	account := uuid.MustParse("0F3C9A52-6A1E-4D0B-9C61-6D3F0A1B2C01")
	const aps = `"aps":{"sound":"default","content-available":1}`
	for _, tc := range []struct {
		name     string
		payload  string
		wantRYFT string
	}{
		{
			name:     "preserves existing keys",
			payload:  `{` + aps + `,"extra":9007199254740993,"ryft":{"category":"PR","day":"2026-10-19","url":"https://ryftlab.de","kind":"refresh","extra":[true,null]}}`,
			wantRYFT: `{"account":"` + examplePushAccount + `","category":"PR","day":"2026-10-19","extra":[true,null],"kind":"refresh","url":"https://ryftlab.de"}`,
		},
		{
			name:     "creates ryft",
			payload:  `{` + aps + `}`,
			wantRYFT: `{"account":"` + examplePushAccount + `"}`,
		},
		{
			name:     "replaces foreign account",
			payload:  `{` + aps + `,"ryft":{"account":"5f0e8c1a-6c1b-4a4e-9d55-1f1d2f6a3b7c","kind":"refresh"}}`,
			wantRYFT: `{"account":"` + examplePushAccount + `","kind":"refresh"}`,
		},
		{name: "invalid JSON", payload: `{"ryft":`},
		{name: "trailing JSON", payload: `{} {}`},
		{name: "null payload", payload: `null`},
		{name: "array payload", payload: `[]`},
		{name: "null ryft", payload: `{"ryft":null}`},
		{name: "array ryft", payload: `{"ryft":[]}`},
		{name: "string ryft", payload: `{"ryft":"refresh"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := WithAccount([]byte(tc.payload), account)
			if tc.wantRYFT == "" {
				if err == nil || got != nil {
					t.Error("invalid payload must return an error and no bytes")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var before, after map[string]json.RawMessage
			if json.Unmarshal([]byte(tc.payload), &before) != nil || json.Unmarshal(got, &after) != nil {
				t.Fatal("could not decode the input or stamped payload")
			}
			if string(after["ryft"]) != tc.wantRYFT {
				t.Error("stamped ryft differs from the expected object")
			}
			delete(before, "ryft")
			delete(after, "ryft")
			if !maps.EqualFunc(before, after, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
				t.Error("aps or another top-level value changed")
			}
		})
	}
}

func assertPushAccount(t *testing.T, payload []byte, account uuid.UUID, otherKeys map[string]string) {
	t.Helper()
	var body struct {
		RYFT map[string]string `json:"ryft"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatal("sent payload is not valid")
	}
	if body.RYFT["account"] != account.String() {
		t.Error("payload does not carry the recipient account")
	}
	delete(body.RYFT, "account")
	if !maps.Equal(body.RYFT, otherKeys) {
		t.Error("other ryft keys changed")
	}
}

func TestSentMorningPayloadGolden(t *testing.T) {
	const day = "2026-10-19"
	s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
	st.recipient.ID = uuid.MustParse(examplePushAccount)
	st.recipient.Tokens = tokens[:1]
	ev := events.NotifyMessage{Scored: &model.ScoredEvent{UserID: st.recipient.ID, Day: day}}
	if err := s.Handle(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if len(ap.sent) != 2 {
		t.Fatalf("APNs received %d pushes, want 2", len(ap.sent))
	}
	const silent = `{"aps":{"content-available":1},"ryft":{"account":"` + examplePushAccount + `","day":"2026-10-19","kind":"refresh"}}`
	const alert = `{"aps":{"alert":{"loc-args":["78"],"loc-key":"MORNING_SCORE_BODY_BALANCED","title-loc-args":["82%"],"title-loc-key":"MORNING_SCORE_TITLE"},"category":"MORNING_SCORE","mutable-content":1,"sound":"default","thread-id":"MORNING_SCORE"},"ryft":{"account":"` + examplePushAccount + `","category":"MORNING_SCORE","day":"2026-10-19","url":"https://ryftlab.de/day/2026-10-19"}}`
	if ap.sent[0].PushType != apns.PushBackground || string(ap.sent[0].Payload) != silent {
		t.Error("sent silent refresh differs from its golden payload")
	}
	if ap.sent[1].PushType != apns.PushAlert || string(ap.sent[1].Payload) != alert {
		t.Error("sent morning alert differs from its golden payload")
	}
}

type accountPushStore struct {
	*fakeStore
	recipients map[uuid.UUID]store.Recipient
	owners     map[string]uuid.UUID
}

func (f *accountPushStore) Recipient(_ context.Context, user uuid.UUID) (store.Recipient, error) {
	r, ok := f.recipients[user]
	if !ok {
		return r, store.ErrNotFound
	}
	return r, nil
}

func (f *accountPushStore) HoldPushBinding(ctx context.Context, user uuid.UUID, token model.PushToken) (func(), error) {
	if f.owners[token.Token] != user {
		return nil, store.ErrPushBindingChanged
	}
	return f.fakeStore.HoldPushBinding(ctx, user, token)
}

func TestPushPayloadAccountsAcrossBindings(t *testing.T) {
	const day = "2026-10-19"
	for _, rebind := range []bool{false, true} {
		name := "separate devices"
		if rebind {
			name = "shared device re-registered"
		}
		t.Run(name, func(t *testing.T) {
			s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
			a, b := st.recipient, st.recipient
			a.Tokens, b.Tokens = tokens[:1], tokens[1:]
			b.ID = uuid.New()
			owners := map[string]uuid.UUID{a.Tokens[0].Token: a.ID, b.Tokens[0].Token: b.ID}
			if rebind {
				b.Tokens = a.Tokens
				owners[b.Tokens[0].Token] = b.ID // A's loaded recipient still has the old binding.
			}
			s.St = &accountPushStore{fakeStore: st, recipients: map[uuid.UUID]store.Recipient{a.ID: a, b.ID: b}, owners: owners}
			for _, r := range []store.Recipient{a, b} {
				before := len(ap.sent)
				ev := events.NotifyMessage{Refresh: &model.RefreshEvent{UserID: r.ID, Day: day}}
				if err := s.Handle(t.Context(), ev); err != nil {
					t.Fatal(err)
				}
				if rebind && r.ID == a.ID {
					if len(ap.sent) != before {
						t.Error("the previous account reached the re-registered device")
					}
					continue
				}
				if len(ap.sent) != before+1 || ap.sent[before].Token != r.Tokens[0].Token {
					t.Fatal("the current account did not reach its own device exactly once")
				}
				assertPushAccount(t, ap.sent[before].Payload, r.ID, map[string]string{"day": day, "kind": "refresh"})
			}
		})
	}
}

func TestAccountStampFailureClaims(t *testing.T) {
	const day = "2026-10-19"
	for _, tc := range []struct {
		name     string
		accepted int
	}{
		{name: "all devices fail"},
		{name: "one device accepts", accepted: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, ap := service(time.Date(2026, 10, 19, 8, 0, 0, 0, berlin), model.NotificationPrefs{})
			f := &recordingBindingStore{fakeStore: st}
			s.St = f
			r := st.recipient
			var logs strings.Builder
			s.Log = logx.NewWriter(&logs, "notify", slog.LevelDebug)
			build := func(lang string) ([]byte, string, time.Time) {
				if tc.accepted > 0 && lang == "en" {
					return SilentPayload(day), "", time.Time{}
				}
				return []byte(`{"ryft":"private fixture"}`), "", time.Time{}
			}
			err := s.deliver(t.Context(), &r, Refresh, day, apns.PushBackground, build)
			if tc.accepted == 0 {
				if err == nil || err.Error() != "push ryft must be a JSON object" {
					t.Error("stamping failure must return a fixed error for retry")
				}
			} else if err != nil {
				t.Error("partial delivery must keep the claim and finish")
			}
			if len(ap.sent) != tc.accepted || len(st.delivered) != tc.accepted {
				t.Fatal("a device with an invalid payload was sent to or recorded as delivered")
			}
			if len(st.dropped) != 0 || !slices.Equal(r.Tokens, st.recipient.Tokens) {
				t.Fatal("a stamping failure changed a device binding")
			}
			if len(f.trace) < 2 || !slices.Equal(f.trace[len(f.trace)-2:], []string{"release bbbb", "slot release"}) {
				t.Fatalf("the invalid payload left a binding hold open: %v", f.trace)
			}
			devices, claimed := st.claims[key(day, Refresh)]
			if claimed != (tc.accepted > 0) || devices != tc.accepted {
				t.Fatalf("claim present = %t with %d devices after %d deliveries", claimed, devices, tc.accepted)
			}
			if err := s.deliver(t.Context(), &r, Refresh, day, apns.PushBackground, func(string) ([]byte, string, time.Time) {
				return SilentPayload(day), "", time.Time{}
			}); err != nil {
				t.Fatal(err)
			}
			want := len(r.Tokens)
			if claimed {
				want = tc.accepted
			}
			if len(ap.sent) != want || st.claims[key(day, Refresh)] != want {
				t.Fatal("retry must send after a full failure and skip a recorded delivery")
			}
			for _, detail := range []string{r.ID.String(), "private fixture", "content-available"} {
				if strings.Contains(logs.String(), detail) {
					t.Error("a log line included the stamped account or payload")
				}
			}
		})
	}
}

func TestCheckStaleStopsOnConsentChange(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		withdraw, regrant, want int
	}{
		{"before first send", 1, 0, 0},
		{"between devices", 2, 0, 1},
		{"new grant between devices", 0, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 10, 19, 12, 0, 0, 0, berlin)
			s, st, ap := service(now, model.NotificationPrefs{})
			last := now.Add(-StaleAfter - time.Hour)
			st.recipient.LastSample = &last
			st.stale = []store.Recipient{st.recipient}
			st.withdrawAt, st.regrantAt = tc.withdraw, tc.regrant
			if err := s.CheckStale(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(ap.sent) != tc.want {
				t.Fatalf("sent %d, want %d", len(ap.sent), tc.want)
			}
		})
	}
}
