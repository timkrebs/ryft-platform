package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/store"
)

// F3's report for the pilot (cap 1): a synthetic 90-night history (synthetic values only) of provisional then final
// nights, late re-deliveries of older finals and of HRV copies after the purge, equal copies and provisional copies
// after a final, ranked by the rule before F3 (after the purge the later arrival wins, unless it is a provisional
// night over a final one) and by F3's (the applied rows' own version and receipt). TestGarminRankingReport pins the
// days whose outcome differs and how (docs/work/2026-12-28-garmin-backfill/ranking-report.md holds the same table);
// TestGarminRankingReportOnPostgres runs the history through the real inbox and apply and asserts that the stored
// nights are F3's outcome, night by night, then logs and asserts the table.

// synthCopy is one delivery of one night's record: sleep (final or provisional, the deep stage's minutes after a
// fixed 240 of light) or HRV (the night's average); change is the change time (0: none); purge removes the record's
// inbox row before it arrives.
type synthCopy struct {
	kind   string
	night  int
	final  bool
	change int64
	deep   int     // sleep: minutes of deep sleep
	avg    float64 // hrv: the night's average
	purge  bool
}

const synthNights = 90

// synthStart is the night's start: 22:00 UTC, one night after the other from 2023-08-17.
func synthStart(night int) int64 { return 1692309600 + int64(night)*86400 }

// synthDay is the night's wake day (the local date of its end at UTC+1).
func synthDay(night int) string {
	return time.Unix(synthStart(night)+8*3600+3600, 0).UTC().Format(time.DateOnly)
}

// synthHistory is the history, in arrival order. Sleep by night%6: 0 provisional then final; 1 final, purge, an older
// final; 2 final, purge, the same bytes; 3 final, purge, a newer provisional; 4 final, purge, an older final, purge, a
// newer final; 5 final only. HRV by night%4: 0 one copy; 1 a copy, purge, an older copy; 2 a copy, purge, a copy
// without a change time; 3 a copy, purge, a newer copy.
func synthHistory() []synthCopy {
	var out []synthCopy
	for n := range synthNights {
		s := synthStart(n)
		t0, t1, t2 := s+9*3600, s+10*3600, s+30*3600
		final := synthCopy{kind: connect.KindSleep, night: n, final: true, change: t1, deep: 220}
		switch n % 6 {
		case 0:
			out = append(out, synthCopy{kind: connect.KindSleep, night: n, change: t0, deep: 200}, final)
		case 1:
			out = append(out, final, synthCopy{kind: connect.KindSleep, night: n, final: true, change: t0, deep: 180, purge: true})
		case 2:
			again := final
			again.purge = true
			out = append(out, final, again)
		case 3:
			out = append(out, final, synthCopy{kind: connect.KindSleep, night: n, change: t2, deep: 240, purge: true})
		case 4:
			out = append(out, final, synthCopy{kind: connect.KindSleep, night: n, final: true, change: t0, deep: 180, purge: true},
				synthCopy{kind: connect.KindSleep, night: n, final: true, change: t2, deep: 230, purge: true})
		case 5:
			out = append(out, final)
		}
		avg := float64(40 + n%7)
		hrv := synthCopy{kind: connect.KindHRV, night: n, change: t1, avg: avg}
		switch n % 4 {
		case 0:
			out = append(out, hrv)
		case 1:
			out = append(out, hrv, synthCopy{kind: connect.KindHRV, night: n, change: t0, avg: avg - 6, purge: true})
		case 2:
			out = append(out, hrv, synthCopy{kind: connect.KindHRV, night: n, avg: avg - 3, purge: true})
		case 3:
			out = append(out, hrv, synthCopy{kind: connect.KindHRV, night: n, change: t2, avg: avg + 3, purge: true})
		}
	}
	return out
}

// version is the inbox's version of a copy (garmin.sleepVersion; HRV: the change time).
func (c synthCopy) version() int64 {
	if c.kind != connect.KindSleep {
		return c.change
	}
	rank := int64(connect.NightRankProvisional)
	if c.final {
		rank = connect.NightRankFinal
	}
	return rank<<connect.NightRankShift | c.change
}

