package scoring

import (
	"testing"

	"github.com/timkrebs/ryft/internal/model"
)

// model.LocalDatesOverlapping lists the dates a workout's change must rescore, and stops at the horizon active time
// reads back (activeLookback). The two are one number in two packages (model cannot import scoring), so a change of
// either one fails here.
func TestActiveLookbackIsTheRescoreHorizon(t *testing.T) {
	if activeLookback != model.MaxOverlapSpan {
		t.Fatalf("activeLookback = %v, model.MaxOverlapSpan = %v: the dates a changed workout queues must reach as far as active time counts it",
			activeLookback, model.MaxOverlapSpan)
	}
}
