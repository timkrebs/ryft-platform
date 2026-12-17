package scoring

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// No personal record holds the body weight: the operator's erasure of an account's health data clears the body weight
// of the sessions that stay and relies on this, so a record needs no recompute for it. A bodyweight exercise has max_reps
// and the added load as max_weight; the e1RM and the volume record belong to weight exercises. The same sets with another
// body weight give the same records.
func TestPersonalRecordsDoNotUseTheBodyWeight(t *testing.T) {
	ex := model.Exercise{ID: uuid.New(), LoadType: model.LoadBodyweight, BodyweightFactor: 1}
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	reps, added := 8, 10.0
	set := model.Set{ID: uuid.New(), Reps: &reps, WeightKG: &added, CompletedAt: &at}
	sets := func(bodyweight *float64) []store.LoggedSet {
		return []store.LoggedSet{{SessionID: uuid.New(), ExerciseID: ex.ID, SessionStart: at, Bodyweight: bodyweight, Set: set}}
	}
	heavy, light := 120.0, 55.0
	a, b, none := PersonalRecords(sets(&heavy), ex), PersonalRecords(sets(&light), ex), PersonalRecords(sets(nil), ex)
	// The session ids differ between the calls; the values and kinds are what is compared.
	shape := func(prs []model.PR) map[string]float64 {
		out := map[string]float64{}
		for _, p := range prs {
			out[p.Kind] = p.Value
		}
		return out
	}
	if !reflect.DeepEqual(shape(a), shape(b)) || !reflect.DeepEqual(shape(a), shape(none)) {
		t.Fatalf("records depend on the body weight: %v / %v / %v", shape(a), shape(b), shape(none))
	}
	if got := shape(a); len(got) != 2 || got[model.PRMaxReps] != 8 || got[model.PRMaxWeight] != 10 {
		t.Fatalf("a bodyweight exercise holds max_reps and the added load as max_weight: %v", got)
	}
}
