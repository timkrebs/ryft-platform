package main

import (
	"errors"
	"net/http"
	"time"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func (h *handler) statusPolicy() func(string) bool {
	names := h.statusPolicyNames
	if names == nil {
		names = model.NamesAthleteStatus
	}
	return func(version string) bool {
		return names(h.beta.PrivacyPolicyVersion) && names(version)
	}
}

func statusConsentRequired(w http.ResponseWriter, r *http.Request) {
	gate.Apply(w, r, config.ModeOn, true, model.CodeConsentRequired,
		"consent to a privacy policy that covers athlete status is required", "api")
}

// statusDates validates calendar dates before ranges or the status value.
func statusDates(put model.StatusPut, today string) (malformed bool, problem string) {
	localToday, _ := time.Parse(dayLayout, today)
	from := today
	if put.From != nil {
		from = *put.From
	}
	for _, date := range []*string{&from, put.Until} {
		if date == nil {
			continue
		}
		t, err := time.Parse(dayLayout, *date)
		if err != nil || t.Year() < 1 || t.Format(dayLayout) != *date {
			return true, "from and until must be YYYY-MM-DD"
		}
	}
	switch put.Status {
	case model.StatusNormal, model.StatusSick, model.StatusInjured, model.StatusTravelling, model.StatusOnBreak:
	default:
		return false, "invalid athlete status"
	}
	switch {
	case from > today:
		return false, "from must be on or before today"
	case put.Status != model.StatusNormal && from < localToday.AddDate(0, 0, -30).Format(dayLayout):
		return false, "from must be within the past 30 days"
	case put.Until != nil && *put.Until < from:
		return false, "until must be on or after from"
	case put.Until != nil && *put.Until > localToday.AddDate(0, 0, 180).Format(dayLayout):
		return false, "until must be within 180 days from today"
	}
	return false, ""
}

func (h *handler) getStatus(w http.ResponseWriter, r *http.Request) {
	today, _, err := h.localToday(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	periods, err := h.st.AllStatusPeriods(r.Context(), userOf(r).ID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.StatusStateOn(periods, today))
}

func (h *handler) putStatus(w http.ResponseWriter, r *http.Request) {
	var put *model.StatusPut
	err := httpx.ReadSingleJSON(w, r, &put, httpx.MaxBodyDefault)
	if err != nil || put == nil {
		// Decoder errors can contain client-supplied strings, including keys.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteDecodeError(w, err)
		} else {
			httpx.WriteError(w, http.StatusBadRequest, "invalid status body")
		}
		return
	}
	today, _, err := h.localToday(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if malformed, problem := statusDates(*put, today); problem != "" {
		code := http.StatusUnprocessableEntity
		if malformed {
			code = http.StatusBadRequest
		}
		httpx.WriteError(w, code, problem)
		return
	}
	ctx, u := r.Context(), userOf(r)
	if put.Status != model.StatusNormal {
		on, err := h.st.TodayRecommendationEnabled(ctx, u.ID)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		if !on {
			httpx.NotFound(w, r)
			return
		}
		if u.Consent == nil || !h.statusPolicy()(u.Consent.PolicyVersion) {
			statusConsentRequired(w, r)
			return
		}
	}
	// The store rechecks this grant under lockApply (D332): a withdrawal or a
	// replacement grant since the user row was read refuses the write.
	out, err := h.st.PutStatus(ctx, u.ID, u.Consent, *put, today, h.statusPolicy())
	switch {
	case errors.Is(err, store.ErrAthleteStatusConsentRequired):
		statusConsentRequired(w, r)
	case err != nil:
		httpx.Fail(w, r, err)
	default:
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}

func (h *handler) deleteStatus(w http.ResponseWriter, r *http.Request) {
	if err := h.st.DeleteStatus(r.Context(), userOf(r).ID); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// effectiveStatusPeriods checks the naming consent after the caller checks the rollout flag.
func (h *handler) effectiveStatusPeriods(r *http.Request, from, to string) ([]model.StatusPeriod, error) {
	return coach.StatusPeriods(r.Context(), h.st, userOf(r), from, to, h.statusPolicy())
}
