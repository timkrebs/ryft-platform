package ryftage

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

var (
	sunday  = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	account = uuid.MustParse("11223344-5566-7788-9911-aabbccddeeff")
)

func ptr[T any](v T) *T { return &v }

func sampleDay(date time.Time) Day {
	return Day{
		Steps: 9000, Night: &Night{Minutes: 420, Start: date.Add(-time.Hour), End: date.Add(6 * time.Hour)},
		RestingHR: ptr(60.0), ZoneMinutes: ptr(60), AwakeHR: 300, AllHR: 600,
	}
}

func windowInputs(valid, daysPerWeek int) Inputs {
	in := Inputs{Profile: Profile{BirthYear: 1990}, Days: map[string]Day{}}
	for w := range valid {
		for d := range daysPerWeek {
			day := sunday.AddDate(0, 0, -w*7-d)
			in.Days[day.Format(time.DateOnly)] = sampleDay(day)
		}
	}
	return in
}

func TestWindowPins(t *testing.T) {
	for _, tc := range []struct {
		weeks, counted int
		status         string
	}{
		{13, 26, "ok"}, {5, 10, "ok"}, {4, 8, "preliminary"}, {2, 4, "preliminary"}, {1, 2, "locked"},
	} {
		t.Run(fmt.Sprint(tc.weeks), func(t *testing.T) {
			in := windowInputs(tc.weeks, 2)
			for w := tc.weeks; w < 13; w++ {
				d := sunday.AddDate(0, 0, -w*7)
				in.Days[d.Format(time.DateOnly)] = sampleDay(d)
			}
			in.Days["2026-11-30"] = sampleDay(sunday.AddDate(0, 0, 1))
			in.Days["2026-08-30"] = sampleDay(sunday.AddDate(0, 0, -91))
			out := in.Evaluate(account, sunday, FirstZoneModel, true)
			if out.Status != tc.status || *out.Window != (model.RyftAgeWindow{
				From: "2026-08-31", To: "2026-11-29", Weeks: 13, Days: 91, ValidWeeks: tc.weeks, CountedDays: tc.counted,
			}) {
				t.Fatalf("status %s, window %+v", out.Status, out.Window)
			}
			if tc.status == "locked" {
				if out.Locked.Progress.WeeksForPreliminary != 2 || out.Locked.Progress.WeeksForFull != 5 || out.Locked.Progress.ValidWeeks != 1 {
					t.Fatalf("unexpected progress %+v", out.Locked.Progress)
				}
			} else if *out.ChronologicalAge != 36 {
				t.Fatal("age did not use the window end year")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		edit   func(*Day)
		status string
	}{
		{"steps and HR without a night", func(d *Day) { d.Night = nil }, "locked"},
		{"check-in only", func(d *Day) { d.Night.Minutes, d.Night.CheckIn = 480, true }, "preliminary"},
		{"a night without steps", func(d *Day) { d.Steps = 0 }, "locked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := windowInputs(2, 2)
			d := seed.Days["2026-11-29"]
			tc.edit(&d)
			seed.Days["2026-11-29"] = d
			got := seed.Evaluate(account, sunday, "v", true)
			if got.Status != tc.status {
				t.Fatalf("got %s, want %s", got.Status, tc.status)
			}
			if tc.status == "preliminary" && (*got.Components[sleep].Value != 435 || *got.Components[sleep].Source != "both") {
				t.Fatal("reported time in bed did not count")
			}
		})
	}
}

// TestAdultRule pins D333/D336's "certainly 18": available from year(E) − birth_year ≥ 19 (model.RyftAgeAdult), the
// calendar age by E's year. Born 2008: 17 or 18 on any day of 2026, so unavailable on Sunday 2026-11-29 and on
// Thursday 2026-12-31, available on Sunday 2027-01-03 (calendar age 19). Born 2007: 19 in 2026.
func TestAdultRule(t *testing.T) {
	newYear := time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		birth int
		end   time.Time
		age   int // 0: unavailable
	}{
		{1990, sunday, 36},
		{2009, sunday, 0},
		{2008, sunday, 0},
		{2008, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), 0},
		{2008, newYear, 19},
		{2007, sunday, 19},
	} {
		in := Inputs{Profile: Profile{BirthYear: tc.birth}, Days: map[string]Day{}}
		for w := range 13 {
			for d := range 2 {
				day := tc.end.AddDate(0, 0, -w*7-d)
				in.Days[day.Format(time.DateOnly)] = sampleDay(day)
			}
		}
		got := in.Evaluate(account, tc.end, "v", true)
		switch {
		case tc.age == 0 && (got.Status != "unavailable" || got.Age != nil || got.Window != nil || got.Components != nil):
			t.Errorf("born %d, E %s: want a bare unavailable, got %+v", tc.birth, tc.end.Format(time.DateOnly), got)
		case tc.age != 0 && (got.Status != "ok" || *got.ChronologicalAge != tc.age):
			t.Errorf("born %d, E %s: got %s, calendar age %v, want ok %d", tc.birth, tc.end.Format(time.DateOnly),
				got.Status, got.ChronologicalAge, tc.age)
		}
	}
	if got := (Inputs{Days: map[string]Day{}}).Evaluate(account, sunday, "v", true); got.Status != "locked" ||
		got.Locked.Reason != "birth_year_missing" || got.Window != nil || got.Locked.Progress != nil {
		t.Fatalf("no birth year: %+v", got)
	}
}

