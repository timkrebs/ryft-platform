package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/localday"
	"github.com/timkrebs/ryft/internal/model"
)

// Message is one alert before it becomes a payload.
type Message struct {
	Category  string
	Day       string
	Lang      string // catalog language ("en" or "de"), empty defaults to English
	TitleKey  string
	TitleArgs []string
	BodyKey   string
	BodyArgs  []string
	URL       string // universal link the notification opens; empty: the app
	Expires   time.Time
}

// serverText lists the keys missing from build/20261121.090535, build/20261123.142135
// and testflight-external. iOS would display the raw key on those builds.
var serverText = map[string]bool{
	"MORNING_NO_NIGHT_TITLE":   true,
	"MORNING_NO_NIGHT_BODY":    true,
	"ACTIVITY_SCORED_TITLE":    true,
	"ACTIVITY_SCORED_BODY":     true,
	"COACH_GUARDRAIL_TITLE":    true,
	"COACH_GUARDRAIL_BODY":     true,
	"MORNING_SCORE_BODY_BRIEF": true,
}

// Payload builds the APNs alert one half at a time. The morning ring reads
// title-loc-args even when the server renders the brief body.
func (m Message) Payload() []byte {
	alert := map[string]any{}
	if serverText[m.TitleKey] {
		alert["title"] = Render(m.TitleKey, m.TitleArgs, Language(m.Lang))
	} else {
		alert["title-loc-key"], alert["title-loc-args"] = m.TitleKey, nonNil(m.TitleArgs)
	}
	if serverText[m.BodyKey] {
		alert["body"] = Render(m.BodyKey, m.BodyArgs, Language(m.Lang))
	} else {
		alert["loc-key"], alert["loc-args"] = m.BodyKey, nonNil(m.BodyArgs)
	}
	ryft := map[string]string{"category": m.Category, "day": m.Day}
	if m.URL != "" {
		ryft["url"] = m.URL
	}
	b, _ := json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert": alert,
			"sound": "default", "category": m.Category, "thread-id": m.Category, "mutable-content": 1,
		},
		"ryft": ryft,
	})
	return b
}

// Expiration is the alert's apns-expiration. An alert that shows health values
// (MORNING_SCORE's recovery and readiness, SESSION_SCORED's strain, PR's
// record) goes out deliver-now-or-never (apns.Immediately): APNs must not hold
// it for an offline phone and hand it over after another account took over the
// install's token (D327). So does COACH_GUARDRAIL: it has no value, but its
// category alone says something about the day (D361). A value-free alert
// (SYNC_STALE) keeps m.Expires.
func (m Message) Expiration() time.Time {
	switch m.Category {
	case model.NotifyMorningScore, model.NotifySessionScored, model.NotifyPR, model.NotifyCoachGuardrail, model.NotifyActivityScored:
		return apns.Immediately
	}
	return m.Expires
}

// SilentPayload wakes the app to refresh day in the background.
func SilentPayload(day string) []byte {
	b, _ := json.Marshal(map[string]any{"aps": map[string]any{"content-available": 1},
		"ryft": map[string]string{"kind": "refresh", "day": day}})
	return b
}

// WithAccount binds an APNs payload to its recipient (D429).
func WithAccount(payload []byte, account uuid.UUID) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(payload, &object); err != nil || object == nil {
		return nil, errors.New("push payload must be a JSON object")
	}
	ryft := make(map[string]json.RawMessage)
	if raw, ok := object["ryft"]; ok {
		if err := json.Unmarshal(raw, &ryft); err != nil || ryft == nil {
			return nil, errors.New("push ryft must be a JSON object")
		}
	}
	ryft["account"] = json.RawMessage(strconv.Quote(account.String()))
	encoded, err := json.Marshal(ryft)
	if err != nil {
		return nil, errors.New("encode push ryft object")
	}
	object["ryft"] = encoded
	stamped, err := json.Marshal(object)
	if err != nil {
		return nil, errors.New("encode push payload")
	}
	return stamped, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Language is the catalog language for a stored locale (en unless de).
func Language(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "de") {
		return "de"
	}
	return "en"
}

// pct formats a score: "82%" in English, "82 %" in German.
func pct(v int, lang string) string {
	if lang == "de" {
		return strconv.Itoa(v) + "\u00a0%"
	}
	return strconv.Itoa(v) + "%"
}

// decimal formats one decimal (whole numbers without), with a decimal comma in German.
func decimal(v float64, lang string) string {
	s := strings.TrimSuffix(strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64), ".0")
	if lang == "de" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

const site = "https://ryftlab.de"

