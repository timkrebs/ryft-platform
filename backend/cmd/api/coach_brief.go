package main

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const coachBriefPath = "/v1/coach/brief"

func (h *handler) coachBrief(w http.ResponseWriter, r *http.Request) {
	day, explicit := coachBriefDay(r.URL.RawQuery)
	if explicit {
		d, err := time.Parse(dayLayout, day)
		if err != nil || d.Format(dayLayout) != day {
			httpx.WriteError(w, http.StatusBadRequest, "day must be YYYY-MM-DD")
			return
		}
	}
	now := h.coachingNow()
	loc, err := h.location(r)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	today := todayIn(now, loc)
	todayKey := today.Format(dayLayout)
	if explicit && (day < today.AddDate(0, 0, -13).Format(dayLayout) || day > todayKey) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "day is outside the brief window")
		return
	}
	u := userOf(r)
	all, err := h.st.Flags(r.Context())
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	if !flags.Enabled(all, model.FlagTodayRecommendation, u.ID) {
		httpx.NotFound(w, r)
		return
	}
	if !coach.BriefGrantValid(u.Consent, h.beta.PrivacyPolicyVersion) {
		h.healthConsentRequired(w, r)
		return
	}
	if !explicit {
		day = todayKey
	}
	result, err := h.coach().Day(r.Context(), u, all, day, explicit)
	if err != nil {
		h.coachBriefError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result.Brief)
}

func (h *handler) coachBriefError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrConsentRequired) {
		h.healthConsentRequired(w, r)
		return
	}
	coachBriefUnavailable(w, r, err)
}

// Keep a malformed day visible to validation even when the query decoder would
// otherwise drop the parameter. Other parameters have no bearing on the brief.
func coachBriefDay(raw string) (string, bool) { return coachDateParam(raw, "day") }

func coachDateParam(raw, param string) (string, bool) {
	for field := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(field, "=")
		name, err := url.QueryUnescape(key)
		if err == nil && name == param {
			day, err := url.QueryUnescape(value)
			if err != nil {
				return "", true
			}
			return day, true
		}
	}
	return "", false
}

// coachBriefUnavailable answers a failed stored read with 503 and logs the failure's class (request id from the
// context). The error's text is never logged: a Postgres message can quote the stored value it rejected (a 22P02
// on a cast names the text), and the brief reads health values and free text (D361). The line carries the
// operation and one value from a closed set: the SQLSTATE of a database error, else timeout, canceled or other.
func coachBriefUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	slog.Default().ErrorContext(r.Context(), "coach brief read failed", "op", "coach_brief_read", coach.ErrorAttribute(err))
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "coach brief temporarily unavailable")
}

func (h *handler) coach() coach.Coach {
	return coach.Coach{St: h.st, Policy: coach.Policy{
		Version: h.beta.PrivacyPolicyVersion, Pilot: h.st.PilotPolicy, NamesStatus: h.statusPolicy(), NamesLog: h.st.CoachDecisionNames,
	}, Now: h.coachingNow}
}

func (h *handler) coachDecisions(w http.ResponseWriter, r *http.Request) {
	loc, err := h.location(r)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	for _, key := range []string{"from", "to"} {
		value, present := coachDateParam(r.URL.RawQuery, key)
		if present {
			date, err := time.Parse(dayLayout, value)
			if err != nil || date.Year() < 1 {
				writeRangeError(w, r, errBadDate)
				return
			}
		}
	}
	from, to, err := dateRangeAt(r, h.coachingNow().In(loc))
	if err != nil {
		writeRangeError(w, r, err)
		return
	}
	first, _ := time.Parse(dayLayout, from)
	last, _ := time.Parse(dayLayout, to)
	if last.Sub(first) > store.CoachHistoryDays*24*time.Hour {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "range exceeds 400 days")
		return
	}
	out, err := h.st.CoachDecisions(r.Context(), userOf(r).ID, from, to)
	if err != nil {
		coachBriefUnavailable(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
