package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// F3 (0132): the store ranks a copy by what the stored rows carry (record_version, record_received_at), whatever the
// inbox holds. These tests need RYFT_TEST_POSTGRES_URL.

const finalNight = int64(connect.NightRankFinal) << connect.NightRankShift

// versionedNight is a ranked night under record rec whose inbox row has this version.
func versionedNight(t *testing.T, st *Store, pool *pgxpool.Pool, u uuid.UUID, rec string, version int64, night time.Time, state string, stages ...string) DirectRecord {
	t.Helper()
	store1(t, st, item("sleep", rec, "p1", version, `{"r":"`+rec+`"}`))
	r := nightRecord(u, inboxID(t, pool, "sleep", rec), night, state, stages...)
	r.RecordID, r.ReplaceOverlap = rec, true
	return r
}

// versionedHRV is hrvRecord with the inbox row's version.
func versionedHRV(t *testing.T, st *Store, pool *pgxpool.Pool, u uuid.UUID, rec string, version int64, night time.Time, avg float64) DirectRecord {
	t.Helper()
	r := hrvRecord(t, st, pool, u, rec, night, avg)
	if _, err := pool.Exec(context.Background(), `UPDATE provider_inbox SET version=$2 WHERE id=$1`, r.InboxID, version); err != nil {
		t.Fatal(err)
	}
	return r
}