// Morning is MORNING_SCORE: "Your recovery is 82%" and the readiness sentence for
// its state. It expires at the end of the local day.
//
// The readiness argument is the stored readiness. The fallback to the recovery
// when readiness is nil is unreachable at send time: scoring writes both together
// (scoreRow sets the recovery iff readinessOf sets the readiness, both from
// rec.Score > 0) and store.UpsertDailyScore is the only writer of the two
// columns, so a day with a recovery always has a readiness. The tests that hold
// this: scoring.TestScoreRowSetsRecoveryAndReadinessTogether and
// scoring.TestStoredMorningHasReadinessWheneverRecovery;
// notify.TestMorningBodyArgumentIsTheStoredReadiness pins that both senders put
// the stored readiness in the body and the recovery in the title.
func Morning(day string, recovery int, readiness *int, state string, loc *time.Location, lang string, brief bool) Message {
	r := recovery
	if readiness != nil {
		r = *readiness
	}
	key := map[string]string{model.StateBalanced: "MORNING_SCORE_BODY_BALANCED", model.StateStrained: "MORNING_SCORE_BODY_STRAINED",
		model.StateDepleted: "MORNING_SCORE_BODY_DEPLETED"}[state]
	if key == "" {
		key = "MORNING_SCORE_BODY_CALIBRATING"
	}
	args := []string{strconv.Itoa(r)}
	if brief {
		key, args = "MORNING_SCORE_BODY_BRIEF", nil
	}
	date, _ := time.Parse(time.DateOnly, day)
	end := localday.DayStartIn(date.Year(), date.Month(), date.Day()+1, loc)
	return Message{Category: model.NotifyMorningScore, Day: day, Lang: lang,
		TitleKey: "MORNING_SCORE_TITLE", TitleArgs: []string{pct(recovery, lang)},
		BodyKey: key, BodyArgs: args,
		URL: site + "/day/" + day, Expires: end}
}

// NoNight is MORNING_SCORE for a day without a night (D434, D435): the day is in, and it says why there is
// no Recovery, with no number. "Yet": a night that syncs later still scores the day, without a second alert.
func NoNight(day string, loc *time.Location, lang string) Message {
	date, _ := time.Parse(time.DateOnly, day)
	end := localday.DayStartIn(date.Year(), date.Month(), date.Day()+1, loc)
	return Message{Category: model.NotifyMorningScore, Day: day, Lang: lang,
		TitleKey: "MORNING_NO_NIGHT_TITLE", BodyKey: "MORNING_NO_NIGHT_BODY",
		URL: site + "/day/" + day, Expires: end}
}

// Activity is ACTIVITY_SCORED: one scored workout and its strain (D435). It opens the workout's day.
func Activity(day string, strain float64, now time.Time, lang string) Message {
	return Message{Category: model.NotifyActivityScored, Day: day, Lang: lang, TitleKey: "ACTIVITY_SCORED_TITLE",
		BodyKey: "ACTIVITY_SCORED_BODY", BodyArgs: []string{decimal(strain, lang)},
		URL: site + "/day/" + day, Expires: now.Add(12 * time.Hour)}
}

// Guardrail announces a change without projecting any part of the brief. It is
// deliver-now-or-never (Expiration): its category alone is the inference.
func Guardrail(day, lang string) Message {
	return Message{Category: model.NotifyCoachGuardrail, Day: day, Lang: lang,
		TitleKey: "COACH_GUARDRAIL_TITLE", BodyKey: "COACH_GUARDRAIL_BODY",
		URL: site + "/day/" + day}
}

// Session is SESSION_SCORED: the session's title, its strain and how many
// records it set.
func Session(day, sessionID, title string, strain float64, records int, now time.Time, lang string) Message {
	m := Message{Category: model.NotifySessionScored, Day: day, Lang: lang, TitleKey: "SESSION_SCORED_TITLE", TitleArgs: []string{title},
		BodyKey: "SESSION_SCORED_BODY", BodyArgs: []string{decimal(strain, lang)},
		URL: site + "/train/session/" + sessionID, Expires: now.Add(12 * time.Hour)}
	if strings.TrimSpace(title) == "" {
		m.TitleKey, m.TitleArgs = "SESSION_SCORED_TITLE_UNTITLED", nil
	}
	switch {
	case records == 1:
		m.BodyKey = "SESSION_SCORED_BODY_PR"
	case records > 1:
		m.BodyKey, m.BodyArgs = "SESSION_SCORED_BODY_PRS", append(m.BodyArgs, strconv.Itoa(records))
	}
	return m
}

// Record is PR: the session's best record (sent instead of SESSION_SCORED
// when the user wants records but not session summaries).
func Record(day, sessionID, exercise, kind string, value float64, now time.Time, lang string) Message {
	key := map[string]string{model.PRE1RM: "PR_BODY_E1RM", model.PRMaxWeight: "PR_BODY_MAX_WEIGHT",
		model.PRMaxReps: "PR_BODY_MAX_REPS", model.PRMaxVolume: "PR_BODY_MAX_VOLUME"}[kind]
	v := decimal(value, lang)
	if kind == model.PRMaxReps {
		v = strconv.Itoa(int(math.Round(value)))
	}
	return Message{Category: model.NotifyPR, Day: day, Lang: lang, TitleKey: "PR_TITLE", TitleArgs: []string{exercise},
		BodyKey: key, BodyArgs: []string{v}, URL: site + "/train/session/" + sessionID, Expires: now.Add(12 * time.Hour)}
}

