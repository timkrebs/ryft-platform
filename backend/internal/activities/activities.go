package activities

import (
	"math"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // the same IANA database on every host, so Days and the timezone check are hermetic
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The limits of §4 (design 2026-12-31-activities-contract).
const (
	maxDuration     = 24 * time.Hour
	maxFutureSkew   = 5 * time.Minute
	maxBackdate     = 400 * 24 * time.Hour
	maxPauses       = 200
	maxDistanceM    = 1_000_000
	maxNoteRunes    = 500
	paceMinDistance = 100

	// MaxUnknownTombstones bounds the tombstones for ids the account never stored; the store evicts the oldest (P2).
	MaxUnknownTombstones = 1000
)

// The answers an Outcome carries (no net/http in a pure package).
const (
	statusOK                  = 200
	statusCreated             = 201
	statusNoContent           = 204
	statusNotFound            = 404
	statusConflict            = 409
	statusGone                = 410
	statusUnprocessableEntity = 422
)

// The codes an Outcome carries. They are not model.Code* constants yet: model's codes must be sent and listed in
// docs/API.md → Errors, and nothing serves activities before P2 (D480), which moves them.
const (
	CodeConflict = "activity_conflict"
	CodeDeleted  = "activity_deleted"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// FieldError is one §4 failure: the JSON field and a human-readable message.
type FieldError struct{ Field, Message string }

// Outcome is what a write decides. Activity is the answer body's activity: the stored or new row for 200/201,
// `current` for 409 (nil when nothing is stored), the tombstone to store for a DELETE that writes, nil otherwise.
// Write says whether the store changes. Code is "" or activity_conflict | activity_deleted; a 422 from the
// update-only rules has Code "" and Field set.
type Outcome struct {
	Status   int
	Code     string
	Field    string
	Activity *model.Activity
	Write    bool
}

// ValidatePut applies §4 (not the update-only rules). nil = valid. At most one error per field, in body order.
func ValidatePut(p model.ActivityPut, now time.Time) []FieldError {
	var errs []FieldError
	add := func(field, msg string) { errs = append(errs, FieldError{Field: field, Message: msg}) }

	if p.BaseRevision == nil || *p.BaseRevision < 0 {
		add("base_revision", "base_revision is required and must be 0 or more")
	}
	if !namePattern.MatchString(p.Sport) {
		add("sport", "sport must match ^[a-z][a-z0-9_]{0,31}$")
	}
	if p.Variant != nil && !namePattern.MatchString(*p.Variant) {
		add("variant", "variant must be null or match ^[a-z][a-z0-9_]{0,31}$")
	}
	if !validInput(p.Input) {
		add("input", "input must be manual, timer or gps")
	}
	if p.Format != nil && *p.Format != model.ActivityFormatIntervals {
		add("format", "format must be null or intervals")
	}

	switch {
	case p.Start.Nanosecond() != 0:
		add("start", "start is in whole seconds")
	case p.Start.Before(now.Add(-maxBackdate)):
		add("start", "start must be within the last 400 days")
	}
	window := p.Start.Before(p.End)
	switch {
	case p.End.Nanosecond() != 0:
		add("end", "end is in whole seconds")
	case !window:
		add("end", "end must be after start")
	case p.End.Sub(p.Start) > maxDuration:
		add("end", "an activity lasts at most 24 h")
	case p.End.After(now.Add(maxFutureSkew)):
		add("end", "end must not be in the future")
	}
	if _, err := loadZone(p.Timezone); err != nil {
		add("timezone", "timezone must be an IANA zone")
	}

	elapsed := elapsedSec(p.Start, p.End)
	activeOK := p.ActiveSec >= 1 && (!window || p.ActiveSec <= elapsed)
	if !activeOK {
		add("active_sec", "active_sec must be at least 1 and at most end − start")
	}
	if p.Pauses != nil {
		if msg := checkPauses(p.Pauses, p.Start, p.End); msg != "" {
			add("pauses", msg)
		} else if window && activeOK && !withinSecond(p.ActiveSec, p.End.Sub(p.Start)-pausedTotal(p.Pauses)) {
			if len(p.Pauses) == 0 {
				add("active_sec", "with no pauses, active_sec must equal end − start")
			} else {
				add("pauses", "active_sec must equal end − start minus the pauses")
			}
		}
	}

	if (p.DistanceM == nil) != (p.DistanceSource == nil) {
		add("distance_m", "distance_m and distance_source are both set or both null")
	} else if p.DistanceM != nil && !(*p.DistanceM > 0 && *p.DistanceM <= maxDistanceM) {
		add("distance_m", "distance_m must be above 0 and at most 1 000 000")
	}
	if p.DistanceSource != nil && !sourceFits(*p.DistanceSource, p.Input) {
		add("distance_source", "distance_source entered goes with input manual or timer, gps and gps_partial with input gps")
	}
	if p.RPE != nil && !validRPE(*p.RPE) {
		add("rpe", "rpe must be null or 1–10 in steps of 0.5")
	}
	if p.Note != nil {
		if n := utf8.RuneCountInString(*p.Note); n < 1 || n > maxNoteRunes || !utf8.ValidString(*p.Note) || strings.ContainsRune(*p.Note, 0) {
			add("note", "note must be null or 1–500 characters without NUL (send null for no note)")
		}
	}
	// Zero is a missing or null timestamp: refused here, so P2 never reads it as predating the consent.
	switch {
	case p.ClientCreatedAt.IsZero():
		add("client_created_at", "client_created_at is required")
	case p.ClientCreatedAt.After(now.Add(maxFutureSkew)):
		add("client_created_at", "client_created_at must not be in the future")
	}
	switch {
	case p.ClientUpdatedAt.IsZero():
		add("client_updated_at", "client_updated_at is required")
	case p.ClientUpdatedAt.After(now.Add(maxFutureSkew)):
		add("client_updated_at", "client_updated_at must not be in the future")
	case p.ClientUpdatedAt.Before(p.ClientCreatedAt):
		add("client_updated_at", "client_updated_at must not be before client_created_at")
	}
	return errs
}

// Allowed is §2.1's flag rule for a write: manual → activities.manual; timer → activities.recording;
// gps → activities.recording ∧ activities.gps.<sport> (only walking, running). Absent key = off.
func Allowed(input, sport string, flags map[string]bool) bool {
	switch input {
	case model.ActivityInputManual:
		return flags[model.FlagActivitiesManual]
	case model.ActivityInputTimer:
		return flags[model.FlagActivitiesRecording]
	case model.ActivityInputGPS:
		var key string
		switch sport {
		case "walking":
			key = model.FlagActivitiesGPSWalking
		case "running":
			key = model.FlagActivitiesGPSRunning
		default:
			return false
		}
		return flags[model.FlagActivitiesRecording] && flags[key]
	}
	return false
}

// AvgPace is §6: active_sec / (distance_m / 1000), rounded to 0.1 s, or nil. Only for distance_source entered or
// gps with at least 100 m; never for gps_partial.
func AvgPace(distanceM *float64, source *string, activeSec int) *float64 {
	if distanceM == nil || source == nil || activeSec <= 0 || !(*distanceM >= paceMinDistance) {
		return nil
	}
	if *source != model.ActivityDistanceEntered && *source != model.ActivityDistanceGPS {
		return nil
	}
	pace := math.Round(float64(activeSec)*10000 / *distanceM) / 10
	return &pace
}

// Materialize builds the read of a live row from a valid put (server-derived fields: elapsed_sec, days,
// avg_pace_sec_per_km; scoring {state: stored}; link {state: none}). Times are returned in UTC.
func Materialize(id uuid.UUID, p model.ActivityPut, revision int, createdAt, updatedAt time.Time) (model.Activity, error) {
	days, err := Days(p.Start, p.End, p.Timezone, p.Pauses, p.ActiveSec)
	if err != nil {
		return model.Activity{}, err
	}
	var pauses []model.ActivityPause
	if p.Pauses != nil {
		pauses = make([]model.ActivityPause, len(p.Pauses))
		for i, x := range p.Pauses {
			pauses[i] = model.ActivityPause{Start: x.Start.UTC(), End: x.End.UTC()}
		}
	}
	return model.Activity{
		ID:              id,
		Revision:        revision,
		Sport:           ptr(p.Sport),
		Variant:         clone(p.Variant),
		Input:           ptr(p.Input),
		Format:          clone(p.Format),
		Start:           ptr(p.Start.UTC()),
		End:             ptr(p.End.UTC()),
		Timezone:        ptr(p.Timezone),
		ActiveSec:       ptr(p.ActiveSec),
		ElapsedSec:      ptr(elapsedSec(p.Start, p.End)),
		Pauses:          pauses,
		DistanceM:       clone(p.DistanceM),
		DistanceSource:  clone(p.DistanceSource),
		AvgPaceSecPerKm: AvgPace(p.DistanceM, p.DistanceSource, p.ActiveSec),
		RPE:             clone(p.RPE),
		Note:            clone(p.Note),
		Days:            days,
		ClientCreatedAt: ptr(p.ClientCreatedAt.UTC()),
		ClientUpdatedAt: ptr(p.ClientUpdatedAt.UTC()),
		CreatedAt:       ptr(createdAt.UTC()),
		UpdatedAt:       ptr(updatedAt.UTC()),
		Scoring:         &model.ActivityScoring{State: model.ActivityScoringStored},
		Link:            &model.ActivityLink{State: model.ActivityLinkNone},
	}, nil
}

// SameContent is §1's content equality between a stored live row and a put: every client field but
// base_revision, timestamps to the second, numbers exactly, pauses element-wise (null and [] differ).
// A tombstone never has the same content.
func SameContent(stored model.Activity, p model.ActivityPut) bool {
	if stored.DeletedAt != nil {
		return false
	}
	return eqVal(stored.Sport, p.Sport) && eqPtr(stored.Variant, p.Variant) && eqVal(stored.Input, p.Input) &&
		eqPtr(stored.Format, p.Format) && eqTime(stored.Start, p.Start) && eqTime(stored.End, p.End) &&
		eqVal(stored.Timezone, p.Timezone) && eqVal(stored.ActiveSec, p.ActiveSec) && samePauses(stored.Pauses, p.Pauses) &&
		eqPtr(stored.DistanceM, p.DistanceM) && eqPtr(stored.DistanceSource, p.DistanceSource) &&
		eqPtr(stored.RPE, p.RPE) && eqPtr(stored.Note, p.Note) &&
		eqTime(stored.ClientCreatedAt, p.ClientCreatedAt) && eqTime(stored.ClientUpdatedAt, p.ClientUpdatedAt)
}

// DecidePut is §1's table plus the update-only rules. stored may be a tombstone (DeletedAt set) or nil.
// It assumes ValidatePut passed and the consent and flags were checked. The consent backstop (PredatesConsent)
// applies only to an Outcome that writes: the caller decides first, and refuses with 409
// activity_predates_consent only when Write is true, so a same-content retry stays 200 (design §1, §2.3).
func DecidePut(stored *model.Activity, id uuid.UUID, p model.ActivityPut, now time.Time) Outcome {
	if p.BaseRevision == nil || *p.BaseRevision < 0 {
		return Outcome{Status: statusUnprocessableEntity, Field: "base_revision"}
	}
	base := *p.BaseRevision
	switch {
	case stored == nil && base == 0:
		return materialized(id, p, 1, now, now, statusCreated)
	case stored == nil:
		return conflict(nil)
	case stored.DeletedAt != nil:
		return Outcome{Status: statusGone, Code: CodeDeleted}
	}
	r := stored.Revision
	same := SameContent(*stored, p)
	switch {
	case same && (base == 0 || base == r || base == r-1):
		return Outcome{Status: statusOK, Activity: copyOf(stored)}
	case base != r:
		return conflict(stored)
	}
	// An update: the immutable fields first.
	if !eqVal(stored.Input, p.Input) {
		return Outcome{Status: statusUnprocessableEntity, Field: "input"}
	}
	// A gps row's distance pair is set once at create: no change, also not from null to a value.
	if (eqVal(stored.Input, model.ActivityInputGPS) || measured(stored.DistanceSource)) &&
		(!eqPtr(stored.DistanceM, p.DistanceM) || !eqPtr(stored.DistanceSource, p.DistanceSource)) {
		return Outcome{Status: statusUnprocessableEntity, Field: "distance_m"}
	}
	created := now
	if stored.CreatedAt != nil {
		created = *stored.CreatedAt
	}
	return materialized(id, p, r+1, created, now, statusOK)
}

// DecideDelete is §1's delete table. A delete that writes carries the tombstone to store in Activity. An unknown
// id always gets a tombstone (rev 1), so a later PUT answers 410; the store keeps at most MaxUnknownTombstones
// of them per account by evicting the oldest (P2), never by skipping the write.
func DecideDelete(stored *model.Activity, id uuid.UUID, revision int, now time.Time) Outcome {
	switch {
	case revision < 1:
		return Outcome{Status: statusUnprocessableEntity, Field: "revision"}
	case stored == nil:
		return Outcome{Status: statusNoContent, Activity: tombstone(id, 1, now), Write: true}
	case stored.DeletedAt != nil:
		return Outcome{Status: statusNoContent}
	case stored.Revision != revision:
		return conflict(stored)
	}
	return Outcome{Status: statusNoContent, Activity: tombstone(id, stored.Revision+1, now), Write: true}
}

// PredatesConsent is design §2.3's server backstop: a create (base_revision 0) whose client_created_at, or any
// PUT whose client_updated_at, lies before the granted_at of the consent in force is refused
// (409 activity_predates_consent), so old local rows and writes refused during a withdrawal are never replayed.
// It applies only when DecidePut's Outcome writes; a same-content retry of a stored row stays 200.
func PredatesConsent(p model.ActivityPut, grantedAt time.Time) bool {
	create := p.BaseRevision != nil && *p.BaseRevision == 0
	return create && p.ClientCreatedAt.Before(grantedAt) || p.ClientUpdatedAt.Before(grantedAt)
}

// DecideGet is the answer of a read of one id: nothing stored (or another account's) → 404 without a code;
// a tombstone → 410 activity_deleted; a live row → 200.
func DecideGet(stored *model.Activity) (status int, code string) {
	switch {
	case stored == nil:
		return statusNotFound, ""
	case stored.DeletedAt != nil:
		return statusGone, CodeDeleted
	}
	return statusOK, ""
}

func materialized(id uuid.UUID, p model.ActivityPut, revision int, created, updated time.Time, status int) Outcome {
	a, err := Materialize(id, p, revision, created, updated)
	if err != nil { // ValidatePut refuses such a zone first
		return Outcome{Status: statusUnprocessableEntity, Field: "timezone"}
	}
	return Outcome{Status: status, Activity: &a, Write: true}
}

func conflict(stored *model.Activity) Outcome {
	return Outcome{Status: statusConflict, Code: CodeConflict, Activity: copyOf(stored)}
}

func tombstone(id uuid.UUID, revision int, now time.Time) *model.Activity {
	return &model.Activity{ID: id, Revision: revision, DeletedAt: ptr(now.UTC())}
}

func copyOf(a *model.Activity) *model.Activity {
	if a == nil {
		return nil
	}
	c := *a
	return &c
}

func measured(source *string) bool {
	return source != nil && (*source == model.ActivityDistanceGPS || *source == model.ActivityDistanceGPSPartial)
}

func validInput(s string) bool {
	return s == model.ActivityInputManual || s == model.ActivityInputTimer || s == model.ActivityInputGPS
}

func sourceFits(source, input string) bool {
	switch source {
	case model.ActivityDistanceEntered:
		return input == model.ActivityInputManual || input == model.ActivityInputTimer
	case model.ActivityDistanceGPS, model.ActivityDistanceGPSPartial:
		return input == model.ActivityInputGPS
	}
	return false
}

func validRPE(r float64) bool {
	return r >= 1 && r <= 10 && r*2 == math.Trunc(r*2)
}

// checkPauses is §4's pause rule but the sum; "" = fine.
func checkPauses(pauses []model.ActivityPause, start, end time.Time) string {
	if len(pauses) > maxPauses {
		return "at most 200 pauses"
	}
	for i, x := range pauses {
		switch {
		case x.Start.Nanosecond() != 0 || x.End.Nanosecond() != 0:
			return "pause bounds are in whole seconds"
		case !x.Start.Before(x.End):
			return "each pause ends after it starts"
		case x.Start.Before(start) || x.End.After(end):
			return "each pause lies inside start and end"
		case i > 0 && x.Start.Before(pauses[i-1].End):
			return "pauses are sorted and do not overlap"
		}
	}
	return ""
}

func pausedTotal(pauses []model.ActivityPause) time.Duration {
	var d time.Duration
	for _, x := range pauses {
		d += x.End.Sub(x.Start)
	}
	return d
}

// withinSecond reports whether activeSec is d to ±1 s.
func withinSecond(activeSec int, d time.Duration) bool {
	diff := time.Duration(activeSec)*time.Second - d
	return diff >= -time.Second && diff <= time.Second
}

// elapsedSec is end − start in whole seconds (0 for an empty or inverted window).
func elapsedSec(start, end time.Time) int {
	if !start.Before(end) {
		return 0
	}
	return int(end.Sub(start) / time.Second)
}

func ptr[T any](v T) *T { return &v }

func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func eqVal[T comparable](a *T, b T) bool { return a != nil && *a == b }

func eqPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func eqTime(a *time.Time, b time.Time) bool {
	return a != nil && a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

func samePauses(a, b []model.ActivityPause) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !eqTime(&a[i].Start, b[i].Start) || !eqTime(&a[i].End, b[i].End) {
			return false
		}
	}
	return true
}
