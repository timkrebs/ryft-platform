package main

import (
	"net/http"

	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/model"
)

// The api's side of the launch controls (D469; docs/API.md → Conventions → Launch controls): which route is on the
// narrow path, which maintenance scope pauses it, and which neither. internal/controls runs the checks.

// routeMux is where a group of routes registers (*http.ServeMux, or newMux's *controls.Mux, which remembers them).
type routeMux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// ownChainRoutes are the user routes outside the /v1/ chain's mux, on chains of their own (newMux): account
// deletion, the training import and the meal photo upload.
var ownChainRoutes = []string{"DELETE /v1/me", "POST /v1/train/import", "POST " + recognitionImagePath}

// notServedYet are routes the contract classifies that this server does not register yet (the coach notes
// export): classified now, so that serving them later cannot forget the narrow path.
var notServedYet = map[string]bool{"GET /v1/coach/notes": true}

var (
	narrow   = controls.NarrowPath
	plain    = controls.Plain
	training = controls.In(model.ScopeTraining)
)

// apiControls classifies every user route of the api, by its ServeMux pattern. Every DELETE is on the narrow path;
// besides them only GET /v1/me, the withdrawals, the Apple revocation, the exports and the reads the documented data
// export is built from, and App Attest are (docs/API.md → Account block → The narrow path). A new route goes here
// or TestEveryUserRouteIsClassified fails.
var apiControls = controls.Table{
	// The account, its settings and its consents.
	"GET /v1/config":                  controls.ConfigRead,
	"GET /v1/me":                      narrow, // the block screen shows the consent state (review SEC2)
	"PATCH /v1/me":                    plain,
	"DELETE /v1/me":                   narrow,
	"PATCH /v1/me/notifications":      plain,
	"POST /v1/me/consent":             plain,
	"DELETE /v1/me/consent":           narrow,
	"POST /v1/me/ai-consent":          narrow, // a granted choice is refused in the handler (postAIConsent)
	"POST /v1/me/apple-authorization": narrow,
	"POST /v1/me/invite":              plain,
	"GET /v1/me/sync":                 plain,
	"GET /v1/me/status":               narrow, // the data export reads it
	"PUT /v1/me/status":               plain,
	"DELETE /v1/me/status":            narrow,
	"GET /v1/me/plus/token":           plain,
	"POST /v1/me/plus/transactions":   plain,
	"POST /v1/feedback":               plain,
	"POST /v1/devices/{id}/push":      plain,
	"DELETE /v1/devices/{id}/push":    narrow,
	"GET /v1/model":                   plain,
	"GET /v1/age":                     narrow, // the data export reads history
	"POST /v1/recompute":              plain,
	// The exports.
	"GET " + nutritionDiaryExportPath: narrow,
	"GET " + hydrationExportPath:      narrow,
	"GET /v1/coach/decisions":         narrow,
	"GET /v1/coach/notes":             narrow,
	// App Attest: an install whose token expired gets a new one.
	"POST /v1/app-attest/challenge": narrow,
	"POST /v1/app-attest/keys":      narrow,
	"POST /v1/app-attest/token":     narrow,
	// Direct connections: connecting pauses with connections, ending one never.
	"GET /v1/me/connections":                     plain,
	"POST /v1/me/connections/{provider}/start":   controls.In(model.ScopeConnections),
	"POST /v1/me/connections/{provider}/confirm": controls.In(model.ScopeConnections),
	"DELETE /v1/me/connections/{provider}":       narrow,
	// Reads of the scores and the coach; the day routes and the workouts feed the data export (narrow, SEC2).
	"GET /v1/days":              narrow,
	"GET /v1/days/{day}":        narrow,
	"GET " + coachBriefPath:     plain,
	"GET /v1/sleep":             plain,
	"GET /v1/sleep/plan":        plain,
	"GET /v1/workouts":          narrow,
	"GET /v1/workouts/{id}":     plain,
	"GET /v1/trends":            plain,
	"GET /v1/insights":          plain,
	"GET /v1/behaviors":         plain,
	"PATCH /v1/behaviors":       plain,
	"POST /v1/behaviors":        plain,
	"DELETE /v1/behaviors/{id}": narrow,
	"GET /v1/behaviors/impact":  plain,
	"GET /v1/journal/{day}":     plain,
	"PUT /v1/journal/{day}":     plain,
	// Train: the writes pause with training, the DELETEs never; the import has its own scope. The session reads
	// feed the training export (narrow, SEC2).
	"GET /v1/exercises":               plain,
	"POST /v1/exercises":              training,
	"PATCH /v1/exercises/{id}":        training,
	"DELETE /v1/exercises/{id}":       narrow,
	"GET /v1/exercises/{id}/history":  plain,
	"GET /v1/plans":                   plain,
	"GET /v1/plans/today":             plain,
	"DELETE /v1/plans/enrollment":     narrow,
	"GET /v1/plans/{id}":              plain,
	"PUT /v1/plans/{id}":              training,
	"DELETE /v1/plans/{id}":           narrow,
	"POST /v1/plans/{id}/enroll":      training,
	"GET /v1/sessions":                narrow,
	"GET /v1/sessions/{id}":           narrow,
	"PUT /v1/sessions/{id}":           training,
	"DELETE /v1/sessions/{id}":        narrow,
	"POST /v1/sessions/{id}/complete": training,
	"POST /v1/train/import":           controls.In(model.ScopeImports),
	// Nutrition.
	"POST /v1/nutrition/foods/search":           plain,
	"POST /v1/nutrition/foods/barcode":          plain,
	"GET /v1/nutrition/foods/{id}":              plain,
	"GET /v1/nutrition/foods/{id}/portions":     plain,
	"PUT /v1/nutrition/foods/{id}/favorite":     plain,
	"DELETE /v1/nutrition/foods/{id}/favorite":  narrow,
	"POST /v1/nutrition/foods/custom":           plain,
	"POST /v1/nutrition/foods/submissions":      plain,
	"POST /v1/nutrition/meals":                  plain,
	"GET /v1/nutrition/meals":                   plain,
	"GET /v1/nutrition/meals/{id}":              plain,
	"PATCH /v1/nutrition/meals/{id}":            plain,
	"DELETE /v1/nutrition/meals/{id}":           narrow,
	"GET /v1/nutrition/daily":                   plain,
	"GET /v1/nutrition/summary":                 plain,
	"PUT /v1/nutrition/glucose":                 plain,
	"DELETE /v1/nutrition/glucose":              narrow,
	"GET /v1/nutrition/goals":                   plain,
	"PUT /v1/nutrition/goals":                   plain,
	"GET /v1/nutrition/n2r/profile":             plain,
	"PUT /v1/nutrition/n2r/profile":             plain,
	"DELETE /v1/nutrition/n2r/profile":          narrow,
	"GET /v1/nutrition/guidance/current":        plain,
	"POST " + recognitionImagePath:              plain,
	"GET " + recognitionDraftPath:               plain,
	"DELETE " + recognitionDraftPath:            narrow,
	"DELETE " + recognitionMemoryPath:           narrow,
	"POST " + recognitionDraftPath + "/confirm": plain,
	"GET /v1/users/goal-profile":                plain,
	"PUT /v1/users/goal-profile":                plain,
	"DELETE /v1/users/goal-profile":             narrow,
	"PUT /v1/coaching/feedback/{date}":          plain,
	"GET /v1/coaching/daily-briefing":           plain,
	// Private barcode links (D477): the link is a diary write like /foods/custom, the DELETE an erasure.
	"POST /v1/nutrition/foods/barcode/links":        plain,
	"DELETE /v1/nutrition/foods/barcode/links/{id}": narrow,
	// Hydration.
	"PUT /v1/hydration/tags/{id}":          plain,
	"POST /v1/hydration/tags/{id}/restore": plain,
	"GET /v1/hydration/tags/{id}":          plain,
	"GET /v1/hydration/tags":               plain,
	"DELETE /v1/hydration/tags/{id}":       narrow,
	"POST /v1/hydration/logs":              plain,
	"PATCH /v1/hydration/logs/{id}":        plain,
	"DELETE /v1/hydration/logs/{id}":       narrow,
	"GET /v1/hydration/changes":            plain,
	"GET /v1/hydration/daily":              plain,
	"GET /v1/hydration/summary":            plain,
	// Recovery: the range read feeds the data export (narrow, SEC2).
	"PUT /v1/recovery/checkins/{date}":    plain,
	"GET /v1/recovery/checkins/{date}":    plain,
	"DELETE /v1/recovery/checkins/{date}": narrow,
	"GET /v1/recovery/checkins":           narrow,
	"GET /v1/recovery/status":             plain,
	"PUT /v1/workouts/{id}/rpe":           plain,
	"DELETE /v1/workouts/{id}/rpe":        narrow,
	// Anything else under /v1/ is a 404 (a blocked account gets account_blocked first).
	"/v1/": plain,
}

// workerPauses is the pause state the api's tick steps read (D469): the launch controls' (newMux's) when it has one,
// else h.st's; nil (no store, no mux) pauses nothing.
func (h *handler) workerPauses() controls.Pauses {
	if h.launch != nil && h.launch.Pauses != nil {
		return h.launch.Pauses
	}
	if h.st != nil {
		return h.st.MaintenancePauses
	}
	return nil
}

// launchControls are the api's controls for newMux, on the user chains' patterns: h.st's pause state unless the
// options bring one, and the minimum builds from the options. remoteConfig and postAIConsent read them through
// h.launch.
func (h *handler) launchControls(o muxOptions, lookup func(*http.Request) string) *controls.Controls {
	pauses := o.pauses
	if pauses == nil && h.st != nil {
		pauses = h.st.MaintenancePauses
	}
	h.launch = &controls.Controls{Service: "api", Lookup: lookup, Table: apiControls, Pauses: pauses, Builds: o.builds, Log: o.log}
	return h.launch
}