// Stale is SYNC_STALE: no data for hours.
func Stale(day string, hours int, now time.Time) Message {
	return Message{Category: model.NotifySyncStale, Day: day, TitleKey: "SYNC_STALE_TITLE",
		BodyKey: "SYNC_STALE_BODY", BodyArgs: []string{strconv.Itoa(hours)}, Expires: now.Add(6 * time.Hour)}
}

// Catalog holds each key's English and German wording (docs/API.md → Push).
// The server sends keys and arguments except for serverText keys, which it
// renders from this catalog in the token's language.
var Catalog = map[string][2]string{
	"MORNING_SCORE_BODY_BRIEF":       {"Your daily brief is ready whenever you are.", "Dein Tagesüberblick ist da. Schau rein, wenn du magst."},
	"COACH_GUARDRAIL_TITLE":          {"Your plan for today has changed", "Dein Tagesplan hat sich geändert"},
	"COACH_GUARDRAIL_BODY":           {"See what’s changed and why in RYFT.", "In RYFT siehst du, was neu ist und warum."},
	"MORNING_SCORE_TITLE":            {"Your recovery is %@", "Deine Erholung liegt bei %@"},
	"MORNING_NO_NIGHT_TITLE":         {"No recovery score yet", "Noch kein Erholungswert"},
	"MORNING_NO_NIGHT_BODY":          {"We need last night’s sleep data before we can show your recovery score.", "Für deinen Erholungswert fehlen noch die Schlafdaten der letzten Nacht."},
	"ACTIVITY_SCORED_TITLE":          {"Your activity summary", "Deine Aktivität im Überblick"},
	"ACTIVITY_SCORED_BODY":           {"Your strain was %@. See the details in RYFT.", "Deine Belastung lag bei %@. In RYFT siehst du die Details."},
	"MORNING_SCORE_BODY_BALANCED":    {"Readiness %@. Feeling good? Try a slightly harder workout today.", "Tagesform %@. Wenn du dich gut fühlst, kannst du heute etwas intensiver trainieren."},
	"MORNING_SCORE_BODY_STRAINED":    {"Readiness %@. Keep a steady pace and save a little energy for later.", "Tagesform %@. Ein moderates Training passt heute gut."},
	"MORNING_SCORE_BODY_DEPLETED":    {"Readiness %@. Take it easy today and give yourself time for a good night’s sleep.", "Tagesform %@. Lass es heute ruhig angehen und nimm dir Zeit für eine erholsame Nacht."},
	"MORNING_SCORE_BODY_CALIBRATING": {"Readiness %@. RYFT is still learning what’s typical for you.", "Tagesform %@. RYFT lernt noch, welche Werte für dich typisch sind."},
	"SESSION_SCORED_TITLE":           {"%@ · Workout summary", "%@ · Trainingsübersicht"},
	"SESSION_SCORED_TITLE_UNTITLED":  {"Your workout summary", "Dein Training im Überblick"},
	"SESSION_SCORED_BODY":            {"Nice work! Your strain was %@.", "Gut gemacht! Deine Belastung lag bei %@."},
	"SESSION_SCORED_BODY_PR":         {"You set a new personal record! Your strain was %@.", "Du hast eine neue Bestleistung aufgestellt! Deine Belastung lag bei %@."},
	"SESSION_SCORED_BODY_PRS":        {"You set %2$@ new personal records! Your strain was %1$@.", "Du hast %2$@ neue Bestleistungen aufgestellt! Deine Belastung lag bei %1$@."},
	"PR_TITLE":                       {"New personal record · %@", "Neue Bestleistung · %@"},
	"PR_BODY_E1RM":                   {"Your estimated one-rep max is now %@ kg.", "Dein geschätztes Maximalgewicht für eine Wiederholung liegt jetzt bei %@ kg."},
	"PR_BODY_MAX_WEIGHT":             {"%@ kg! That’s your heaviest set yet.", "%@ kg! Das ist dein bisher schwerster Satz."},
	"PR_BODY_MAX_REPS":               {"You’ve set a new single-set rep record of %@!", "Dein neuer Rekord für Wiederholungen in einem Satz liegt bei %@!"},
	"PR_BODY_MAX_VOLUME":             {"%@ kg of volume in one set! That’s a new personal best.", "%@ kg Trainingsvolumen in einem Satz! Das ist deine neue Bestleistung."},
	"SYNC_STALE_TITLE":               {"Time to sync", "Daten aktualisieren"},
	"SYNC_STALE_BODY":                {"No new data has come through for %@ hours. Open RYFT to sync.", "Seit %@ Stunden sind keine neuen Daten angekommen. Öffne RYFT für den nächsten Sync."},
}

// Render fills a key's text the way iOS does (%@ and %n$@).
func Render(key string, args []string, lang string) string {
	texts, ok := Catalog[key]
	if !ok {
		return key
	}
	s := texts[0]
	if lang == "de" {
		s = texts[1]
	}
	for k, a := range args {
		s = strings.Replace(s, fmt.Sprintf("%%%d$@", k+1), a, 1)
	}
	for _, a := range args {
		s = strings.Replace(s, "%@", a, 1)
	}
	return s
}
