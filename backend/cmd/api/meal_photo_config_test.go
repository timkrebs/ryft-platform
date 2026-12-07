package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

func TestMealPhotoD2_ConfigWithoutKeyClosesRoute(t *testing.T) {
	cfg, err := loadMealPhoto(func(key string) string {
		if key == "MEAL_PHOTO_MODEL_CALLS" {
			return "on"
		}
		if key == "MEAL_PHOTO_MONTHLY_CEILING_USD" {
			return "1"
		}
		if key == "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK" || key == "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK" {
			return "1"
		}
		return ""
	})
	if err != nil || !errors.Is(cfg.gateway.Open(), aigateway.ErrRouteClosed) || cfg.gateway.MonthlyCeilingMicroUSD != 1_000_000 {
		t.Fatalf("missing key should close only the provider route: %v / %v", cfg.gateway.Open(), err)
	}
}

func TestMealPhotoD2_UploadSlotConfig(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"", 4}, {"1", 1}, {"8", 8}, {"0", 0}, {"-1", 0}, {"many", 0}} {
		t.Run(tc.value, func(t *testing.T) {
			cfg, err := loadMealPhoto(func(key string) string {
				if key == "MEAL_PHOTO_UPLOAD_SLOTS" {
					return tc.value
				}
				return ""
			})
			if (err != nil) != (tc.want == 0) || cfg.uploadSlots != tc.want {
				t.Fatalf("upload slots = %d, error = %v, want %d", cfg.uploadSlots, err, tc.want)
			}
		})
	}
}

func TestMealPhotoD2_FieldsAndUnknownFieldPrivacy(t *testing.T) {
	base := map[string]any{"client_request_id": uuid.NewString(), "input_method": "photo_capture",
		"consumed_at": "2026-12-07T12:00:00+01:00", "timezone": "Europe/Berlin",
		"meal_type": "lunch", "language": "DE-de", "ai_consent_revision": "synthetic", "image": 42}
	for _, tc := range []struct {
		field string
		value any
		err   error
	}{
		{"language", "DE-de", nil}, {"language", "en-x-food", nutrition.ErrInvalid},
		{"language", "en-u-ca-gregory", nutrition.ErrInvalid}, {"language", "fr", nutrition.ErrInvalid},
		{"market", "DE", nil}, {"market", "ZZ", nutrition.ErrInvalid}, {"market", "de", nutrition.ErrInvalid},
		{"client_request_id", uuid.Nil.String(), nutrition.ErrInvalid}, {"timezone", "Local", nutrition.ErrInvalid},
		{"ai_consent_revision", 8, nutrition.ErrInvalid}, {"ai_consent_revision", "x\u0000", nutrition.ErrInvalid},
	} {
		t.Run(tc.field+"/"+fmt.Sprint(tc.value), func(t *testing.T) {
			wire := maps.Clone(base)
			wire[tc.field] = tc.value
			raw, _ := json.Marshal(wire)
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, recognitionImagePath, bytes.NewReader(raw))
			out, err := readRecognitionImage(w, r)
			if !errors.Is(err, tc.err) || err == nil && (out.Language != "de-DE" || out.Image != "") {
				t.Fatalf("unexpected validation: %v / %v", out.Language, err)
			}
		})
	}
	private := uuid.NewString()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, recognitionImagePath, strings.NewReader(fmt.Sprintf(`{%q: "image"}`, private)))
	_, err := readRecognitionImage(w, r)
	writePhotoDecodeError(w, r, err)
	if w.Code != 400 || strings.Contains(w.Body.String(), private) {
		t.Fatal("unknown field leaked in the response")
	}
	valid, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodPost, recognitionImagePath, bytes.NewReader(append(valid, " {}"...)))
	_, err = readRecognitionImage(w, r)
	writePhotoDecodeError(w, r, err)
	if err == nil || errors.Is(err, nutrition.ErrInvalid) || w.Code != 400 {
		t.Fatal("trailing JSON was accepted")
	}
}

func TestMealPhotoD2_CataloguedPieceUsesDefaultSize(t *testing.T) {
	weight := 182.0
	food := model.FoodDetail{
		FoodSummary: model.FoodSummary{ID: uuid.New()},
		Portions: []model.FoodPortion{
			{ID: uuid.New(), FoodPortionInput: model.FoodPortionInput{Unit: "portion", Quantity: 1, WeightG: &weight}, PortionKey: "small"},
			{ID: uuid.New(), FoodPortionInput: model.FoodPortionInput{Unit: "portion", Quantity: 1, WeightG: &weight}, PortionKey: "medium", IsDefault: true},
		},
	}
	p := nutrition.RecognitionPortion(food, 2, "piece", "en")
	if p == nil || p.PortionID == nil || *p.PortionID != food.Portions[1].ID || p.GramWeight == nil || *p.GramWeight != 2*weight {
		t.Fatal("piece did not map to the catalog's default size")
	}
	if p := nutrition.RecognitionPortion(food, 2, "bowl", "en"); p != nil {
		t.Fatal("unmapped bowl was assigned an unrelated portion")
	}
}

func TestMealPhotoD2_ImageRouteMiddlewareAndBudget(t *testing.T) {
	id := uuid.New()
	req := func(bearer bool) *http.Request {
		r := httptest.NewRequest(http.MethodPost, recognitionImagePath, strings.NewReader("unparsed body"))
		if bearer {
			r.Header.Set("Authorization", "Bearer "+id.String())
		}
		return r
	}
	log := slog.New(slog.DiscardHandler)
	attest := config.AppAttest{Mode: config.ModeOn}
	options := auth.Options{Log: log, Verifier: nutritionVerifier{}, OnAuth: auth.LoadUser(func(_ context.Context, p auth.Principal) (model.User, error) {
		return model.User{ID: p.UserID}, nil
	})}
	probe := func(w http.ResponseWriter, r *http.Request) {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) < recognitionBudget-time.Second || time.Until(deadline) > recognitionBudget {
			t.Fatal("image route does not have its own budget")
		}
		w.WriteHeader(http.StatusNoContent)
	}
	for _, tc := range []struct {
		name           string
		bearer, exempt bool
		beta           config.Mode
		status         int
		code           string
	}{
		{"bearer", false, false, config.ModeOn, 401, ""},
		{"attest before beta", true, false, config.ModeOn, 403, "app_attest_required"},
		{"beta", true, true, config.ModeOn, 403, "invite_required"},
		{"handler", true, true, config.ModeOff, 204, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := attest
			if tc.exempt {
				cfg.ExemptUsers = []uuid.UUID{id}
			}
			w := httptest.NewRecorder()
			recognitionImageRoute(options, tc.beta, appAttestGate(cfg, log), probe).ServeHTTP(w, req(tc.bearer))
			expectPhotoStatus(t, w, tc.status, tc.code)
		})
	}
}
