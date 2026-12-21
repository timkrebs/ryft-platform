package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// D435: as ryft_notify (its grants), the activity list skips claimed workouts, a copy whose fold chain or
// hidden duplicate was announced, sessions, duplicates, old workouts and an account without consent.
func TestScoredActivitiesAsNotify(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, u := range []uuid.UUID{a} {
		if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, u); err != nil {
			t.Fatal(err)
		}
	}
	workout := func(user uuid.UUID, ended time.Time, strain *float64, source string, duplicateOf *uuid.UUID) uuid.UUID {
		id := uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO workouts (id, user_id, activity, start_at, end_at, source, strain, duplicate_of)
			VALUES ($1, $2, 'running', $3, $4, $5, $6, $7)`, id, user, ended.Add(-time.Hour), ended, source, strain, duplicateOf); err != nil {
			t.Fatal(err)
		}
		return id
	}
	nine := 9.4
	fresh := workout(a, now.Add(-time.Hour), &nine, "com.apple.health", nil)
	// Not listed: no strain yet, past the horizon, a strength session's, shown under fresh, b has no consent.
	workout(a, now.Add(-time.Hour), nil, "com.apple.health", nil)
	workout(a, now.Add(-13*time.Hour), &nine, "com.apple.health", nil)
	workout(a, now.Add(-time.Hour), &nine, model.SessionSource, nil)
	workout(a, now.Add(-time.Hour), &nine, "garmin", &fresh)
	workout(b, now.Add(-time.Hour), &nine, "com.apple.health", nil)
	list, err := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != fresh || list[0].Strain != nine {
		t.Fatalf("only the fresh scored workout: %+v", list)
	}
	if got, _ := ns.ScoredActivities(ctx, b, now.Add(-12*time.Hour)); len(got) != 0 {
		t.Fatalf("no consent, no activity: %+v", got)
	}

	// Announce fresh, then a newer copy replaces it (RFT-216's fold): the copy is the same activity.
	if ok, err := ns.ClaimNotification(ctx, a, "2026-12-15", ActivityClaim(fresh)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	copyID := workout(a, now.Add(-time.Hour), &nine, "com.apple.health", nil)
	if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id, id, kept_id) VALUES ($1, $2, $3)`, a, fresh, copyID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM workouts WHERE user_id=$1 AND id=$2`, a, fresh); err != nil {
		t.Fatal(err)
	}
	if got, err := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("a folded copy of an announced workout is not announced again: %+v %v", got, err)
	}

	// An announced cross-source duplicate that a newer primary now hides: not announced again either.
	garmin := workout(a, now.Add(-30*time.Minute), &nine, "garmin", nil)
	if ok, err := ns.ClaimNotification(ctx, a, "2026-12-15", ActivityClaim(garmin)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	watch := workout(a, now.Add(-30*time.Minute), &nine, "com.apple.health", nil)
	if _, err := pool.Exec(ctx, `UPDATE workouts SET duplicate_of=$3 WHERE user_id=$1 AND id=$2`, a, garmin, watch); err != nil {
		t.Fatal(err)
	}
	if got, err := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("the new primary of an announced duplicate is not announced: %+v %v", got, err)
	}

	// A withdrawal stops the list at once.
	other := workout(a, now.Add(-10*time.Minute), &nine, "com.apple.health", nil)
	if got, _ := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); len(got) != 1 || got[0].ID != other {
		t.Fatalf("a new workout is listed: %+v", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE consents SET revoked_at=now() WHERE user_id=$1`, a); err != nil {
		t.Fatal(err)
	}
	if got, _ := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); len(got) != 0 {
		t.Fatalf("withdrawn: %+v", got)
	}
	_ = st
}

