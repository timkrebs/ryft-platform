package scoring

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// The inventory's HRV type is the night's: whichever of this and D468 step 4 (#497) merges second must adapt
// InventoryHRVType here.
func TestInventoryHRVTypeIsTheNights(t *testing.T) {
	if nightHRVType != InventoryHRVType {
		t.Fatalf("the night's HRV reads %s, the inventory %s", nightHRVType, InventoryHRVType)
	}
}

// OvernightSource is overnightMean's choice: each source reads one value of its own, so the mean names the source.
func TestOvernightSourceIsOvernightMeans(t *testing.T) {
	value := map[string]float64{"watch": 41, "ring": 52, "phone": 63, "": 74}
	of := func(pairs ...any) []model.Sample {
		var xs []model.Sample
		for i := 0; i < len(pairs); i += 2 {
			source, n := pairs[i].(string), pairs[i+1].(int)
			for range n {
				xs = append(xs, model.Sample{Source: source, Value: value[source]})
			}
		}
		return xs
	}
	zero := func(source string, n int) []model.Sample {
		xs := make([]model.Sample, n)
		for i := range xs {
			xs[i] = model.Sample{Source: source, Value: float64(-i)}
		}
		return xs
	}
	sets := map[string][]model.Sample{
		"one source":      of("watch", 3),
		"most readings":   of("watch", 3, "ring", 5),
		"tie":             of("watch", 2, "ring", 2, "phone", 2),
		"zeros outnumber": append(zero("watch", 9), of("ring", 2)...),
		"zeros only":      zero("watch", 3),
		"empty name":      of("", 2, "ring", 1),
		"none":            nil,
	}
	nights := []*string{nil, ptrTo("watch"), ptrTo("ring"), ptrTo("phone"), ptrTo(""), ptrTo("absent")}
	for name, xs := range sets {
		for _, night := range nights {
			got := OvernightSource(xs, night)
			mean := overnightMean(xs, night)
			switch {
			case mean == nil && got != "":
				t.Errorf("%s, night %v: source %q without a mean", name, deref2(night), got)
			case mean != nil && value[got] != *mean:
				t.Errorf("%s, night %v: source %q, mean %.1f", name, deref2(night), got, *mean)
			}
		}
	}
}

func deref2(s *string) string {
	if s == nil {
		return "none"
	}
	return *s
}

// OvernightSpan and OvernightOf are loadNight's sleep read and window, step for step.
func TestOvernightOfIsLoadNightsWindow(t *testing.T) {
	d := time.Date(2026, 12, 24, 0, 0, 0, 0, time.FixedZone("synthetic", 3600))
	from, _ := DaySleepWindow(scoringDayOffset(d, -1))
	_, to := DaySleepWindow(d)
	if f, tt := OvernightSpan(d); !f.Equal(from) || !tt.Equal(to) {
		t.Fatalf("span %v %v", f, tt)
	}
	segs := []model.SleepSegment{{Start: d.Add(-2 * time.Hour), End: d.Add(6 * time.Hour), Stage: model.SleepAsleep, Source: "watch"}}
	n := splitSleep(segs, d)
	wantFrom, wantTo := overnightWindow(n.sleep, d)
	f, tt, src := OvernightOf(segs, d)
	if !f.Equal(wantFrom) || !tt.Equal(wantTo) || src == nil || *src != "watch" {
		t.Fatalf("window %v %v %v", f, tt, src)
	}
	nf, nt := NightWindow(d)
	if f, tt, src := OvernightOf(nil, d); !f.Equal(nf) || !tt.Equal(nt) || src != nil {
		t.Fatal("without a night: the night window, no source")
	}
}
