package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/behavior"
	"github.com/timkrebs/ryft/internal/model"
)

func TestBehaviorCatalogAndChoice(t *testing.T) {
	st, _, a, b := trainStore(t) // seeds the built-ins
	ctx := context.Background()
	list, err := st.Behaviors(ctx, a)
	if err != nil || len(list) != 25 || list[0].Slug != "alcohol" || list[0].Category != "substances" {
		t.Fatalf("catalog: %d %v", len(list), err)
	}
	on := 0
	for _, x := range list {
		if x.Enabled {
			on++
		}
	}
	if on != 8 {
		t.Fatalf("default on: %d", on)
	}
	alcohol, sauna := behavior.BuiltinID("alcohol"), behavior.BuiltinID("sauna")
	if err := st.SetBehaviorsEnabled(ctx, a, map[uuid.UUID]bool{alcohol: false, sauna: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBehaviorsEnabled(ctx, a, map[uuid.UUID]bool{sauna: false, uuid.New(): true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown id: %v", err)
	}
	enabled := func(u uuid.UUID) map[string]bool {
		l, _ := st.Behaviors(ctx, u)
		m := map[string]bool{}
		for _, x := range l {
			m[x.Slug] = x.Enabled
		}
		return m
	}
	if e := enabled(a); e["alcohol"] || !e["sauna"] {
		t.Fatalf("a's choice: %v (and the failed call changed nothing)", e)
	}
	if e := enabled(b); !e["alcohol"] || e["sauna"] {
		t.Fatal("b keeps the defaults")
	}

	// Custom behaviors: create, update by id, someone else's id, limit, archive.
	mine := model.Behavior{ID: uuid.New(), NameEN: "Late screen meeting", NameDE: "Spätes Meeting", Kind: model.BehaviorYesNo, Category: "custom"}
	got, created, err := st.SaveCustomBehavior(ctx, a, mine)
	if err != nil || !created || got.Slug != "late_screen_meeting" || !got.Enabled || !got.IsCustom {
		t.Fatalf("create: %+v %v %v", got, created, err)
	}
	mine.NameEN = "Late meeting"
	if got, created, _ = st.SaveCustomBehavior(ctx, a, mine); created || got.NameEN != "Late meeting" {
		t.Fatalf("the same id updates: %+v", got)
	}
	if _, _, err := st.SaveCustomBehavior(ctx, b, mine); !errors.Is(err, ErrTaken) {
		t.Fatalf("a's id for b: %v", err)
	}
	if _, _, err := st.SaveCustomBehavior(ctx, b, model.Behavior{ID: alcohol, NameEN: "x", NameDE: "x", Kind: "yes_no", Category: "custom"}); !errors.Is(err, ErrTaken) {
		t.Fatalf("a built-in's id: %v", err)
	}
	if !enabled(a)["late_screen_meeting"] || enabled(b)["late_screen_meeting"] {
		t.Fatal("custom behaviors are the owner's")
	}
	if err := st.ArchiveBehavior(ctx, a, alcohol); !errors.Is(err, ErrForbidden) {
		t.Fatalf("archiving a built-in: %v", err)
	}
	if err := st.ArchiveBehavior(ctx, a, mine.ID); err != nil || st.ArchiveBehavior(ctx, a, mine.ID) != nil {
		t.Fatal("archive, twice")
	}
	if _, ok := enabled(a)["late_screen_meeting"]; ok {
		t.Fatal("archived: gone from the catalog")
	}
	for k := 0; k < behavior.MaxCustom; k++ {
		if _, _, err := st.SaveCustomBehavior(ctx, b, model.Behavior{ID: uuid.New(), NameEN: "Thing", NameDE: "Ding", Kind: "yes_no", Category: "custom"}); err != nil {
			t.Fatalf("custom %d: %v", k, err)
		}
	}
	if _, _, err := st.SaveCustomBehavior(ctx, b, model.Behavior{ID: uuid.New(), NameEN: "One more", NameDE: "Noch eins", Kind: "yes_no", Category: "custom"}); !errors.Is(err, ErrLimit) {
		t.Fatalf("past the limit: %v", err)
	}
	l, _ := st.Behaviors(ctx, b)
	slugs := map[string]bool{}
	for _, x := range l {
		slugs[x.Slug] = true
	}
	if len(l) != 25+behavior.MaxCustom || len(slugs) != len(l) || !slugs["thing"] || !slugs["thing_2"] || !slugs["thing_50"] {
		t.Fatalf("50 custom behaviors named Thing get unique slugs: %d rows, %d slugs", len(l), len(slugs))
	}
}

func TestJournalDayRoundTrip(t *testing.T) {
	st, pool, a, _ := trainStore(t)
	ctx := context.Background()
	alcohol, drinks, caffeine, sauna := behavior.BuiltinID("alcohol"), behavior.BuiltinID("alcohol_drinks"),
		behavior.BuiltinID("last_caffeine"), behavior.BuiltinID("sauna")
	kinds := map[uuid.UUID]string{alcohol: model.BehaviorYesNo, drinks: model.BehaviorCount, caffeine: model.BehaviorTime, sauna: model.BehaviorYesNo}
	if at, entries, err := st.JournalDay(ctx, a, "2026-10-18"); err != nil || at != nil || len(entries) != 0 {
		t.Fatalf("never saved: %v %v %v", at, entries, err)
	}
	day := []model.JournalEntry{{BehaviorID: alcohol, ValueBool: true}, {BehaviorID: drinks, ValueBool: true, ValueNum: ip(2)},
		{BehaviorID: caffeine, ValueBool: true, ValueTime: sp("16:30")}, {BehaviorID: sauna, ValueBool: false}}
	if err := st.PutJournalDay(ctx, a, "2026-10-18", day, kinds); err != nil {
		t.Fatal(err)
	}
	at, entries, err := st.JournalDay(ctx, a, "2026-10-18")
	if err != nil || at == nil || len(entries) != 4 {
		t.Fatalf("saved: %v %v %v", at, entries, err)
	}
	byID := map[uuid.UUID]model.JournalEntry{}
	for _, e := range entries {
		byID[e.BehaviorID] = e
	}
	if *byID[drinks].ValueNum != 2 || *byID[caffeine].ValueTime != "16:30" || byID[sauna].ValueBool || byID[alcohol].ValueNum != nil {
		t.Fatalf("values: %+v", byID)
	}
	// Saving again replaces the day.
	if err := st.PutJournalDay(ctx, a, "2026-10-18", day[:1], kinds); err != nil {
		t.Fatal(err)
	}
	if _, entries, _ = st.JournalDay(ctx, a, "2026-10-18"); len(entries) != 1 {
		t.Fatalf("replaced: %d entries", len(entries))
	}
	if err := st.PutJournalDay(ctx, a, "2026-10-17", []model.JournalEntry{{BehaviorID: alcohol, ValueBool: false}}, kinds); err != nil {
		t.Fatal(err)
	}
	answers, err := st.JournalAnswers(ctx, a, "2026-10-01", "2026-10-31")
	if err != nil || len(answers[alcohol]) != 2 || answers[alcohol][0] != (behavior.Answer{Day: "2026-10-17", Yes: false}) ||
		!answers[alcohol][1].Yes || len(answers[sauna]) != 0 {
		t.Fatalf("answers %+v %v", answers, err)
	}
	// Account deletion erases the journal, custom behaviors included.
	if _, _, err := st.SaveCustomBehavior(ctx, a, model.Behavior{ID: uuid.New(), NameEN: "x", NameDE: "x", Kind: "yes_no", Category: "custom"}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM journal_entries WHERE user_id=$1) + (SELECT count(*) FROM journal_days WHERE user_id=$1)
		+ (SELECT count(*) FROM behaviors WHERE user_id=$1) + (SELECT count(*) FROM user_behaviors WHERE user_id=$1)`, a).Scan(&n); err != nil || n != 0 {
		t.Fatalf("journal rows left: %d %v", n, err)
	}
}

func sp(v string) *string { return &v }
func ip(v int) *int       { return &v }

// A journal save checks the grant that admitted it under the apply lock, in the transaction that writes (D464): after
// the withdrawal it stores nothing (no day, no entry), a regrant is another grant and a request admitted before the
// withdrawal stays refused, a fresh read of the user stores, and a nil grant (consent not enforced) stores as before.
func TestPutJournalDayUnderRechecksItsGrant(t *testing.T) {
	st, pool, _, _ := trainStore(t)
	ctx := context.Background()
	id := newAccount(t, st) // consent given
	alcohol := behavior.BuiltinID("alcohol")
	kinds := map[uuid.UUID]string{alcohol: model.BehaviorYesNo}
	entries := []model.JournalEntry{{BehaviorID: alcohol, ValueBool: true}}
	stored := func(day string) (days, answers int) {
		t.Helper()
		return count(t, pool, `SELECT count(*) FROM journal_days WHERE user_id=$1 AND day=$2::date`, id, day),
			count(t, pool, `SELECT count(*) FROM journal_entries WHERE user_id=$1 AND day=$2::date`, id, day)
	}

	held := currentGrant(t, st, id)
	if held == nil {
		t.Fatal("the account has no grant")
	}
	if err := st.PutJournalDayUnder(ctx, id, held, "2026-12-10", entries, kinds); err != nil {
		t.Fatalf("under the current grant: %v", err)
	}
	if d, e := stored("2026-12-10"); d != 1 || e != 1 {
		t.Fatalf("under the current grant: %d days, %d entries, want 1 and 1", d, e)
	}

	// Withdrawn: the write that the old grant admitted is refused and leaves nothing, and a replacement of a stored day
	// leaves its entries as they were.
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, day := range []string{"2026-12-11", "2026-12-10"} {
		err := st.PutJournalDayUnder(ctx, id, held, day, []model.JournalEntry{{BehaviorID: alcohol, ValueBool: false}}, kinds)
		if !errors.Is(err, ErrHealthKitConsentChanged) {
			t.Fatalf("%s after the withdrawal: %v, want ErrHealthKitConsentChanged", day, err)
		}
	}
	if d, e := stored("2026-12-11"); d != 0 || e != 0 {
		t.Fatalf("a refused save stored %d days, %d entries", d, e)
	}
	if n := count(t, pool, `SELECT count(*) FROM journal_entries WHERE user_id=$1 AND day='2026-12-10' AND value_bool`, id); n != 1 {
		t.Fatalf("a refused save replaced the stored day: %d yes entries, want 1", n)
	}

	// Granted again: the grant that admitted the earlier request is another grant and stays refused; the new one stores.
	if err := st.GrantConsent(ctx, id, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.PutJournalDayUnder(ctx, id, held, "2026-12-11", entries, kinds); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("the old grant after a regrant: %v, want ErrHealthKitConsentChanged", err)
	}
	if err := st.PutJournalDayUnder(ctx, id, currentGrant(t, st, id), "2026-12-11", entries, kinds); err != nil {
		t.Fatalf("under the new grant: %v", err)
	}
	if d, e := stored("2026-12-11"); d != 1 || e != 1 {
		t.Fatalf("under the new grant: %d days, %d entries, want 1 and 1", d, e)
	}

	// Consent not enforced: no grant, nothing checked, as PutJournalDay.
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.PutJournalDayUnder(ctx, id, nil, "2026-12-12", entries, kinds); err != nil {
		t.Fatalf("a nil grant: %v", err)
	}
	if d, e := stored("2026-12-12"); d != 1 || e != 1 {
		t.Fatalf("a nil grant: %d days, %d entries, want 1 and 1", d, e)
	}
}

// The behaviors writes check the grant that admitted them under the apply lock, in the transaction that writes (D464),
// as the journal save does: after the withdrawal they store nothing, a regrant is another grant and the old one stays
// refused, a fresh read stores, and a nil grant (consent not enforced) stores as before.
func TestBehaviorWritesUnderRecheckTheirGrant(t *testing.T) {
	st, pool, _, _ := trainStore(t)
	ctx := context.Background()
	id := newAccount(t, st) // consent given
	alcohol, sauna := behavior.BuiltinID("alcohol"), behavior.BuiltinID("sauna")
	custom := func(name string) model.Behavior {
		return model.Behavior{ID: uuid.New(), NameEN: name, NameDE: name, Kind: model.BehaviorYesNo, Category: "custom"}
	}
	rows := func() (own, choices int) {
		t.Helper()
		return count(t, pool, `SELECT count(*) FROM behaviors WHERE user_id=$1`, id),
			count(t, pool, `SELECT count(*) FROM user_behaviors WHERE user_id=$1`, id)
	}

	held := currentGrant(t, st, id)
	if held == nil {
		t.Fatal("the account has no grant")
	}
	mine := custom("Late meeting")
	if err := st.SetBehaviorsEnabledUnder(ctx, id, held, map[uuid.UUID]bool{alcohol: false}); err != nil {
		t.Fatalf("the choice under the current grant: %v", err)
	}
	if _, created, err := st.SaveCustomBehaviorUnder(ctx, id, held, mine); err != nil || !created {
		t.Fatalf("the save under the current grant: %v (created %v)", err, created)
	}
	if own, choices := rows(); own != 1 || choices != 2 {
		t.Fatalf("under the current grant: %d own behaviors and %d choices, want 1 and 2", own, choices)
	}

	// Withdrawn: what the old grant admitted is refused and leaves nothing, a rename of a stored behavior included.
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	renamed := mine
	renamed.NameEN, renamed.NameDE = "Renamed", "Umbenannt"
	choice := st.SetBehaviorsEnabledUnder(ctx, id, held, map[uuid.UUID]bool{alcohol: true, sauna: true})
	_, _, save := st.SaveCustomBehaviorUnder(ctx, id, held, custom("Another"))
	_, _, rename := st.SaveCustomBehaviorUnder(ctx, id, held, renamed)
	for name, err := range map[string]error{"the choice": choice, "a new save": save, "a rename": rename} {
		if !errors.Is(err, ErrHealthKitConsentChanged) {
			t.Fatalf("%s after the withdrawal: %v, want ErrHealthKitConsentChanged", name, err)
		}
	}
	if own, choices := rows(); own != 1 || choices != 2 {
		t.Fatalf("refused writes changed the rows: %d own behaviors and %d choices, want 1 and 2", own, choices)
	}
	if n := count(t, pool, `SELECT count(*) FROM behaviors WHERE id=$1 AND name_en='Late meeting'`, mine.ID); n != 1 {
		t.Fatalf("a refused rename changed the stored name")
	}
	if n := count(t, pool, `SELECT count(*) FROM user_behaviors WHERE user_id=$1 AND behavior_id=$2 AND NOT enabled`, id, alcohol); n != 1 {
		t.Fatalf("a refused choice changed the stored one: %d", n)
	}

	// Granted again: the grant that admitted the earlier request is another grant and stays refused; the new one stores.
	if err := st.GrantConsent(ctx, id, "2026-12-01", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBehaviorsEnabledUnder(ctx, id, held, map[uuid.UUID]bool{alcohol: true}); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("the old grant after a regrant, the choice: %v, want ErrHealthKitConsentChanged", err)
	}
	if _, _, err := st.SaveCustomBehaviorUnder(ctx, id, held, custom("Another")); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("the old grant after a regrant, the save: %v, want ErrHealthKitConsentChanged", err)
	}
	current := currentGrant(t, st, id)
	if err := st.SetBehaviorsEnabledUnder(ctx, id, current, map[uuid.UUID]bool{alcohol: true}); err != nil {
		t.Fatalf("the choice under the new grant: %v", err)
	}
	if _, _, err := st.SaveCustomBehaviorUnder(ctx, id, current, renamed); err != nil {
		t.Fatalf("the save under the new grant: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM behaviors WHERE id=$1 AND name_en='Renamed'`, mine.ID); n != 1 {
		t.Fatalf("the save under the new grant did not rename")
	}

	// Consent not enforced: no grant, nothing checked, as SetBehaviorsEnabled and SaveCustomBehavior.
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBehaviorsEnabledUnder(ctx, id, nil, map[uuid.UUID]bool{alcohol: false}); err != nil {
		t.Fatalf("a nil grant, the choice: %v", err)
	}
	if _, created, err := st.SaveCustomBehaviorUnder(ctx, id, nil, custom("Third")); err != nil || !created {
		t.Fatalf("a nil grant, the save: %v (created %v)", err, created)
	}
	if own, _ := rows(); own != 2 {
		t.Fatalf("a nil grant: %d own behaviors, want 2", own)
	}
}