// D435: the morning check's candidates, as ryft_notify: a no-night day without a recovery, a token and a
// consent, and no MORNING_SCORE claim.
func TestNoNightCandidatesAsNotify(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	for _, u := range []uuid.UUID{a, b} {
		if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, u); err != nil {
			t.Fatal(err)
		}
		if err := st.RegisterPushToken(ctx, u, uuid.New(), model.PushRegistration{Token: hexToken(u), Env: "sandbox", Locale: "de"}); err != nil {
			t.Fatal(err)
		}
	}
	// b's today is an empty day a range rescore stored (no_night, no data): "Your daily overview" would be false.
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, details, steps) VALUES
		($1, '2026-12-15', NULL, '{"no_night": true}', 4200), ($2, '2026-12-15', NULL, '{"no_night": true, "workouts": 0}', 0),
		($2, '2026-12-14', NULL, '{}', 900)`, a, b); err != nil {
		t.Fatal(err)
	}
	got, err := ns.NoNightCandidates(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != a || got[0].Day != "2026-12-15" || len(got[0].Tokens) != 1 || got[0].Tokens[0].Locale != "de" {
		t.Fatalf("only a's no-night day with data: %+v", got)
	}
	// A workout alone is day data too.
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET details='{"no_night": true, "workouts": 1}' WHERE user_id=$1 AND day='2026-12-15'`, b); err != nil {
		t.Fatal(err)
	}
	if got, err := ns.NoNightCandidates(ctx, now); err != nil || len(got) != 2 {
		t.Fatalf("a workout is day data: %+v %v", got, err)
	}
	if ok, err := ns.ClaimNotification(ctx, a, "2026-12-15", model.NotifyMorningScore); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got, err := ns.NoNightCandidates(ctx, now); err != nil || len(got) != 1 || got[0].ID != b {
		t.Fatalf("claimed: %+v %v", got, err)
	}
}

