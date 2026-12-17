package main

import (
	"bytes"
	"context"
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
		h.ageReadFailed(ctx, w, ageReadFlag, err)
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
		h.ageReadFailed(ctx, w, ageReadLocation, err)
		return
	}
	end := ryftage.CivilDate(now.In(loc)).AddDate(0, 0, -1)
	if !model.RyftAgeAdult(end.Year(), *user.BirthYear) {
		ageUnavailable(w)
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
		h.ageReadFailed(ctx, w, ageReadSnapshot, err)
		return
	}
	snapshot.Profile.WeightKG = ageWeight(snapshot.Manual, snapshot.HealthKit)
	headline, save, err := ageResponse(user, snapshot, end, now)
	if err != nil {
		h.ageReadFailed(ctx, w, ageReadCompute, err)
		return
	}
	save.NamesAge, save.End, save.Prune = names, end, snapshot.Prune
	// Every answer with a health value goes through the save, also when no week is due: under lockApply it rechecks
	// the grant, the adult rule and the profile (a withdrawal or a correction may have committed during the read) and
	// returns the committed history (Codex round 1, #293). The save outlives a client that hangs up and ends after
	// the budget, so a disconnect is not a failed write. It holds the response: a slow database delays it by up to the
	// budget (inside it: a 500 ms lock wait, and when that is lost a pause under 500 ms and one more lock wait), and
	// a save that runs out of budget is an ERROR line (reason timeout), not a cancel.
	sctx, cancel := httpx.Detach(ctx, h.ageBudget())
	committed, err := h.st.SaveRyftAgeWeeks(sctx, save)
	cancel()
	if err != nil {
		h.ageSaveFailed(ctx, w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ageWithCommittedHistory(headline, committed, snapshot, end))
}

func ageWithCommittedHistory(headline model.RyftAge, committed []store.AgeWeekRow, snapshot store.AgeSnapshot, end time.Time) model.RyftAge {
	headline.History = make([]model.RyftAgeWeek, 0, len(committed))
	for _, row := range committed {
		headline.History = append(headline.History, ryftage.RoundedWeek(row.RyftAgeWeek))
	}
	if headline.Locked == nil || headline.Locked.Reason != "not_enough_data" || len(headline.History) == 0 {
		return headline
	}
	last := ryftage.ClosedWeek(end)
	week := headline.History[0]
	// Held while the newest closed week's window or yesterday's holds an unrescored day: ageResponse deferred the live
	// age, and the stored week is the newest answer computed from rescored rows.
	if week.WeekEnd != last.Format(time.DateOnly) || (snapshot.WindowRescored(last) && snapshot.WindowRescored(end)) {
		return headline
	}
	// The committed week supplies the age. History contains its window dates.
	// Live window counts, trend and what-if options are unavailable while held.
	return model.RyftAge{
		Status: week.Status, Age: &week.Age, ChronologicalAge: &week.ChronologicalAge, Delta: &week.Delta,
		Interval: week.Interval, Confidence: &week.Confidence, FloorApplied: week.FloorApplied,
		Components: week.Components, Options: []model.RyftAgeOption{}, History: headline.History, ModelVersion: &week.ModelVersion,
	}
}

// ageSaveFailed answers a save that did not commit, without a health value: the consent response for a changed
// grant, `unavailable` for a birth year that now fails the adult rule, else 503 with a fixed text (busy, a birth
// year or profile that changed during the read, a timeout: the next read computes it again). One line with a closed
// reason, never the error.
//
// The 503s of a race the save lost by design are marked expected, so Sentry files no event for them: busy (another
// writer kept the account's apply lock through both lock waits, as a history sync does; 2026-12-17) and a birth
// year or profile that a PATCH changed between the read and the save. Each is a WARN line, and the next read answers.
// A timeout (the save's own budget ran out: a slow database), an error and a cancel stay unexpected.
func (h *handler) ageSaveFailed(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	reason, level := ageWriteFailure(err)
	h.log.Log(ctx, level, "ryft age weeks not saved", "reason", reason)
	switch {
	case errors.Is(err, store.ErrAgeConsentChanged):
		ageConsentRequired(w, r)
	case errors.Is(err, store.ErrAgeNotAdult):
		ageUnavailable(w)
	default:
		if ageRaceLost(err) {
			httpx.MarkExpectedUnavailable(r)
		}
		w.Header().Set("Retry-After", "5")
		httpx.WriteError(w, http.StatusServiceUnavailable, "RYFT Age is temporarily unavailable")
	}
}

// ageRaceLost reports the save failures that are a concurrent writer winning, not a fault in the route.
func ageRaceLost(err error) bool {
	return errors.Is(err, store.ErrAgeBusy) || errors.Is(err, store.ErrAgeBirthYearChanged) ||
		errors.Is(err, store.ErrAgeProfileChanged)
}

