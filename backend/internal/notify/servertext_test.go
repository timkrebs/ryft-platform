package notify

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Compare the entire alert, including absence of loc fields on each rendered half.
func assertAlert(t *testing.T, payload []byte, want map[string]any) {
	t.Helper()
	var p struct {
		APS struct {
			Alert json.RawMessage `json:"alert"`
		} `json:"aps"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	expected, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p.APS.Alert, expected) {
		t.Errorf("alert = %s, want %s", p.APS.Alert, expected)
	}
}

func TestNoNightLanguagePerDevice(t *testing.T) {
	const day = "2026-12-15"
	s, st, ap := service(time.Date(2026, 12, 15, 11, 0, 0, 0, berlin), model.NotificationPrefs{})
	st.recipient.Tokens = []model.PushToken{
		{DeviceID: uuid.New(), Token: "aaaa", Env: apns.Sandbox, Locale: "de-DE"},
		{DeviceID: uuid.New(), Token: "bbbb", Env: apns.Sandbox, Locale: "fr"},
		{DeviceID: uuid.New(), Token: "cccc", Env: apns.Sandbox, Locale: "en"},
	}
	st.noNight = []store.NoNightCandidate{{Recipient: st.recipient, Day: day}}
	st.morning = store.Morning{NoNight: true}
	if err := s.CheckMorning(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"aaaa": "de", "bbbb": "en", "cccc": "en"}
	for _, n := range ap.sent {
		lang, ok := want[n.Token]
		if !ok || n.PushType != apns.PushAlert {
			t.Fatal("unexpected or repeated delivery")
		}
		delete(want, n.Token)
		assertAlert(t, n.Payload, map[string]any{
			"title": Render("MORNING_NO_NIGHT_TITLE", nil, lang),
			"body":  Render("MORNING_NO_NIGHT_BODY", nil, lang),
		})
		assertPushAccount(t, n.Payload, st.recipient.ID, map[string]string{
			"category": model.NotifyMorningScore, "day": day, "url": site + "/day/" + day})
	}
	if len(want) != 0 {
		t.Fatalf("missed %d devices", len(want))
	}
}

func TestServerTextAlerts(t *testing.T) {
	const day = "2026-12-15"
	now := time.Now()
	ready := 48
	for _, lang := range []string{"en", "de"} {
		strain := map[string]string{"en": "9.5", "de": "9,5"}[lang]
		stale := Stale(day, 21, now)
		stale.Lang = lang
		for _, tc := range []struct {
			name string
			msg  Message
			want map[string]any
		}{
			{"no night", NoNight(day, berlin, lang), map[string]any{
				"title": Render("MORNING_NO_NIGHT_TITLE", nil, lang),
				"body":  Render("MORNING_NO_NIGHT_BODY", nil, lang),
			}},
			{"activity", Activity(day, 9.5, now, lang), map[string]any{
				"title": Render("ACTIVITY_SCORED_TITLE", nil, lang),
				"body":  Render("ACTIVITY_SCORED_BODY", []string{strain}, lang),
			}},
			{"guardrail", Guardrail(day, lang), map[string]any{
				"title": Render("COACH_GUARDRAIL_TITLE", nil, lang),
				"body":  Render("COACH_GUARDRAIL_BODY", nil, lang),
			}},
			{"brief", Morning(day, 52, &ready, model.StateBalanced, berlin, lang, true), map[string]any{
				"title-loc-key": "MORNING_SCORE_TITLE", "title-loc-args": []string{pct(52, lang)},
				"body": Render("MORNING_SCORE_BODY_BRIEF", nil, lang),
			}},
			{"morning", Morning(day, 52, &ready, model.StateBalanced, berlin, lang, false), map[string]any{
				"title-loc-key": "MORNING_SCORE_TITLE", "title-loc-args": []string{pct(52, lang)},
				"loc-key": "MORNING_SCORE_BODY_BALANCED", "loc-args": []string{"48"},
			}},
			{"session", Session(day, "s", "Upper A", 9.5, 0, now, lang), map[string]any{
				"title-loc-key": "SESSION_SCORED_TITLE", "title-loc-args": []string{"Upper A"},
				"loc-key": "SESSION_SCORED_BODY", "loc-args": []string{strain},
			}},
			{"PR", Record(day, "s", "Squat", model.PRMaxReps, 12, now, lang), map[string]any{
				"title-loc-key": "PR_TITLE", "title-loc-args": []string{"Squat"},
				"loc-key": "PR_BODY_MAX_REPS", "loc-args": []string{"12"},
			}},
			{"stale", stale, map[string]any{
				"title-loc-key": "SYNC_STALE_TITLE", "title-loc-args": []string{},
				"loc-key": "SYNC_STALE_BODY", "loc-args": []string{"21"},
			}},
		} {
			t.Run(lang+"/"+tc.name, func(t *testing.T) {
				if tc.msg.Lang != lang {
					t.Errorf("message language = %q, want %q", tc.msg.Lang, lang)
				}
				assertAlert(t, tc.msg.Payload(), tc.want)
			})
		}
	}
}

func TestServerTextFallback(t *testing.T) {
	for _, lang := range []string{"", "fr"} {
		m := Message{Lang: lang, TitleKey: "COACH_GUARDRAIL_TITLE", BodyKey: "COACH_GUARDRAIL_BODY"}
		assertAlert(t, m.Payload(), map[string]any{
			"title": Render(m.TitleKey, nil, "en"),
			"body":  Render(m.BodyKey, nil, "en"),
		})
	}
}

func TestServerTextCatalog(t *testing.T) {
	if len(serverText) != 7 {
		t.Fatalf("got %d server-rendered keys, want 7", len(serverText))
	}
	for key := range serverText {
		if texts, ok := Catalog[key]; !ok || texts[0] == "" || texts[1] == "" {
			t.Errorf("%s needs both English and German text", key)
		}
		for _, lang := range []string{"en", "de"} {
			var args []string
			if key == "ACTIVITY_SCORED_BODY" {
				args = []string{decimal(9.5, lang)}
			}
			got := Render(key, args, lang)
			if strings.Contains(got, "%@") || strings.Contains(got, "$@") {
				t.Errorf("%s/%s has an unfilled placeholder: %q", key, lang, got)
			}
		}
	}
}
