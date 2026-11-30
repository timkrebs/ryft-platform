package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func (h *handler) getAge(w http.ResponseWriter, r *http.Request) {
	h.getAgeAt(w, r, time.Now())
}

func (h *handler) getAgeAt(w http.ResponseWriter, r *http.Request, now time.Time) {
	// Auth, App Attest and beta access have already run (D336).
	ctx, user := r.Context(), userOf(r)
	on, err := h.st.RyftAgeEnabled(ctx, user.ID)
	if err != nil {
		ageReadFailed(w)
		return
	}
	if !on {
		httpx.NotFound(w, r)
		return
	}
	if user.BirthYear == nil {
		httpx.WriteJSON(w, http.StatusOK, ryftage.Locked("birth_year_missing", nil))
		return
	}
	loc, err := h.location(r)
	if err != nil {
		ageReadFailed(w)
		return
	}
	end := ryftage.CivilDate(now.In(loc)).AddDate(0, 0, -1)
	if !model.RyftAgeAdult(end.Year(), *user.BirthYear) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"unavailable"}`)
		return
	}
	names := h.agePolicy()
	if user.Consent == nil || !names(user.Consent.PolicyVersion) {
		ageConsentRequired(w, r)
		return
	}
	snapshot, err := h.st.ReadRyftAge(ctx, store.AgeRead{
		User: user.ID, BirthYear: *user.BirthYear, End: end, Location: loc,
		NamesAge: names, NamesProfileBody: h.profilePolicy(),
		HasZoneModel: func(version string) bool { return scoring.ModelAtLeast(version, ryftage.FirstZoneModel) },
	})
	if err != nil {
		if errors.Is(err, store.ErrAgeConsentChanged) {
			ageConsentRequired(w, r)
			return
		}
		ageReadFailed(w)
		return
	}
	snapshot.Profile.WeightKG = ageWeight(snapshot.Manual, snapshot.HealthKit)
	headline, save, err := ageResponse(user, snapshot, end, now)
	if err != nil {
		ageReadFailed(w)
		return
	}
	if snapshot.Prune || len(save.Weeks) > 0 || len(save.Delete) > 0 {
		save.NamesAge = names
		if err := h.st.SaveRyftAgeWeeks(ctx, save); err != nil {
			reason, level := ageWriteFailure(err)
			h.log.Log(ctx, level, "ryft age weeks not saved", "reason", reason)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, headline)
}

func ageWeight(manual, healthKit store.AgeWeight) *float64 {
	reading := func(w store.AgeWeight) *scoring.WeighIn {
		if w.KG == nil || w.At.IsZero() {
			return nil
		}
		return &scoring.WeighIn{KG: *w.KG, MeasuredAt: w.At}
	}
	if chosen := scoring.CurrentWeighIn(reading(manual), reading(healthKit)); chosen != nil {
		return &chosen.KG
	}
	return nil
}

func ageConsentRequired(w http.ResponseWriter, r *http.Request) {
	gate.Apply(w, r, config.ModeOn, true, model.CodeConsentRequired,
		"consent to a privacy policy that covers RYFT Age is required", "api")
}

func ageReadFailed(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "RYFT Age is temporarily unavailable")
}

func ageWriteFailure(err error) (string, slog.Level) {
	switch {
	case errors.Is(err, store.ErrAgeBusy):
		return "busy", slog.LevelWarn
	case errors.Is(err, store.ErrAgeConsentChanged):
		return "consent_changed", slog.LevelWarn
	case errors.Is(err, store.ErrAgeBirthYearChanged):
		return "birth_year_changed", slog.LevelWarn
	default:
		return "error", slog.LevelError
	}
}

// fitnessCurrent reports whether a stored week's VO₂max component equals the one the current profile gives its window.
func fitnessCurrent(stored []model.RyftAgeComponent, in ryftage.Inputs, week time.Time) bool {
	i := slices.IndexFunc(stored, func(c model.RyftAgeComponent) bool { return c.Input == "vo2max" })
	return i >= 0 && ryftage.SameFitness(stored[i], in.Fitness(week))
}

func ageResponse(user model.User, snapshot store.AgeSnapshot, end, now time.Time) (model.RyftAge, store.AgeWrite, error) {
	last := ryftage.ClosedWeek(end)
	save := store.AgeWrite{
		User: user.ID, Grant: user.Consent, BirthYear: snapshot.Profile.BirthYear,
		KeepFrom: last.AddDate(0, 0, -7*(ryftage.HistoryWeeks-1)).Format(time.DateOnly),
	}
	stored := make(map[string]store.AgeWeekRow, len(snapshot.Weeks))
	for _, row := range snapshot.Weeks {
		stored[row.WeekEnd] = row
	}
	headline := snapshot.Evaluate(user.ID, end, scoring.ModelVersion, true)
	for week := last; !week.Before(snapshot.Oldest); week = week.AddDate(0, 0, -7) {
		key := week.Format(time.DateOnly)
		old, found := stored[key]
		if !model.RyftAgeAdult(week.Year(), snapshot.Profile.BirthYear) {
			if found {
				save.Delete = append(save.Delete, key)
			}
			continue
		}
		digest, err := snapshot.Digest(week)
		if err != nil {
			return model.RyftAge{}, store.AgeWrite{}, err
		}
		// Due: no row, another model, other day inputs, or a fitness component that the current profile now gives
		// another value (a HealthKit weight or sync.fitness_types that changed without a PATCH; the digest holds no
		// profile field, D336).
		if found && old.ModelVersion == scoring.ModelVersion && bytes.Equal(old.Digest, digest[:]) &&
			fitnessCurrent(old.Components, snapshot.Inputs, week) {
			headline.History = append(headline.History, ryftage.RoundedWeek(old.RyftAgeWeek))
			continue
		}
		result := headline
		if !week.Equal(end) {
			result = snapshot.Evaluate(user.ID, week, scoring.ModelVersion, false)
		}
		if result.Age == nil {
			if found {
				save.Delete = append(save.Delete, key)
			}
			continue
		}
		row := ryftage.Week(result, now)
		headline.History = append(headline.History, ryftage.RoundedWeek(row))
		save.Weeks = append(save.Weeks, store.AgeWeekRow{RyftAgeWeek: row, Digest: digest[:]})
	}
	return ryftage.Rounded(headline), save, nil
}