func TestInputQualityPins(t *testing.T) {
	for _, n := range []int{1, 14, 15, 60} {
		days := make([]Day, 60)
		for i := range days {
			days[i] = sampleDay(sunday)
			days[i].Night.CheckIn = i < n
		}
		parts := components(summarize(days), Profile{}, 36, nil)
		quality, source := "measured", "both"
		if n >= 15 {
			quality = "estimated"
		}
		if n == 60 {
			source = "check_in"
		}
		for _, j := range []int{sleep, regularity} {
			if parts[j].Quality != quality || *parts[j].Source != source {
				t.Errorf("%d check-ins: got %+v", n, parts[j])
			}
		}
	}
	days := make([]Day, 40)
	for i := range days {
		days[i] = sampleDay(sunday)
		if i >= 3 {
			days[i].RestingHR = nil
		}
		if i >= 20 {
			days[i].AwakeHR = 295
		}
	}
	parts := components(summarize(days), Profile{BodyConsent: true, Sex: "unspecified", WeightKG: ptr(75.0)}, 36, &Reading{Value: 40})
	if parts[restingHR].State != "missing" || parts[restingHR].Years != 0 ||
		parts[zone].State != "ok" || parts[vo2max].State != "missing" || parts[vo2max].Years != 0 ||
		!slices.Equal(parts[vo2max].Needs, []string{"sex"}) {
		t.Fatalf("unexpected components %+v", parts)
	}
	days[19].AwakeHR = 295
	if got := components(summarize(days), Profile{}, 36, nil)[zone].State; got != "limited" {
		t.Fatal(got)
	}
	for i := range days {
		days[i].ZoneMinutes, days[i].AwakeHR, days[i].AllHR = ptr(0), 0, 0
	}
	// The keys establish that heart rate was recorded, even if an average-only workout earns zero.
	if got := components(summarize(days), Profile{}, 36, nil)[zone]; got.State != "limited" ||
		got.Quality != "measured" || got.Value == nil || *got.Value != 0 || got.Years != 0 ||
		!slices.Equal(got.Needs, []string{"daytime_heart_rate"}) {
		t.Fatal(got)
	}
	for i := 3; i < len(days); i++ {
		days[i].ZoneMinutes = nil
	}
	// Three days with a value and no heart rate on the others: an iPhone-only window needs a watch (D339).
	if got := components(summarize(days), Profile{}, 36, nil)[zone]; got.State != "missing" ||
		!slices.Equal(got.Needs, []string{"daytime_heart_rate"}) {
		t.Fatal(got)
	}
	// Heart rate on the days but no value yet (scored before the consent): a rescore fills them.
	for i := range days {
		days[i].AllHR = 60
	}
	if got := components(summarize(days), Profile{}, 36, nil)[zone]; got.State != "missing" ||
		!slices.Equal(got.Needs, []string{"more_days"}) {
		t.Fatal(got)
	}

	nights := make([]Day, 14)
	for i := range nights {
		nights[i] = sampleDay(sunday)
		mid := sunday.Add(time.Duration(2*(i%2)-1) * 10 * time.Minute)
		nights[i].Night = &Night{Minutes: 420, Start: mid.Add(-210 * time.Minute), End: mid.Add(210 * time.Minute)}
	}
	s := summarize(nights)
	if math.Abs(s.sd-10.37749) > .005 || components(s, Profile{}, 36, nil)[regularity].Years != 0 {
		t.Fatalf("midpoint SD %.6f", s.sd)
	}
	if got := components(summarize(nights[:6]), Profile{}, 36, nil)[regularity]; got.State != "missing" {
		t.Fatal(got)
	}
}

