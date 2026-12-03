package scoring

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// ModelVersion names the scoring model: YEAR.MONTH.N. Bump it with every change
// that moves a stored number (a formula, a constant, a source rule), add the
// entry to changelog.json in the same commit, and rescore everyone after the
// deploy (docs/SCORING.md → Model version, D80). Scoring writes it on every
// daily_scores row and workout.
const ModelVersion = "2026.12.3"

// HeartZoneModel is the first model whose zone keys distinguish unknown heart rate from a measured zero and
// count workout and sampled minutes only once (D339).
const HeartZoneModel = model.RyftAgeInputModel

// ActiveMinModel is the model that introduced daily_scores.active_min (D311).
// An older image's upsert does not write the column, so after a rollback a row
// it rescored keeps a newer pass's active_min under its own, older
// model_version; the read serves the field only from rows of this model or
// later (ModelAtLeast).
const ActiveMinModel = "2026.11.2"

// ModelAtLeast reports whether version (YEAR.MONTH.N) is min or a later model,
// comparing the three parts as numbers ("2026.11.10" is after "2026.11.9").
// A version that does not parse is never at least anything.
func ModelAtLeast(version, min string) bool {
	v, okV := modelParts(version)
	m, okM := modelParts(min)
	return okV && okM && slices.Compare(v[:], m[:]) >= 0
}

func modelParts(version string) ([3]int, bool) {
	var p [3]int
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return p, false
	}
	for i, s := range parts {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || strconv.Itoa(n) != s {
			return p, false
		}
		p[i] = n
	}
	return p, true
}

//go:embed changelog.json
var changelogJSON []byte

// ModelChange is one changelog entry.
type ModelChange struct {
	Version   string   `json:"version"`
	Date      string   `json:"date"`
	SummaryEN string   `json:"summary_en"`
	SummaryDE string   `json:"summary_de"`
	Affects   []string `json:"affects"`
}

// Changelog is the model's history, newest first; checked when parsed.
func Changelog() ([]ModelChange, error) {
	var out []ModelChange
	if err := json.Unmarshal(changelogJSON, &out); err != nil {
		return nil, fmt.Errorf("changelog.json: %w", err)
	}
	if len(out) == 0 || out[0].Version != ModelVersion {
		return nil, fmt.Errorf("changelog.json: the newest entry must be ModelVersion %s", ModelVersion)
	}
	for k, c := range out {
		// affects may be empty (a version that moves stored numbers but no
		// trend metric, 2026.10.3), never missing: the app decodes [String].
		if _, err := time.Parse("2006-01-02", c.Date); err != nil || c.SummaryEN == "" || c.SummaryDE == "" || c.Affects == nil {
			return nil, fmt.Errorf("changelog.json: entry %s needs a date, both summaries and what it affects ([] for no trend metric)", c.Version)
		}
		if k > 0 && (c.Version >= out[k-1].Version || c.Date > out[k-1].Date) {
			return nil, fmt.Errorf("changelog.json: entries newest first (%s after %s)", c.Version, out[k-1].Version)
		}
		for _, m := range c.Affects {
			if !model.KnownTrendMetrics[m] {
				return nil, fmt.Errorf("changelog.json: %s affects unknown metric %q", c.Version, m)
			}
		}
		if !slices.IsSorted(c.Affects) {
			return nil, fmt.Errorf("changelog.json: %s lists affects sorted", c.Version)
		}
	}
	return out, nil
}
