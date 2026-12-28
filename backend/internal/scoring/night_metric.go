package scoring

import (
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// D257. A day contributes exactly one observation to its method's history.
// Earlier scores with no label used SDNN. A day without a reading keeps
// the most recent baseline for calibration, but exposes no reading.
func (n *overnight) chooseHRV(sdnn, rmssd []model.Sample, hist []store.History) {
	var countSD, countRM int
	n.hrvMetric = model.HRVSDNN
	for _, h := range hist {
		if h.HRV == nil || *h.HRV <= 0 {
			continue
		}
		if h.HRVMetric == model.HRVRMSSD {
			if countSD+countRM == 0 {
				n.hrvMetric = model.HRVRMSSD
			}
			countRM++
		} else {
			countSD++
		}
	}
	s := overnightMean(sdnn, n.sleepSource)
	// Direct summaries cover the night. Their accompanying 5-minute
	// points have zero duration and must not give that source extra votes.
	readings := make([]model.Sample, 0, len(rmssd))
	for _, x := range rmssd {
		if x.Source == connect.SourceName("garmin") && !x.End.After(x.Start) {
			continue
		}
		readings = append(readings, x)
	}
	r := overnightMean(readings, n.sleepSource)
	switch {
	case r != nil && (s == nil || countRM >= countSD):
		n.hrv, n.hrvMetric = r, model.HRVRMSSD
	case s != nil:
		n.hrv, n.hrvMetric = s, model.HRVSDNN
	default:
		n.hrv = nil
	}
}
