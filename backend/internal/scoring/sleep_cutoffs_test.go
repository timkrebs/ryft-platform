package scoring

import (
	"context"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// The sleep windows are the civil date's documented clock times (SCORING.md → Sleep): day D's night is the sleep
// ending from D−1 20:00 to D 13:00, its afternoon naps the sleep ending 13:00–20:00, so consecutive days tile
// [D−1 20:00, D 20:00) without a gap or an overlap. A clock time the zone skips resolves to the transition, a repeated
// one to its first occurrence (localClockIn, as DayStartIn does for midnight). Before RFT-186 F2 the cutoffs were
// elapsed hours from the day's first instant: in America/Santiago on 2026-09-06 (midnight skipped, the day starts at
// 01:00 -03) the night closed at 14:00, the morning naps began at 11:00 and the afternoon naps closed at 21:00 while
// the 7th's night opened at 20:00; on a European spring-forward day (Berlin 2026-03-29, 02:00 skipped) the same hour
// moved, and on a fall-back day (10-25) the naps closed at 19:00 and 19:00–20:00 belonged to no day.

func santiago(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// TestSleepWindowsTileAcrossTransitions: for each zone and each date around its transitions, DaySleepWindow of a day
// ends exactly where the next day's begins, and every cutoff that exists on the local clock is at its documented time.
func TestSleepWindowsTileAcrossTransitions(t *testing.T) {
	for _, c := range []struct {
		tz    string
		first string
		days  int
	}{
		{"America/Santiago", "2026-09-03", 7}, // midnight skipped on 09-06
		{"America/Santiago", "2026-04-02", 7}, // 23:00 repeated on 04-04
		{"Europe/Berlin", "2026-03-27", 5},    // 02:00 skipped on 03-29
		{"Europe/Berlin", "2026-10-23", 5},    // 02:00 repeated on 10-25
		{"America/Havana", "2026-10-30", 5},   // midnight repeated on 11-01
		{"America/New_York", "2026-10-30", 5}, // 01:00 repeated on 11-01
		{"Asia/Kolkata", "2026-11-09", 3},     // no transitions, half-hour offset
	} {
		loc, err := time.LoadLocation(c.tz)
		if err != nil {
			t.Fatal(err)
		}
		first, _ := time.Parse(dayLayout, c.first)
		for k := 0; k < c.days; k++ {
			day := first.AddDate(0, 0, k).Format(dayLayout)
			next := first.AddDate(0, 0, k+1).Format(dayLayout)
			d, _, _ := DayBoundsIn(day, loc)
			dn, _, _ := DayBoundsIn(next, loc)
			_, to := DaySleepWindow(d)
			from, _ := DaySleepWindow(dn)
			if !to.Equal(from) {
				t.Errorf("%s %s: the sleep window ends at %s, %s's begins at %s", c.tz, day, to.In(loc), next, from.In(loc))
			}
			nightFrom, nightTo := NightWindow(d)
			napFrom, napTo := NapWindow(d)
			for _, cut := range []struct {
				at         time.Time
				date, hour int // date: 0 the day, −1 the day before
			}{{nightFrom, -1, 20}, {nightTo, 0, 13}, {napFrom, 0, 10}, {napTo, 0, 20}} {
				want := time.Date(d.Year(), d.Month(), d.Day()+cut.date, cut.hour, 0, 0, 0, loc)
				if want.Hour() != cut.hour { // the clock skips this hour: the transition, not an hour off
					continue
				}
				if !cut.at.Equal(want) {
					t.Errorf("%s %s: cutoff %s, want %02d:00 on day %+d (%s)", c.tz, day, cut.at.In(loc), cut.hour, cut.date, want)
				}
			}
		}
	}
}

// TestSleepWindowsOnRegularDays: on a day without a transition between D−1 20:00 and D 20:00 the windows are the
// elapsed-hour ones every caller got before (D−4 h, +10 h, +13 h, +20 h from the day's first instant), for a year of
// days in five zones; and a day start from time.ParseInLocation (the api's day view, an hour early on the date before
// when midnight is skipped) names the same day as DayStartIn's.
func TestSleepWindowsOnRegularDays(t *testing.T) {
	for _, tz := range []string{"UTC", "Europe/Berlin", "America/New_York", "America/Santiago", "Asia/Kolkata"} {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			t.Fatal(err)
		}
		for k := 0; k < 365; k++ {
			date := time.Date(2026, 1, 1+k, 0, 0, 0, 0, time.UTC).Format(dayLayout)
			d, _, _ := DayBoundsIn(date, loc)
			_, off0 := d.Add(-4 * time.Hour).Zone()
			_, off1 := d.Add(20 * time.Hour).Zone()
			_, offD := d.Zone()
			if off0 == offD && off1 == offD {
				nf, nt := NightWindow(d)
				pf, pt := NapWindow(d)
				if !nf.Equal(d.Add(-4*time.Hour)) || !nt.Equal(d.Add(13*time.Hour)) || !pf.Equal(d.Add(10*time.Hour)) || !pt.Equal(d.Add(20*time.Hour)) {
					t.Errorf("%s %s: windows %s–%s, naps %s–%s moved on a regular day", tz, date, nf, nt, pf, pt)
				}
			}
			parsed, err := time.ParseInLocation(dayLayout, date, loc)
			if err != nil {
				t.Fatal(err)
			}
			a1, a2 := DaySleepWindow(parsed)
			b1, b2 := DaySleepWindow(d)
			if !a1.Equal(b1) || !a2.Equal(b2) {
				t.Errorf("%s %s: ParseInLocation's day start gives %s–%s, DayStartIn's %s–%s", tz, date, a1, a2, b1, b2)
			}
		}
	}
}

// santiagoSkippedMidnightSleep is the F2 case around America/Santiago's 2026-09-06 (midnight skipped, -04 → -03):
//
//   - the night 09-05 23:00 (-04) to 09-06 07:00 (-03): 7 h (the clock skips an hour);
//   - a nap 09-06 15:00–15:30: the 6th's nap, 30 minutes;
//   - 09-06 19:50–20:30, 40 minutes: it ends after 20:00, so it is the 7th's night (an evening doze stays with the
//     night, SCORING.md → Sleep), not the 6th's nap;
//   - the night 09-06 23:00 to 09-07 07:00: 8 h.
func santiagoSkippedMidnightSleep(loc *time.Location) []model.SleepSegment {
	at := func(day, h, m int) time.Time { return time.Date(2026, 9, day, h, m, 0, 0, loc) }
	return []model.SleepSegment{
		nseg(at(5, 23, 0), at(6, 7, 0), model.SleepCore),
		nseg(at(6, 15, 0), at(6, 15, 30), model.SleepCore),
		nseg(at(6, 19, 50), at(6, 20, 30), model.SleepCore),
		nseg(at(6, 23, 0), at(7, 7, 0), model.SleepCore),
	}
}

// TestSkippedMidnightSegmentCountsOnce runs computeDay's sleep steps (splitSleep, then sleepNeed) as scoreSteps does,
// from DayBoundsIn's day starts: every minute of sleep counts in exactly one day's window. The 6th: night 420, nap
// 30; the 7th: night 40 + 480 = 520, nap credit 30 (the 6th's nap only), need 480 − 30 = 450. Before the fix the
// 19:50 doze counted twice: the 6th's nap 70 (its window closed at 21:00), so the 7th's night 520 with a credit of 70,
// its need cut by the 40 minutes it also slept.
func TestSkippedMidnightSegmentCountsOnce(t *testing.T) {
	loc := santiago(t)
	segs := santiagoSkippedMidnightSleep(loc)
	d6, _, _ := DayBoundsIn("2026-09-06", loc)
	d7, _, _ := DayBoundsIn("2026-09-07", loc)
	n6, n7 := splitSleep(segs, d6), splitSleep(segs, d7)
	if n6.sleep.AsleepMin != 420 || n6.napMin != 30 {
		t.Errorf("2026-09-06: night %d min, nap %d; want 420 and 30", n6.sleep.AsleepMin, n6.napMin)
	}
	if n7.sleep.AsleepMin != 520 || n7.napYesterday != 30 || n7.napMin != 0 {
		t.Errorf("2026-09-07: night %d min, credit %d, nap %d; want 520, 30, 0", n7.sleep.AsleepMin, n7.napYesterday, n7.napMin)
	}
	if s := sleepNeed(480, nil, baselineSet{}, n7, loc); s.need.Nap != 30 || s.need.Total() != 450 {
		t.Errorf("2026-09-07: need %+v (total %d); want the 6th's 30-minute nap credit only, 450", s.need, s.need.Total())
	}
}

// TestEngineSkippedMidnightSleep is the case above through the store and the Engine (ComputeRange, as a sync and
// rescore_all.sh score): the stored rows of 09-06 and 09-07 for a user in America/Santiago. Opt-in like every engine
// test (RYFT_TEST_POSTGRES_URL).
func TestEngineSkippedMidnightSleep(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	loc := santiago(t)
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: ptrTo(loc.String())}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSleep(ctx, user, santiagoSkippedMidnightSleep(loc)); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeRange(ctx, user, "2026-09-05", "2026-09-07"); err != nil {
		t.Fatal(err)
	}
	days := scoresByDay(t, st, user, "2026-09-05", "2026-09-07")
	d5, d6, d7 := days["2026-09-05"], days["2026-09-06"], days["2026-09-07"]
	if deref(d5.NapMin) != 0 || deref(d6.SleepActualMin) != 420 || deref(d6.NapMin) != 30 {
		t.Errorf("09-05 nap %d; 09-06 night %d, nap %d; want 0, 420, 30", deref(d5.NapMin), deref(d6.SleepActualMin), deref(d6.NapMin))
	}
	if deref(d7.SleepActualMin) != 520 || deref(d7.SleepNeedNapMin) != 30 || deref(d7.NapMin) != 0 {
		t.Errorf("09-07 night %d, nap credit %d, nap %d; want 520, 30, 0", deref(d7.SleepActualMin), deref(d7.SleepNeedNapMin), deref(d7.NapMin))
	}
	if need := deref(d7.SleepNeedMin); need != deref(d7.SleepNeedBaseMin)+deref(d7.SleepNeedStrainMin)+deref(d7.SleepNeedDebtMin)-30 {
		t.Errorf("09-07 need %d: only the 6th's 30-minute nap may lower it", need)
	}
}