// Residuals of #386 (C6, S4), as ryft_notify: a MORNING_SCORE claim a failed send gave back undelivered is
// listed again, also after the night arrived, and taken over once; a held or settled claim is never taken
// over. MorningScore says whether the day is still a day without a night with data.
func TestUndeliveredMorningClaimAsNotify(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	day := "2026-12-15"
	for _, u := range []uuid.UUID{a, b} {
		if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, u); err != nil {
			t.Fatal(err)
		}
		if err := st.RegisterPushToken(ctx, u, uuid.New(), model.PushRegistration{Token: hexToken(u), Env: "sandbox", Locale: "en"}); err != nil {
			t.Fatal(err)
		}
	}
	// b's day has its night and no claim: the scored event's, not the check's.
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, details, steps) VALUES
		($1, $3, NULL, '{"no_night": true}', 4200), ($2, $3, 64, '{}', 3000)`, a, b, day); err != nil {
		t.Fatal(err)
	}
	ids := func() []uuid.UUID {
		t.Helper()
		got, err := ns.NoNightCandidates(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		var out []uuid.UUID
		for _, c := range got {
			out = append(out, c.ID)
		}
		return out
	}
	if m, err := ns.MorningScore(ctx, a, day); err != nil || !m.NoNight || m.Recovery != nil {
		t.Fatalf("a day without a night, with data: %+v %v", m, err)
	}
	if m, err := ns.MorningScore(ctx, b, day); err != nil || m.NoNight {
		t.Fatalf("a scored day is not a day without a night: %+v %v", m, err)
	}
	if got := ids(); len(got) != 1 || got[0] != a {
		t.Fatalf("only a: %v", got)
	}

	if ok, err := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := ids(); len(got) != 0 {
		t.Fatalf("a held claim is nobody else's: %v", got)
	}
	if ok, err := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); err != nil || ok {
		t.Fatalf("a held claim is not taken over: %v %v", ok, err)
	}
	// The send failed while the night synced: the day is listed again with its night.
	if err := ns.NotificationUndelivered(ctx, a, day, model.NotifyMorningScore); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET recovery=71, details='{}' WHERE user_id=$1 AND day=$2`, a, day); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 1 || got[0] != a {
		t.Fatalf("the undelivered alert is listed after the night arrived: %v", got)
	}
	if ok, err := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); err != nil || !ok {
		t.Fatalf("an undelivered claim is taken over: %v %v", ok, err)
	}
	if ok, err := ns.ClaimNotification(ctx, a, day, model.NotifyMorningScore); err != nil || ok {
		t.Fatalf("by one taker: %v %v", ok, err)
	}
	if err := ns.NotificationSent(ctx, a, day, model.NotifyMorningScore, 2); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 0 {
		t.Fatalf("a settled claim is not listed: %v", got)
	}

	// A day a range rescore emptied: MorningScore says so, and an undelivered claim for it is not listed.
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET recovery=NULL, details='{"no_night": true}', steps=0 WHERE user_id=$1 AND day=$2`, a, day); err != nil {
		t.Fatal(err)
	}
	if m, err := ns.MorningScore(ctx, a, day); err != nil || m.NoNight {
		t.Fatalf("an emptied day is no day without a night: %+v %v", m, err)
	}
	if err := ns.NotificationUndelivered(ctx, a, day, model.NotifyMorningScore); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 0 {
		t.Fatalf("an emptied day is not listed: %v", got)
	}
}

// Fix round of the hardening (code review R1, Codex X1 and X2), as ryft_notify: a retried give-back touches only
// the held, unsettled claim from before its failure; and an undelivered morning claim is not listed again under a
// grant made after it (a withdrawal and a new grant).
func TestRetryGivebackAndRegrantAsNotify(t *testing.T) {
	st, pool, a, _ := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	day := "2026-12-15"
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, a); err != nil {
		t.Fatal(err)
	}
	if err := st.RegisterPushToken(ctx, a, uuid.New(), model.PushRegistration{Token: hexToken(a), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, details, steps) VALUES ($1, $2, NULL, '{"no_night": true}', 4200)`, a, day); err != nil {
		t.Fatal(err)
	}
	claim := func() (time.Time, bool) {
		t.Helper()
		at, ok, err := ns.ClaimNotificationAt(ctx, a, day, model.NotifyMorningScore)
		if err != nil {
			t.Fatal(err)
		}
		return at, ok
	}
	listed := func() int {
		t.Helper()
		got, err := ns.NoNightCandidates(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	retry := func(undelivered bool, gen time.Time) {
		t.Helper()
		if err := ns.RetryGiveback(ctx, a, day, model.NotifyMorningScore, undelivered, gen); err != nil {
			t.Fatal(err)
		}
	}

	// The held claim of the same generation goes back.
	gen1, ok := claim()
	if !ok || gen1.IsZero() {
		t.Fatal("first claim")
	}
	retry(false, gen1)
	gen2, ok := claim()
	if !ok || !gen2.After(gen1) {
		t.Fatal("the retried release gave the held claim back", gen1, gen2)
	}
	// An older generation's retry leaves the newer claim alone, as release and as undelivered mark.
	for _, undelivered := range []bool{false, true} {
		retry(undelivered, gen1)
		if _, ok := claim(); ok || listed() != 0 {
			t.Fatalf("undelivered=%v: a newer claim was reopened", undelivered)
		}
	}
	// Codex round 2 (Y1): the mark lands, its answer is lost, a takeover follows; the retry finds a new generation.
	retry(true, gen2)
	if listed() != 1 {
		t.Fatal("the undelivered mark of the held generation is listed")
	}
	gen3, ok := claim()
	if !ok || !gen3.After(gen2) {
		t.Fatal("the takeover moves the generation", gen2, gen3)
	}
	retry(true, gen2)
	if _, ok := claim(); ok || listed() != 0 {
		t.Fatal("a retry of the old generation reopened the takeover")
	}
	// A settled claim is left alone, also by its own generation.
	if err := ns.NotificationSent(ctx, a, day, model.NotifyMorningScore, 2); err != nil {
		t.Fatal(err)
	}
	retry(true, gen3)
	if _, ok := claim(); ok || listed() != 0 {
		t.Fatal("a settled claim was reopened")
	}
	if err := ns.RetryGiveback(ctx, a, day, model.NotifyCoachGuardrail, false, gen3); err == nil {
		t.Fatal("a guardrail release is not retried")
	}
	if err := ns.RetryGiveback(ctx, a, day, model.NotifyMorningScore, false, time.Time{}); err == nil {
		t.Fatal("a give-back without its generation is not retried")
	}

	// Undelivered, then a withdrawal and a new grant: neither listed nor taken over under the new grant (Y2).
	if _, err := pool.Exec(ctx, `UPDATE notifications_sent SET devices = -1 WHERE user_id=$1 AND day=$2`, a, day); err != nil {
		t.Fatal(err)
	}
	if listed() != 1 {
		t.Fatal("undelivered under the grant it was claimed under: listed")
	}
	// A new policy version's grant without a withdrawal (grantConsent keeps the old row): still listed and taken
	// over (re-verify of round 2).
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-08')`, a); err != nil {
		t.Fatal(err)
	}
	if listed() != 1 {
		t.Fatal("a re-consent without a withdrawal keeps the undelivered morning listed")
	}
	if _, ok := claim(); !ok {
		t.Fatal("a re-consent without a withdrawal keeps the takeover")
	}
	if _, err := pool.Exec(ctx, `UPDATE notifications_sent SET devices = -1 WHERE user_id=$1 AND day=$2`, a, day); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE consents SET revoked_at = now() WHERE user_id=$1 AND revoked_at IS NULL`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, a); err != nil {
		t.Fatal(err)
	}
	if listed() != 0 {
		t.Fatal("a new grant does not list what was queued before the withdrawal")
	}
	if _, ok := claim(); ok {
		t.Fatal("a new grant does not take over what was queued before the withdrawal")
	}
}

// D435, review of #386: the claim, not the list, decides. A fold or a duplicate marking that commits between
// ScoredActivities and the claim makes two ids one activity; whichever id is claimed first, the other is refused.
func TestClaimActivityFollowsTheChainAsNotify(t *testing.T) {
	_, pool, a, _ := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, a); err != nil {
		t.Fatal(err)
	}
	nine := 9.4
	workout := func(source string) uuid.UUID {
		id := uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO workouts (id, user_id, activity, start_at, end_at, source, strain)
			VALUES ($1, $2, 'running', $3, $4, $5, $6)`, id, a, now.Add(-2*time.Hour), now.Add(-time.Hour), source, &nine); err != nil {
			t.Fatal(err)
		}
		return id
	}
	day := now.Format(time.DateOnly)
	fold := func(removed, kept uuid.UUID) {
		if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id, id, kept_id) VALUES ($1, $2, $3)`, a, removed, kept); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM workouts WHERE user_id=$1 AND id=$2`, a, removed); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(id uuid.UUID) bool {
		ok, err := ns.ClaimActivity(ctx, a, day, id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	// Handler 1 listed old, a sync folds old into fresh, handler 2 lists fresh: old is gone, fresh is claimed once.
	old := workout("com.apple.health")
	fresh := workout("com.apple.health")
	fold(old, fresh)
	if claim(old) {
		t.Fatal("a folded-away copy is claimed")
	}
	if !claim(fresh) || claim(fresh) {
		t.Fatal("the kept copy is claimed exactly once")
	}

	// Handler 1 claimed old2 first; a fold then keeps fresh2: handler 2's claim of fresh2 is refused.
	old2 := workout("com.apple.health")
	fresh2 := workout("com.apple.health")
	if !claim(old2) {
		t.Fatal("old2")
	}
	fold(old2, fresh2)
	if claim(fresh2) {
		t.Fatal("the fold's kept copy of a claimed workout is claimed again")
	}

	// Cross-source: garmin claimed, then marked a duplicate of watch: watch is refused; and a hidden duplicate is
	// never claimed itself.
	garmin := workout("garmin")
	watch := workout("com.apple.health")
	if !claim(garmin) {
		t.Fatal("garmin")
	}
	if _, err := pool.Exec(ctx, `UPDATE workouts SET duplicate_of=$3 WHERE user_id=$1 AND id=$2`, a, garmin, watch); err != nil {
		t.Fatal(err)
	}
	if claim(watch) {
		t.Fatal("the new primary of a claimed duplicate is claimed")
	}
	hidden := workout("garmin")
	if _, err := pool.Exec(ctx, `UPDATE workouts SET duplicate_of=$3 WHERE user_id=$1 AND id=$2`, a, hidden, watch); err != nil {
		t.Fatal(err)
	}
	if claim(hidden) {
		t.Fatal("a hidden duplicate is claimed")
	}

	// A sync holding the account's lock: the claim gives up after PushBindingLockWait, writes nothing, and the
	// event is retried; it does not hold notify's connection (second Codex review of #386).
	busy := workout("com.apple.health")
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, lockApply, a); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if ok, err := ns.ClaimActivity(ctx, a, day, busy); ok || !errors.Is(err, ErrPushBindingBusy) || time.Since(started) > PushBindingLockWait+2*time.Second {
		t.Fatalf("busy: %v %v after %s", ok, err, time.Since(started))
	}
	_ = holder.Rollback(ctx)
	if !claim(busy) {
		t.Fatal("claimed once the lock is free")
	}

	// Withdrawn: nothing is claimed.
	other := workout("com.apple.health")
	if _, err := pool.Exec(ctx, `UPDATE consents SET revoked_at=now() WHERE user_id=$1`, a); err != nil {
		t.Fatal(err)
	}
	if claim(other) {
		t.Fatal("claimed without consent")
	}
}

