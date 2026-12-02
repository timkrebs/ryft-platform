package ryftage

import (
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// digestVersion names the canonical encoding below. Changing a field, a tag or a format makes every stored week due
// once (its digest no longer matches): bump it deliberately, never by a rename of Day or Night.
// The optional in-bed-only marker is omitted for original inputs (D339).
const digestVersion = 1

// digestNight, digestDay and digestReading are the canonical encoding of the inputs a week's row depends on. They are
// separate from Day, Night and Reading so that a change to those types cannot move the digest silently.
type digestNight struct {
	Minutes   int    `json:"min"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Offset    int    `json:"offset"`
	CheckIn   bool   `json:"check_in"`
	InBedOnly bool   `json:"in_bed_only,omitempty"`
}

type digestDay struct {
	Steps     int          `json:"steps"`
	RestingHR *float64     `json:"rhr"`
	Night     *digestNight `json:"night"`
	Zone      *int         `json:"zone"`
	AwakeHR   int          `json:"awake_hr"`
	AllHR     int          `json:"all_hr"`
}

type digestReading struct {
	Day   string  `json:"day"`
	At    string  `json:"at"`
	Value float64 `json:"value"`
}

// Digest is the SHA-256 of the window's gated day inputs and of its VO₂max reading (D336), with date keys sorted by
// encoding/json and every instant in UTC RFC 3339, so equal inputs give equal bytes. **No profile field** (S-S1):
// sex, weight and birth year take few values, so a hash over them could be guessed back, and a cleared value must not
// survive in a stored row; a PATCH that changes one deletes the rows instead, and the api recomputes a week whose
// fitness component differs under the current profile.
func (in Inputs) Digest(end time.Time) ([sha256.Size]byte, error) {
	from := windowStart(end, windowWeeks)
	w := model.RyftAgeWindow{From: from.Format(time.DateOnly), To: end.Format(time.DateOnly)}
	days := make(map[string]digestDay, WindowDays)
	for day := from; !day.After(end); day = day.AddDate(0, 0, 1) {
		key := day.Format(time.DateOnly)
		d, ok := in.Days[key]
		if !ok {
			continue
		}
		out := digestDay{Steps: d.Steps, RestingHR: d.RestingHR, Zone: d.ZoneMinutes, AwakeHR: d.AwakeHR, AllHR: d.AllHR}
		if n := d.Night; n != nil {
			out.Night = &digestNight{Minutes: n.Minutes, Start: instant(n.Start), End: instant(n.End),
				Offset: n.OffsetSec, CheckIn: n.CheckIn, InBedOnly: n.InBedOnly}
		}
		days[key] = out
	}
	var vo2 *digestReading
	if r := in.latestVO2(w); r != nil {
		vo2 = &digestReading{Day: r.Day, At: instant(r.At), Value: r.Value}
	}
	data, err := json.Marshal(struct {
		Version int                  `json:"v"`
		End     string               `json:"end"`
		Days    map[string]digestDay `json:"days"`
		VO2     *digestReading       `json:"vo2"`
	}{digestVersion, w.To, days, vo2})
	return sha256.Sum256(data), err
}

func instant(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
