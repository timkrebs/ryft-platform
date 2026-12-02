package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

// RFT-186 (the architect's review of #306): a check-in delete erases every stored window that holds the wake date, up to
// 13 weeks. A read evaluates the newest 12 weeks or goes back to the oldest stored row, so with a run of stored weeks the
// erased ones lay behind that boundary and were never rebuilt. users.age_rebuild_from carries the oldest erased week to
// the next read, and the save that writes the rebuilt weeks clears it.

const ageRunLast = "2026-12-06" // a Sunday

// ageRun is an adult with consent and a run of stored weeks ending on ageRunLast, one a week.
type ageRun struct {
	st           *Store
	pool         *pgxpool.Pool
	user         uuid.UUID
	grant        *model.Consent
	birth        int
	last, oldest time.Time
}

func newAgeRun(t *testing.T, weeks int) *ageRun {
	t.Helper()
	st, pool := testStore(t)
	ctx := t.Context()
	user := recoveryUserUTC(t, st, pool)
	if err := st.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	birth, maxHR := 1996, 190
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{BirthYear: &birth}, &maxHR); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.GetUser(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	last, err := time.Parse(time.DateOnly, ageRunLast)
	if err != nil {
		t.Fatal(err)
	}
	a := &ageRun{st: st, pool: pool, user: user, grant: u.Consent, birth: birth, last: last,
		oldest: last.AddDate(0, 0, -7*(weeks-1))}
	if weeks == 0 {
		return a
	}
	var rows []AgeWeekRow
	for i := range weeks {
		rows = append(rows, ageRunRow(a.oldest.AddDate(0, 0, 7*i).Format(time.DateOnly)))
	}
	if err := a.save(a.read(t), rows); err != nil {
		t.Fatal(err)
	}
	if got := a.stored(t); len(got) != weeks {
		t.Fatalf("seeded %d weeks, stored %d", weeks, len(got))
	}
	return a
}

func ageRunRow(end string) AgeWeekRow {
	return AgeWeekRow{RyftAgeWeek: model.RyftAgeWeek{
		WeekEnd: end, WindowFrom: addDays(end, -90), Status: "ok", ChronologicalAge: 30, Age: 29, Delta: -1,
		Confidence: "high", ValidWeeks: 5, Components: make([]model.RyftAgeComponent, 6), ModelVersion: "2026.12.1",
		ComputedAt: utc("2026-12-07T10:00:00Z"),
	}, Digest: []byte{1}}
}