func TestHeartZoneExcludesDaysWithoutHeartRate(t *testing.T) {
	in := windowInputs(6, 2)
	for w := range 6 {
		key := sunday.AddDate(0, 0, -w*7-1).Format(time.DateOnly)
		day := in.Days[key]
		day.ZoneMinutes, day.AwakeHR, day.AllHR = nil, 0, 0
		in.Days[key] = day
	}
	out := in.Evaluate(account, sunday, FirstZoneModel, true)
	part := out.Components[zone]
	// The audit vector B-14 on the read side. Encoding those six no-data days as measured zeroes gave 210 min/week
	// and −1.394 years. This test feeds absent keys directly, so it passes on the old summarize too: the fail-before
	// proofs are TestHeartZoneMinutes (no heart rate), TestHeartZoneDetailsOmitUnknown and TestAgeDayInputModelFloor.
	if out.Window.CountedDays != 12 || part.Value == nil || *part.Value != 420 || math.Abs(part.Years-(-2.388)) > 0.005 ||
		part.State != "ok" || part.Quality != "measured" {
		t.Fatalf("want 420 min/week and −2.388 years, ok and measured for 12 counted days, got %+v", part)
	}
}

func TestConfidencePins(t *testing.T) {
	for _, tc := range []struct{ status, rhr, sleep, zone, optional, want string }{
		{"ok", "measured", "measured", "ok", "measured", "high"},
		{"ok", "measured", "measured", "ok", "missing", "high"},
		{"ok", "measured", "measured", "limited", "missing", "medium"},
		{"ok", "measured", "estimated", "ok", "missing", "medium"},
		{"ok", "missing", "measured", "ok", "missing", "medium"},
		{"ok", "measured", "measured", "missing", "missing", "medium"},
		{"preliminary", "measured", "measured", "ok", "missing", "medium"},
		{"ok", "missing", "measured", "limited", "missing", "low"},
		{"ok", "measured", "estimated", "limited", "missing", "low"},
		{"preliminary", "measured", "measured", "limited", "missing", "low"},
		{"ok", "missing", "estimated", "missing", "missing", "low"},
		{"locked", "", "", "", "", ""},
		{"unavailable", "", "", "", "", ""},
	} {
		parts := []model.RyftAgeComponent{
			{Quality: tc.rhr}, {Quality: "measured"}, {Quality: tc.sleep},
			{State: tc.zone, Quality: "measured"}, {Quality: tc.optional}, {Quality: tc.optional},
		}
		if tc.zone == "missing" {
			parts[zone].Quality = "missing"
		}
		got := confidence(tc.status, parts)
		if (tc.want == "" && got != nil) || (tc.want != "" && (got == nil || *got != tc.want)) {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}

func TestRoundingAndFloor(t *testing.T) {
	for _, tc := range []struct {
		raw   [6]float64
		want  [6]float64
		delta float64
	}{
		{[6]float64{0, -.610, 0, -2.388}, [6]float64{0, -.6, 0, -2.4}, -3},
		{[6]float64{.435, 2.136, .801}, [6]float64{.4, 2.2, .8}, 3.4},
		{[6]float64{.04, .04, .04}, [6]float64{.1}, .1},
		{[6]float64{-.25}, [6]float64{-.3}, -.3},
	} {
		var parts []model.RyftAgeComponent
		var sum float64
		for _, v := range tc.raw {
			parts = append(parts, model.RyftAgeComponent{Value: ptr(1.0), Years: v})
			sum += v
		}
		if got := round(sum, 10); got != tc.delta {
			t.Errorf("delta %.2f, want %.2f", got, tc.delta)
		}
		for i, c := range roundComponents(parts, sum) {
			if c.Years != tc.want[i] {
				t.Errorf("%v component %d: %.2f, want %.2f", tc.raw, i, c.Years, tc.want[i])
			}
		}
	}
	in := windowInputs(13, 7)
	in.Profile.BirthYear = 2007
	out := Rounded(in.Evaluate(account, sunday, "v", true))
	if len(out.Components) != 6 || !out.FloorApplied || *out.Age != 18 || out.Interval.Low != 18 || len(out.Options) != 0 {
		t.Fatalf("floor response %+v", out)
	}
	var tenths int
	for _, c := range out.Components {
		tenths += int(math.Round(c.Years * 10))
	}
	if tenths != int(math.Round(*out.Delta*10)) {
		t.Fatalf("components sum to %d tenths, delta is %.1f", tenths, *out.Delta)
	}
}

func TestTrendUsesOnlyCommonInputs(t *testing.T) {
	in := windowInputs(13, 7)
	in.Profile.BodyConsent, in.Profile.WeightKG, in.Profile.Sex = true, ptr(75.0), "male"
	in.VO2 = []Reading{{Day: "2026-09-30", At: sunday.AddDate(0, 0, -60), Value: 70}}
	for i := 28; i < 91; i++ {
		day := sunday.AddDate(0, 0, -i).Format(time.DateOnly)
		d := in.Days[day]
		d.Steps = 8000
		in.Days[day] = d
	}
	out := Rounded(in.Evaluate(account, sunday, "v", true))
	if out.Trend == nil || *out.Trend != -.4 || out.Components[vo2max].Value == nil {
		t.Fatalf("expected a %.1f trend with VO2 only in the full window, got %v", -.4, out.Trend)
	}
	for i := 14; i < 28; i++ {
		delete(in.Days, sunday.AddDate(0, 0, -i).Format(time.DateOnly))
	}
	if got := in.Evaluate(account, sunday, "v", true).Trend; got != nil {
		t.Fatal("trend with two valid recent blocks")
	}
	if got := windowInputs(4, 7).Evaluate(account, sunday, "v", true).Trend; got != nil {
		t.Fatal("preliminary trend")
	}
}

// RescoreDays covers, for every weekday the read can fall on, the dates from the oldest kept week's window start
// through today, and not one date more than the worst weekday needs.
func TestRescoreDaysCoversTheRetainedHistory(t *testing.T) {
	widest := 0
	for offset := range 7 {
		today := time.Date(2026, 12, 2+offset, 0, 0, 0, 0, time.UTC)
		end := today.AddDate(0, 0, -1)
		oldestWeek := ClosedWeek(end).AddDate(0, 0, -7*(HistoryWeeks-1))
		first := windowStart(oldestWeek, windowWeeks)
		need := int(today.Sub(first)/(24*time.Hour)) + 1
		if need > RescoreDays {
			t.Errorf("today %s needs %d dates back to %s; RescoreDays = %d", today.Format(time.DateOnly), need, first.Format(time.DateOnly), RescoreDays)
		}
		widest = max(widest, need)
	}
	if widest != RescoreDays || RescoreDays != 455 {
		t.Errorf("widest need = %d, RescoreDays = %d; want both 455", widest, RescoreDays)
	}
}

func TestAgeWindowWithOlderHeartZoneKeysAbsent(t *testing.T) {
	in := windowInputs(6, 2)
	for key, d := range in.Days {
		// Rescored beyond the disclosed window. The ordinary HR minutes survive.
		d.ZoneMinutes, d.AwakeHR = nil, 0
		in.Days[key] = d
	}
	out := in.Evaluate(account, sunday, FirstZoneModel, true)
	if out.Status != "ok" || out.Window.CountedDays != 12 {
		t.Fatalf("age with measured steps and sleep: %s, window %+v", out.Status, out.Window)
	}
	if part := out.Components[zone]; part.State != "missing" || part.Value != nil || part.Quality != "missing" {
		t.Fatalf("heart-zone component without admitted keys: %+v", part)
	}
}