// payload is the copy as the provider would send it (the fixtures' shape).
func (c synthCopy) payload() []byte {
	s := synthStart(c.night)
	change := ""
	if c.change != 0 {
		change = fmt.Sprintf(`"changeTimeInSeconds":%d, `, c.change)
	}
	head := fmt.Sprintf(`"userId":"user-1", %s"calendarDate":%q, "startTimeInSeconds":%d, "startTimeOffsetInSeconds":3600, "durationInSeconds":28800`,
		change, synthDay(c.night), s)
	if c.kind == connect.KindHRV {
		return fmt.Appendf(nil, `{"summaryId":"h-%d", %s, "lastNightAvg":%.1f, "lastNight5MinHigh":45, "hrvValues":{"0":31,"300":36}}`, c.night, head, c.avg)
	}
	validation := "ENHANCED_TENTATIVE"
	if c.final {
		validation = "ENHANCED_FINAL"
	}
	return fmt.Appendf(nil, `{"summaryId":"n-%d", %s, "validation":%q, "sleepLevelsMap":{"light":[{"startTimeInSeconds":%d,"endTimeInSeconds":%d}],"deep":[{"startTimeInSeconds":%d,"endTimeInSeconds":%d}]}}`,
		c.night, head, validation, s, s+4*3600, s+4*3600, s+4*3600+int64(c.deep)*60)
}

// minutes is a sleep copy's stored asleep minutes; value an HRV copy's.
func (c synthCopy) effect() string {
	if c.kind == connect.KindSleep {
		return fmt.Sprintf("%d min", 240+c.deep)
	}
	return fmt.Sprintf("%.1f ms", c.avg)
}

// label names a copy in the report.
func (c synthCopy) label() string {
	state := "final"
	if c.kind == connect.KindHRV {
		state = "hrv"
	} else if !c.final {
		state = "provisional"
	}
	change := "no change time"
	if c.change != 0 {
		change = fmt.Sprintf("changed +%dh", (c.change-synthStart(c.night))/3600)
	}
	return state + ", " + change
}

// rank replays the history under one rule and returns the stored copy per (kind, night). Every copy here reaches
// the store (a copy that is not purged first has a higher version than its inbox row, which the inbox then takes).
func rank(history []synthCopy, f3 bool) map[string]synthCopy {
	stored := map[string]synthCopy{}
	for _, c := range history {
		key := fmt.Sprintf("%s/%d", c.kind, c.night)
		s, ok := stored[key]
		if ok {
			if c.kind == connect.KindSleep && !c.final && s.final {
				continue // both rules: a provisional night never replaces a final one
			}
			// Before F3 the stored copy's inbox row ranked it, and the purge removed it; F3 ranks by the stored
			// version (equal: the later arrival, which this copy is).
			if f3 && s.version() > c.version() {
				continue
			}
		}
		stored[key] = c
	}
	return stored
}

// rankingReport is the table of the nights whose stored copy differs between the two rules.
func rankingReport(history []synthCopy) (table string, sleepDays, hrvDays int) {
	before, after := rank(history, false), rank(history, true)
	var b strings.Builder
	b.WriteString("| day | type | before F3 | F3 | effect |\n|---|---|---|---|---|\n")
	for n := range synthNights {
		for _, kind := range []string{connect.KindSleep, connect.KindHRV} {
			key := fmt.Sprintf("%s/%d", kind, n)
			o, f := before[key], after[key]
			if o == f {
				continue
			}
			if kind == connect.KindSleep {
				sleepDays++
			} else {
				hrvDays++
			}
			fmt.Fprintf(&b, "| %s | %s | %s (%s) | %s (%s) | %s → %s |\n", synthDay(n), kind, o.label(), o.effect(), f.label(), f.effect(), o.effect(), f.effect())
		}
	}
	return b.String(), sleepDays, hrvDays
}