// D435, review of #386 (class 1): the consent is checked at the send, under the withdrawal's lock. A withdrawal
// committed before the hold refuses it; one that comes during the hold waits until the hold (APNs) is done.
func TestHoldHealthPushBindingAsNotify(t *testing.T) {
	st, pool, a, _ := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	if err := st.GrantConsent(ctx, a, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.RegisterPushToken(ctx, a, uuid.New(), model.PushRegistration{Token: hexToken(a), Env: "sandbox", Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	r, err := ns.Recipient(ctx, a)
	if err != nil || len(r.Tokens) != 1 {
		t.Fatal(r, err)
	}
	release, grant, err := ns.HoldHealthPushBinding(ctx, a, r.Tokens[0], nil, time.Time{})
	if err != nil || grant == nil {
		t.Fatal(grant, err)
	}
	revoked := make(chan error, 1)
	go func() { revoked <- st.RevokeConsent(ctx, a) }()
	select {
	case err := <-revoked:
		t.Fatalf("the withdrawal did not wait for the send in flight: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	if _, _, err := ns.HoldHealthPushBinding(ctx, a, r.Tokens[0], nil, time.Time{}); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("after the withdrawal: %v", err)
	}
	// A new grant: a delivery that began under the withdrawn one does not go on under it (class 1), and neither
	// does one whose claim is older than the new grant (claimed before the withdrawal); a new one does.
	claimedAt := grant.GrantedAt
	if err := st.GrantConsent(ctx, a, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ns.HoldHealthPushBinding(ctx, a, r.Tokens[0], grant, time.Time{}); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("the earlier grant's delivery after a new grant: %v", err)
	}
	if _, _, err := ns.HoldHealthPushBinding(ctx, a, r.Tokens[0], nil, claimedAt); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("a claim older than the new grant: %v", err)
	}
	release, again, err := ns.HoldHealthPushBinding(ctx, a, r.Tokens[0], nil, time.Time{})
	if err != nil || again == nil || again.ID == grant.ID {
		t.Fatal(again, err)
	}
	release()
	// A new policy version's grant without a withdrawal does not stop a claim made before it (re-verify of round 2).
	claimedAt = again.GrantedAt
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-08')`, a); err != nil {
		t.Fatal(err)
	}
	release, _, err = ns.HoldHealthPushBinding(ctx, a, r.Tokens[0], nil, claimedAt)
	if err != nil {
		t.Fatalf("a re-consent is no withdrawal: %v", err)
	}
	release()
	// The plain hold (no health data) is unaffected.
	release, err = ns.HoldPushBinding(ctx, a, r.Tokens[0])
	if err != nil {
		t.Fatal(err)
	}
	release()
}