func ageUnavailable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"status":"unavailable"}`)
}

func (h *handler) ageBudget() time.Duration {
	if h.ageSaveBudget > 0 {
		return h.ageSaveBudget
	}
	return ageSaveBudget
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

// ageSaveBudget is what saving the due weeks gets, on a context of its own.
const ageSaveBudget = 3 * time.Second

// The closed reasons of the line a failed read logs (docs/OBSERVABILITY.md); "canceled" stands for any of them when
// the request's own context ended it.
const (
	ageReadFlag     = "flag"
	ageReadLocation = "location"
	ageReadSnapshot = "snapshot"
	ageReadCompute  = "compute"
	ageCanceled     = "canceled"
)

// isCanceled reports a context error: the client left, or a deadline ended the statement. Neither is a fault in the
// route.
func isCanceled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// ageReadFailed answers 503 with a fixed text and logs one line with a closed reason: never the error, which can
// carry a value (D336).
func (h *handler) ageReadFailed(ctx context.Context, w http.ResponseWriter, reason string, err error) {
	level := slog.LevelError
	if isCanceled(err) {
		reason, level = ageCanceled, slog.LevelWarn
	}
	h.log.Log(ctx, level, "ryft age unavailable", "reason", reason)
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "RYFT Age is temporarily unavailable")
}

// ageWriteFailure maps a failed save to its closed reason and log level. "error" and "timeout" are ERROR: the save's
// own budget ran out, which is a slow database and must reach ryft_errors. A context.Canceled (the server stopped;
// the save no longer follows the client) stays "canceled" at WARN.
func ageWriteFailure(err error) (string, slog.Level) {
	switch {
	case errors.Is(err, store.ErrAgeBusy):
		return "busy", slog.LevelWarn
	case errors.Is(err, store.ErrAgeConsentChanged):
		return "consent_changed", slog.LevelWarn
	case errors.Is(err, store.ErrAgeNotAdult):
		return "not_adult", slog.LevelWarn
	case errors.Is(err, store.ErrAgeBirthYearChanged):
		return "birth_year_changed", slog.LevelWarn
	case errors.Is(err, store.ErrAgeProfileChanged):
		return "profile_changed", slog.LevelWarn
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", slog.LevelError
	case errors.Is(err, context.Canceled):
		return ageCanceled, slog.LevelWarn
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
		User: user.ID, Grant: user.Consent, BirthYear: snapshot.Profile.BirthYear, Basis: snapshot.Basis,
		KeepFrom: last.AddDate(0, 0, -7*(ryftage.HistoryWeeks-1)).Format(time.DateOnly), Through: last.Format(time.DateOnly),
		ReadAt: now.UTC().Truncate(time.Microsecond), // each row's computed_at (ryftage.Week)
	}
	// The marker a check-in delete left (users.age_rebuild_from) is cleared by this save only when it rebuilt what the
	// delete erased. An unstored week whose window holds a day row an older model scored was evaluated on inputs that
	// read as missing: it may come back with no age and is not written, and once the rescore fixes those days the range
	// would end at the oldest stored row again. The marker then stays at its date until a read sees the window of
	// every unstored week rescored (RFT-186).
	waitsForRescore := false
	stored := make(map[string]store.AgeWeekRow, len(snapshot.Weeks))
	for _, row := range snapshot.Weeks {
		stored[row.WeekEnd] = row
	}
	// The live age needs yesterday's window rescored too: while a day row of an older model sits in it (a rescore that
	// runs oldest first leaves the newest days for last) nothing is derived from the mixed rows. The headline then
	// defers to a stored week (ageWithCommittedHistory) or stays locked without a window.
	headline := ryftage.Locked("not_enough_data", nil)
	if snapshot.WindowRescored(end) {
		headline = snapshot.Evaluate(user.ID, end, scoring.ModelVersion, true)
	}
	for week := last; !week.Before(snapshot.Oldest); week = week.AddDate(0, 0, -7) {
		key := week.Format(time.DateOnly)
		old, found := stored[key]
		if !model.RyftAgeAdult(week.Year(), snapshot.Profile.BirthYear) {
			if found {
				save.Delete = append(save.Delete, key)
			}
			continue
		}
		// One rule, checked before anything is computed: a week waits while its window holds a day row an older model
		// scored (D339). Its inputs read as missing, so a rewrite would be wrong, a lock would delete a week the rescore
		// will make right, and a first-time week would be saved from mixed rows. A stored week is served as stored, an
		// unstored one is neither computed nor saved; the rescore job (docs/OPERATIONS.md → Rescoring) ends the wait.
		if !snapshot.WindowRescored(week) {
			if found {
				headline.History = append(headline.History, ryftage.RoundedWeek(old.RyftAgeWeek))
			} else {
				waitsForRescore = true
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
	save.ClearRebuild = snapshot.Rebuild && !waitsForRescore
	return ryftage.Rounded(headline), save, nil
}