// The pinned outcome: sleep differs on the 15 nights with an older final re-delivered after the purge alone (night%6
// == 1: the newer final stays, 40 minutes more than before F3); HRV on the 45 nights with an older copy (night%4 ==
// 1: the stored value stays, 6 ms more) or a copy without a change time (night%4 == 2: 3 ms more) after the purge.
// Provisional-then-final, equal copies, provisional copies after a final and older-then-newer finals end the same.
func TestGarminRankingReport(t *testing.T) {
	table, sleepDays, hrvDays := rankingReport(synthHistory())
	if sleepDays != 15 || hrvDays != 45 {
		t.Fatalf("days differing: sleep %d, hrv %d\n%s", sleepDays, hrvDays, table)
	}
	for _, want := range []string{
		"| 2023-08-19 | sleep | final, changed +9h (420 min) | final, changed +10h (460 min) | 420 min → 460 min |",
		"| 2023-08-19 | hrv | hrv, changed +9h (35.0 ms) | hrv, changed +10h (41.0 ms) | 35.0 ms → 41.0 ms |",
		"| 2023-08-20 | hrv | hrv, no change time (39.0 ms) | hrv, changed +10h (42.0 ms) | 39.0 ms → 42.0 ms |",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("the report lacks %q\n%s", want, table)
		}
	}
	for _, same := range []int{0, 2, 3, 4, 5} {
		if strings.Contains(table, "| "+synthDay(same)+" | sleep |") {
			t.Errorf("night %d (pattern %d) differs for sleep", same, same%6)
		}
	}
	// The report in docs/work holds this table exactly.
	doc, err := os.ReadFile("../../../docs/work/2026-12-28-garmin-backfill/ranking-report.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), table) {
		t.Errorf("ranking-report.md does not hold the generated table:\n%s", table)
	}
	t.Logf("ranking report (synthetic):\n%s", table)
}

// The history through the real inbox and apply (F3's rule), the record's inbox row deleted before each purged copy:
// every stored night is F3's outcome (asleep minutes, HRV average, one record per night), and the report holds.
func TestGarminRankingReportOnPostgres(t *testing.T) {
	g := newGarminDB(t)
	g.rg.hook.apply = true
	g.rg.now = time.Unix(synthStart(synthNights-1)+36*3600, 0)
	for _, c := range synthHistory() {
		if c.purge {
			if _, err := g.pool.Exec(t.Context(), `DELETE FROM provider_inbox WHERE user_id=$1 AND kind=$2 AND record_id LIKE $3`,
				g.user, c.kind, fmt.Sprintf("%%:%s-%d", map[string]string{connect.KindSleep: "n", connect.KindHRV: "h"}[c.kind], c.night)); err != nil {
				t.Fatal(err)
			}
		}
		out, ev := g.offer(t, c.kind, c.payload())
		if out != store.HookStored && out != store.HookUpdated {
			t.Fatalf("%s night %d: %s", c.kind, c.night, out)
		}
		g.consume(t, *ev)
	}
	want := rank(synthHistory(), true)
	for n := range synthNights {
		lo, hi := time.Unix(synthStart(n), 0), time.Unix(synthStart(n)+8*3600, 0)
		var minutes, records int
		if err := g.pool.QueryRow(t.Context(), `SELECT COALESCE(sum(EXTRACT(EPOCH FROM end_at - start_at))::int / 60, 0), count(DISTINCT record_id)
			FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND start_at >= $2 AND end_at <= $3`, g.user, lo, hi).Scan(&minutes, &records); err != nil {
			t.Fatal(err)
		}
		if s := want[fmt.Sprintf("sleep/%d", n)]; records != 1 || minutes != 240+s.deep {
			t.Errorf("night %d sleep: %d min in %d records, want %s", n, minutes, records, s.effect())
		}
		var avg float64
		if err := g.pool.QueryRow(t.Context(), `SELECT value FROM samples WHERE user_id=$1 AND origin='direct' AND type='hrv_rmssd'
			AND start_at=$2 AND end_at=$3`, g.user, lo, hi).Scan(&avg); err != nil {
			t.Fatalf("night %d hrv: %v", n, err)
		}
		if h := want[fmt.Sprintf("hrv/%d", n)]; avg != h.avg {
			t.Errorf("night %d hrv: %.1f, want %s", n, avg, h.effect())
		}
	}
	table, sleepDays, hrvDays := rankingReport(synthHistory())
	if sleepDays != 15 || hrvDays != 45 {
		t.Fatalf("days differing: sleep %d, hrv %d", sleepDays, hrvDays)
	}
	t.Logf("ranking report (synthetic, applied on Postgres):\n%s", table)
}
