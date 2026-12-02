package ryftage

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

func digestInputs() Inputs {
	in := windowInputs(13, 2)
	in.Profile = Profile{BirthYear: 1990, BodyConsent: true, Sex: "female", WeightKG: ptr(60.0)}
	in.VO2 = []Reading{{Day: "2026-11-20", At: time.Date(2026, 11, 20, 7, 30, 0, 0, time.UTC), Value: 41.5}}
	return in
}

func digestHex(t *testing.T, in Inputs) string {
	t.Helper()
	sum, err := in.Digest(sunday)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(sum[:])
}

// TestDigestCanonical pins the encoding (D336, review S-S1): a stored row is due when its digest no longer matches,
// so an accidental change to the encoding would recompute every week once. Move the constant only with digestVersion.
func TestDigestCanonical(t *testing.T) {
	const pinned = "5f2fc27fecd75041305ddb806c218b4c62ade66bc2cb1da700a6e99486782674"
	base := digestHex(t, digestInputs())
	if base != pinned {
		t.Fatalf("digest %s, pinned %s: the canonical encoding moved", base, pinned)
	}

	// No profile field: sex, weight and birth year leave the digest (they would be guessable from it).
	for name, edit := range map[string]func(*Inputs){
		"sex":        func(in *Inputs) { in.Profile.Sex = "male" },
		"no sex":     func(in *Inputs) { in.Profile.Sex = "" },
		"weight":     func(in *Inputs) { in.Profile.WeightKG = ptr(61.0) },
		"no weight":  func(in *Inputs) { in.Profile.WeightKG = nil },
		"birth year": func(in *Inputs) { in.Profile.BirthYear = 1991 },
		"a day outside the window": func(in *Inputs) {
			in.Days["2026-08-30"] = sampleDay(sunday.AddDate(0, 0, -91))
			in.Days["2026-11-30"] = sampleDay(sunday.AddDate(0, 0, 1))
		},
		"a reading outside the window": func(in *Inputs) {
			in.VO2 = append(in.VO2, Reading{Day: "2026-11-30", At: sunday.AddDate(0, 0, 1), Value: 50})
		},
		"the same instants in another zone": func(in *Inputs) {
			berlin, _ := time.LoadLocation("Europe/Berlin")
			for k, d := range in.Days {
				n := *d.Night
				n.Start, n.End = n.Start.In(berlin), n.End.In(berlin)
				d.Night = &n
				in.Days[k] = d
			}
			in.VO2[0].At = in.VO2[0].At.In(berlin)
		},
	} {
		in := digestInputs()
		edit(&in)
		if got := digestHex(t, in); got != base {
			t.Errorf("%s moved the digest", name)
		}
	}

	// The day inputs and the reading stay in it.
	for name, edit := range map[string]func(*Inputs){
		"steps":      func(in *Inputs) { setDay(in, func(d *Day) { d.Steps++ }) },
		"resting HR": func(in *Inputs) { setDay(in, func(d *Day) { d.RestingHR = nil }) },
		"night minutes": func(in *Inputs) {
			setDay(in, func(d *Day) { d.Night = &Night{Minutes: 421, Start: d.Night.Start, End: d.Night.End} })
		},
		"night start": func(in *Inputs) {
			setDay(in, func(d *Day) { d.Night = &Night{Minutes: 420, Start: d.Night.Start.Add(time.Minute), End: d.Night.End} })
		},
		"check-in": func(in *Inputs) { setDay(in, func(d *Day) { n := *d.Night; n.CheckIn = true; d.Night = &n }) },
		"in-bed-only night": func(in *Inputs) {
			setDay(in, func(d *Day) { n := *d.Night; n.InBedOnly = true; d.Night = &n })
		},
		"zone minutes":    func(in *Inputs) { setDay(in, func(d *Day) { d.ZoneMinutes = ptr(61) }) },
		"zone key absent": func(in *Inputs) { setDay(in, func(d *Day) { d.ZoneMinutes = nil }) },
		"awake HR":        func(in *Inputs) { setDay(in, func(d *Day) { d.AwakeHR++ }) },
		"all HR":          func(in *Inputs) { setDay(in, func(d *Day) { d.AllHR++ }) },
		"a new day":       func(in *Inputs) { in.Days["2026-11-25"] = sampleDay(sunday.AddDate(0, 0, -4)) },
		"reading value":   func(in *Inputs) { in.VO2[0].Value = 41.6 },
		"no body consent": func(in *Inputs) { in.Profile.BodyConsent = false },
	} {
		in := digestInputs()
		edit(&in)
		if got := digestHex(t, in); got == base {
			t.Errorf("%s did not move the digest", name)
		}
	}
}

// TestFitnessRecheck: with no profile field in the digest, a stored week is due when its VO₂max component differs
// under the current profile (D336). Fitness gives the component Evaluate stores; a jsonb round trip compares equal; a
// weight, sex or consent change does not.
func TestFitnessRecheck(t *testing.T) {
	in := digestInputs()
	stored := in.Evaluate(account, sunday, "v", false).Components[vo2max]
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	var back model.RyftAgeComponent
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	// female, 36 (2026 − 1990), 60 kg: expected 79.9 − 14.04 − 13.7 − 16.799 = 35.361; (41.5 − 35.361)/3.5 · ln 0.88 · 10.
	if now := in.Fitness(sunday); !SameFitness(back, now) || stored.Value == nil || math.Abs(*stored.Expected-35.361) > .005 ||
		math.Abs(stored.Years-(-2.242)) > .005 {
		t.Fatalf("stored %+v, recomputed %+v", back, now)
	}
	for name, edit := range map[string]func(*Inputs){
		"weight":       func(in *Inputs) { in.Profile.WeightKG = ptr(62.0) },
		"no weight":    func(in *Inputs) { in.Profile.WeightKG = nil },
		"sex":          func(in *Inputs) { in.Profile.Sex = "unspecified" },
		"body consent": func(in *Inputs) { in.Profile.BodyConsent = false },
		"no reading":   func(in *Inputs) { in.VO2 = nil },
	} {
		changed := digestInputs()
		edit(&changed)
		if SameFitness(back, changed.Fitness(sunday)) {
			t.Errorf("%s: the stored fitness component still compares equal", name)
		}
	}
}

func setDay(in *Inputs, edit func(*Day)) {
	d := in.Days["2026-11-29"]
	edit(&d)
	in.Days["2026-11-29"] = d
}