func (a *ageRun) read(t *testing.T) AgeSnapshot {
	t.Helper()
	s, err := a.st.ReadRyftAge(t.Context(), AgeRead{
		User: a.user, BirthYear: a.birth, End: a.last, Location: time.UTC, NamesAge: model.NamesProfileBody,
		NamesProfileBody: func(string) bool { return false }, HasZoneModel: func(string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// save is what the route does with a snapshot: the rows it computed, the keep range, the marker the read saw.
func (a *ageRun) save(s AgeSnapshot, rows []AgeWeekRow) error {
	_, err := a.st.SaveRyftAgeWeeks(context.Background(), AgeWrite{
		User: a.user, Grant: a.grant, BirthYear: a.birth, Basis: s.Basis, NamesAge: model.NamesProfileBody, Weeks: rows,
		KeepFrom: a.last.AddDate(0, 0, -7*51).Format(time.DateOnly), Through: ageRunLast, End: a.last,
		Prune: s.Prune, ClearRebuild: s.Rebuild,
	})
	return err
}

// rebuilt is ageResponse's loop for data that is sufficient everywhere: a row for every week of the snapshot's range
// that is not stored.
func (a *ageRun) rebuilt(s AgeSnapshot) []AgeWeekRow {
	have := map[string]bool{}
	for _, w := range s.Weeks {
		have[w.WeekEnd] = true
	}
	var rows []AgeWeekRow
	for week := a.last; !week.Before(s.Oldest); week = week.AddDate(0, 0, -7) {
		if key := week.Format(time.DateOnly); !have[key] {
			rows = append(rows, ageRunRow(key))
		}
	}
	return rows
}

func (a *ageRun) checkin(t *testing.T, wake string) {
	t.Helper()
	if _, err := a.st.PutCheckin(t.Context(), a.user, a.grant, wake, report(wake, 4), utc(wake+"T10:00:00Z"), fakeScorer); err != nil {
		t.Fatal(err)
	}
}

func (a *ageRun) deleteCheckin(t *testing.T, wake string) {
	t.Helper()
	if err := a.st.DeleteCheckin(t.Context(), a.user, wake, utc(wake+"T10:00:00Z"), fakeScorer); err != nil {
		t.Fatal(err)
	}
}

func (a *ageRun) stored(t *testing.T) []string {
	t.Helper()
	rows, err := a.pool.Query(t.Context(), `SELECT week_end::text FROM ryft_age_weeks WHERE user_id=$1 ORDER BY week_end`, a.user)
	if err != nil {
		t.Fatal(err)
	}
	weeks, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return weeks
}

func (a *ageRun) marker(t *testing.T) string {
	t.Helper()
	var from *string
	if err := a.pool.QueryRow(t.Context(), `SELECT age_rebuild_from::text FROM users WHERE id=$1`, a.user).Scan(&from); err != nil {
		t.Fatal(err)
	}
	if from == nil {
		return ""
	}
	return *from
}

func (a *ageRun) day(offset int) string { return a.oldest.AddDate(0, 0, offset).Format(time.DateOnly) }

// 26 stored weeks, the check-in of the oldest week's Sunday deleted: 13 windows hold it, and the 13 newer rows keep
// the read's boundary past them. The next read must go back to the oldest erased week and rebuild all 13.
func TestCheckinDeleteOnTheOldestWeeksSundayIsRebuiltByTheNextRead(t *testing.T) {
	a := newAgeRun(t, 26)
	wake := a.day(0)
	a.checkin(t, wake)
	stale := a.read(t)
	if stale.Rebuild || !stale.Oldest.Equal(a.oldest) {
		t.Fatalf("a read before the delete: rebuild=%v oldest=%v, want false and %v", stale.Rebuild, stale.Oldest, a.oldest)
	}
	for range 2 { // a repeated delete erases nothing and moves nothing
		a.deleteCheckin(t, wake)
	}
	if got := a.stored(t); len(got) != 13 || got[0] != a.day(91) {
		t.Fatalf("stored after the delete: %v, want the 13 weeks from %s", got, a.day(91))
	}
	if got := a.marker(t); got != wake {
		t.Fatalf("rebuild marker %q, want the oldest erased week %q", got, wake)
	}
	// The snapshot of a read before the delete must not write over it.
	if err := a.save(stale, nil); !errors.Is(err, ErrAgeProfileChanged) {
		t.Fatalf("a save of a read from before the delete returned %v, want ErrAgeProfileChanged", err)
	}

	s := a.read(t)
	if !s.Rebuild || !s.Oldest.Equal(a.oldest) {
		t.Fatalf("read after the delete: rebuild=%v oldest=%v, want true and %v", s.Rebuild, s.Oldest, a.oldest)
	}
	rows := a.rebuilt(s)
	if len(rows) != 13 {
		t.Fatalf("the snapshot's range holds %d missing weeks, want the 13 erased", len(rows))
	}
	if err := a.save(s, rows); err != nil {
		t.Fatal(err)
	}
	if got := a.stored(t); len(got) != 26 || got[0] != wake {
		t.Fatalf("stored after the rebuild: %d weeks from %v, want 26 from %s", len(got), got, wake)
	}
	if got := a.marker(t); got != "" {
		t.Fatalf("the save that rebuilt the weeks left the marker %q", got)
	}
	if again := a.read(t); again.Rebuild {
		t.Fatal("a read after the clear still saw a marker")
	}
}

// A delete that erases nothing sets no marker, and the weeks of an older marker stay the oldest.
func TestCheckinDeleteThatErasesNoWeekLeavesTheMarker(t *testing.T) {
	a := newAgeRun(t, 3)
	wake := a.day(-200) // before every window
	a.checkin(t, wake)
	before, err := ageProfileOf(t.Context(), a.pool, a.user)
	if err != nil {
		t.Fatal(err)
	}
	a.deleteCheckin(t, wake)
	after, err := ageProfileOf(t.Context(), a.pool, a.user)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.marker(t); got != "" || len(a.stored(t)) != 3 || after.rev != before.rev+1 {
		t.Fatalf("marker %q, %d weeks, revision delta %d; want none, 3 and 1", got, len(a.stored(t)), after.rev-before.rev)
	}
}

// A read that saw a marker and a second delete that moves it back: the first read's save is refused (the delete advanced
// age_rev), keeps the older date, and the next read rebuilds from it.
func TestAgeRebuildMarkerIsNotClearedByAStaleRead(t *testing.T) {
	a := newAgeRun(t, 26)
	newer, oldest := a.day(91), a.day(0)
	a.checkin(t, newer)
	a.checkin(t, oldest)
	a.deleteCheckin(t, newer) // erases weeks 13 to 25
	if got := a.marker(t); got != newer {
		t.Fatalf("marker %q, want %q", got, newer)
	}
	s := a.read(t)
	if !s.Rebuild {
		t.Fatal("the read did not see the marker")
	}
	a.deleteCheckin(t, oldest) // erases weeks 0 to 12 and moves the marker back
	if err := a.save(s, a.rebuilt(s)); !errors.Is(err, ErrAgeProfileChanged) {
		t.Fatalf("a save of a read from before the second delete returned %v, want ErrAgeProfileChanged", err)
	}
	if got := a.marker(t); got != oldest || len(a.stored(t)) != 0 {
		t.Fatalf("after the refused save: marker %q, %d weeks, want %q and 0", got, len(a.stored(t)), oldest)
	}
	fresh := a.read(t)
	if !fresh.Rebuild || !fresh.Oldest.Equal(a.oldest) {
		t.Fatalf("fresh read: rebuild=%v oldest=%v, want true and %v", fresh.Rebuild, fresh.Oldest, a.oldest)
	}
	if err := a.save(fresh, a.rebuilt(fresh)); err != nil {
		t.Fatal(err)
	}
	if got := a.stored(t); len(got) != 26 || a.marker(t) != "" {
		t.Fatalf("after the rebuild: %d weeks, marker %q, want 26 and none", len(got), a.marker(t))
	}
}

// The range never goes past the 52-week keep range, whatever the marker says, and a save of a read that saw no marker
// writes none.
func TestAgeRebuildMarkerStaysInsideTheKeepRangeAndASaveWithoutOneLeavesIt(t *testing.T) {
	a := newAgeRun(t, 0)
	keepFrom := a.last.AddDate(0, 0, -7*51)
	if _, err := a.pool.Exec(t.Context(), `UPDATE users SET age_rebuild_from='2020-01-05' WHERE id=$1`, a.user); err != nil {
		t.Fatal(err)
	}
	s := a.read(t)
	if !s.Rebuild || !s.Oldest.Equal(keepFrom) {
		t.Fatalf("marker before the keep range: rebuild=%v oldest=%v, want true and %v", s.Rebuild, s.Oldest, keepFrom)
	}
	if err := a.save(s, nil); err != nil || a.marker(t) != "" {
		t.Fatalf("save: %v, marker %q, want a cleared marker", err, a.marker(t))
	}

	inside := a.last.AddDate(0, 0, -91).Format(time.DateOnly)
	s = a.read(t)
	if s.Rebuild || !s.Oldest.Equal(a.last.AddDate(0, 0, -77)) {
		t.Fatalf("no marker: rebuild=%v oldest=%v, want false and the newest 12 weeks", s.Rebuild, s.Oldest)
	}
	if _, err := a.pool.Exec(t.Context(), `UPDATE users SET age_rebuild_from=$2::date WHERE id=$1`, a.user, inside); err != nil {
		t.Fatal(err)
	}
	if err := a.save(s, nil); err != nil || a.marker(t) != inside { // a marker the read did not see stays
		t.Fatalf("save of a read without a marker: %v, marker %q, want %q", err, a.marker(t), inside)
	}
	s = a.read(t)
	if !s.Rebuild || s.Oldest.Format(time.DateOnly) != inside {
		t.Fatalf("marker inside the keep range: rebuild=%v oldest=%v, want true and %s", s.Rebuild, s.Oldest, inside)
	}
}