func applyOutcome(t *testing.T, st *Store, r DirectRecord) DirectOutcome {
	t.Helper()
	res, err := st.ApplyDirect(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return res.Outcome
}

// asBefore0132 clears the arrival on a record's rows, as on a row 0132 could not place.
func asBefore0132(t *testing.T, pool *pgxpool.Pool, u uuid.UUID, key string) {
	t.Helper()
	for _, table := range []string{"sleep_segments", "samples"} {
		if _, err := pool.Exec(context.Background(), `UPDATE `+table+` SET record_version=NULL, record_received_at=NULL WHERE user_id=$1 AND record_id=$2`, u, key); err != nil {
			t.Fatal(err)
		}
	}
}

// S2: a newer final night whose oxygen points reach past its sleep segments keeps them when an older copy arrives
// whose segments miss the stored ones but whose points overlap them: the samples are ranked too.
func TestReplaceOverlapKeepsTheSeriesOfANewerNight(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	newer := versionedNight(t, st, pool, u, "newer", finalNight|200, night, model.RecordFinal, "core", "deep")
	newer.Samples = []model.Sample{
		{Type: model.SampleSpO2, Start: night.Add(5 * time.Hour), End: night.Add(5 * time.Hour), Value: 96, Unit: "%"},
		{Type: model.SampleSpO2, Start: night.Add(6 * time.Hour), End: night.Add(6 * time.Hour), Value: 95, Unit: "%"},
	}
	if o := applyOutcome(t, st, newer); o != DirectApplied {
		t.Fatal(o)
	}
	older := versionedNight(t, st, pool, u, "older", finalNight|100, night.Add(4*time.Hour+30*time.Minute), model.RecordFinal, "core")
	older.Samples = []model.Sample{{Type: model.SampleSpO2, Start: night.Add(5 * time.Hour), End: night.Add(5 * time.Hour), Value: 90, Unit: "%"}}
	if o := applyOutcome(t, st, older); o != DirectStale {
		t.Fatalf("older copy: %s", o)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND type='spo2' AND record_id='sleep:newer'`, u); n != 2 {
		t.Fatalf("the newer night's oxygen series has %d points, want 2", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id='sleep:older'`, u); n != 0 {
		t.Fatal("the older copy was stored")
	}
}

// S3: rows from before 0132 that 0132 could not place (NULL version and receipt) rank as the lowest version of their
// state received at -infinity: a provisional copy over a NULL final night is stale; a final copy with a change time
// replaces it; an HRV copy without a change time (version 0) replaces a NULL HRV record (equal version, later
// receipt), but never one that carries a change time.
func TestReplaceOverlapRanksRowsFromBefore0132(t *testing.T) {
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	t.Run("sleep", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		if o := applyOutcome(t, st, versionedNight(t, st, pool, u, "old", finalNight|500, night, model.RecordFinal, "core", "deep")); o != DirectApplied {
			t.Fatal(o)
		}
		asBefore0132(t, pool, u, "sleep:old")
		provisional := versionedNight(t, st, pool, u, "tentative", int64(connect.NightRankProvisional)<<connect.NightRankShift|900, night.Add(time.Hour),
			model.RecordProvisional, "core")
		if o := applyOutcome(t, st, provisional); o != DirectStale {
			t.Fatalf("provisional over a NULL final: %s", o)
		}
		if o := applyOutcome(t, st, versionedNight(t, st, pool, u, "changed", finalNight|100, night.Add(time.Hour), model.RecordFinal, "core")); o != DirectApplied {
			t.Fatalf("final with a change time over a NULL final: %s", o)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id='sleep:old'`, u); n != 0 {
			t.Fatal("the NULL night was not replaced")
		}
		if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND record_id='sleep:changed' AND record_version=$2`, u, finalNight|100); n != 1 {
			t.Fatal("the new night does not carry its version")
		}
	})
	t.Run("hrv", func(t *testing.T) {
		st, pool := testStore(t)
		u := newAccount(t, st)
		connectAs(t, st, u, "p1")
		if o := applyOutcome(t, st, versionedHRV(t, st, pool, u, "old", 1700000000, night, 40)); o != DirectApplied {
			t.Fatal(o)
		}
		// With its change time on the rows, a copy without one is stale.
		if o := applyOutcome(t, st, versionedHRV(t, st, pool, u, "bare1", 0, night.Add(5*time.Minute), 30)); o != DirectStale {
			t.Fatalf("a copy without a change time over one with: %s", o)
		}
		asBefore0132(t, pool, u, "hrv:old")
		if o := applyOutcome(t, st, versionedHRV(t, st, pool, u, "bare2", 0, night.Add(5*time.Minute), 30)); o != DirectApplied {
			t.Fatalf("a copy without a change time over a NULL record: %s", o)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND record_id='hrv:bare2' AND value=30`, u); n != 1 {
			t.Fatal("the NULL record was not replaced")
		}
	})
}

// n1: of two copies with the same version received at the same instant, the greater record key stays, whichever
// comes second.
func TestReplaceOverlapBreaksAnExactTieByRecordKey(t *testing.T) {
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	for _, tc := range []struct {
		first, second string
		want          DirectOutcome
	}{{"b", "a", DirectStale}, {"a", "b", DirectApplied}} {
		t.Run(tc.first+" then "+tc.second, func(t *testing.T) {
			st, pool := testStore(t)
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			first := versionedNight(t, st, pool, u, tc.first, finalNight|100, night, model.RecordFinal, "core")
			if o := applyOutcome(t, st, first); o != DirectApplied {
				t.Fatal(o)
			}
			second := versionedNight(t, st, pool, u, tc.second, finalNight|100, night.Add(30*time.Minute), model.RecordFinal, "core")
			if _, err := pool.Exec(context.Background(), `UPDATE sleep_segments SET record_received_at=(SELECT received_at FROM provider_inbox WHERE id=$2)
				WHERE user_id=$1 AND record_id=$3`, u, second.InboxID, "sleep:"+tc.first); err != nil {
				t.Fatal(err)
			}
			if o := applyOutcome(t, st, second); o != tc.want {
				t.Fatalf("%s, want %s", o, tc.want)
			}
		})
	}
}

// An older correction with an empty series can still delete samples outside a newer
// night's segments. Rank every type the correction would replace, even without points.
func TestMissingSeriesCannotEraseNewerPoints(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	night := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	newer := versionedNight(t, st, pool, u, "newer", finalNight|200, night, model.RecordFinal, "core")
	at := night.Add(5 * time.Hour)
	newer.Series = []string{model.SampleSpO2}
	newer.Samples = []model.Sample{{Type: model.SampleSpO2, Start: at, End: at, Value: 96, Unit: "%"}}
	if got := applyOutcome(t, st, newer); got != DirectApplied {
		t.Fatal(got)
	}
	older := versionedNight(t, st, pool, u, "older", finalNight|100, night.Add(4*time.Hour), model.RecordFinal, "deep")
	older.Series = newer.Series
	if got := applyOutcome(t, st, older); got != DirectStale {
		t.Fatalf("older correction without points: %s", got)
	}
	if countRows(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1 AND type='spo2' AND record_id='sleep:newer'`, u) != 1 {
		t.Fatal("newer series lost")
	}
}

func TestUnreadSeriesInheritsCorrectedNightRank(t *testing.T) {
	st, pool := testStore(t)
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	d := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	a := versionedNight(t, st, pool, u, "a", finalNight|100, d, model.RecordFinal, "core")
	a.Series = []string{model.SampleSpO2}
	a.Samples = []model.Sample{{Type: model.SampleSpO2, Start: d, End: d, Value: 96, Unit: "%"}}
	b := versionedNight(t, st, pool, u, "b", finalNight|300, d.Add(time.Hour), model.RecordFinal, "deep")
	if applyOutcome(t, st, a) != DirectApplied || applyOutcome(t, st, b) != DirectApplied {
		t.Fatal("night not applied")
	}
	if countRows(t, pool, `SELECT count(*) FROM samples s JOIN sleep_segments n USING (user_id,record_id,record_version,record_received_at) WHERE user_id=$1 AND s.record_id='sleep:b'`, u) != 1 {
		t.Fatal("retained point lost corrected night rank")
	}
	c := versionedNight(t, st, pool, u, "c", finalNight|200, d.Add(-time.Hour), model.RecordFinal, "core")
	c.Series = a.Series
	c.Samples = a.Samples
	if got := applyOutcome(t, st, c); got != DirectStale {
		t.Fatalf("older copy at the edge: %s", got)
	}
}
