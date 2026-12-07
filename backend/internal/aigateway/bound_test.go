package aigateway

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/timkrebs/ryft/internal/mealphoto"
	"github.com/timkrebs/ryft/internal/nutrition"
)

func TestMealPhotoInputBound(t *testing.T) {
	const uploadEdge, modelEdge = 2048, 1568
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, image.NewRGBA(image.Rect(0, 0, uploadEdge, uploadEdge)), nil); err != nil {
		t.Fatal(err)
	}
	resized, err := mealphoto.Intake(base64.StdEncoding.EncodeToString(raw.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	dimensions, err := jpeg.DecodeConfig(bytes.NewReader(resized))
	if err != nil || dimensions.Width > modelEdge || dimensions.Height > modelEdge {
		t.Fatalf("model image is %dx%d, want both edges <= %d: %v", dimensions.Width, dimensions.Height, modelEdge, err)
	}

	markets := []string{""}
	for first := 'A'; first <= 'Z'; first++ {
		for second := 'A'; second <= 'Z'; second++ {
			market := string([]rune{first, second})
			if nutrition.CatalogMarket(market) {
				markets = append(markets, market)
			}
		}
	}
	var longest int
	for _, base := range []string{"de", "en"} {
		// The route also accepts normalised BCP 47 subtags. UserHint copies
		// the tag verbatim, so exercise its full accepted byte budget.
		upperBoundTag := base + strings.Repeat("a", nutrition.MaxCatalogLanguageBytes-len(base))
		for _, market := range markets {
			longest = max(longest, len(mealphoto.UserHint(base, market)), len(mealphoto.UserHint(upperBoundTag, market)))
		}
	}
	imageTokens := (modelEdge*modelEdge + 749) / 750
	textBytes := len(mealphoto.SystemPrompt) + longest + len(mealphoto.Schema)
	if need := imageTokens + textBytes + messageFramingTokens; MaxInputTokens < need {
		t.Fatalf("input bound = %d, want at least %d (%d image tokens, %d text bytes, %d framing tokens)", MaxInputTokens, need, imageTokens, textBytes, messageFramingTokens)
	}
}

func TestMealPhotoReservationCoversUsageAtEveryCorner(t *testing.T) {
	cfg := loadConfig(t, map[string]string{
		"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "0.10", "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "0.50",
	})
	reserved, err := cfg.ReservationCostMicroUSD()
	if err != nil {
		t.Fatal(err)
	}
	const requiredInput = 7651
	for _, input := range []int{0, requiredInput} {
		for _, output := range []int{0, MaxTokens} {
			cost, err := cfg.cost(input, output)
			if err != nil || cost > reserved || (input == requiredInput && output == MaxTokens && cost != reserved) {
				t.Errorf("cost(%d,%d) = %d, want within reservation %d: %v", input, output, cost, reserved, err)
			}
		}
	}
}

func TestMealPhotoOpenNeedsVerifiedBound(t *testing.T) {
	for _, mode := range []string{"on", "recorded"} {
		for _, tc := range []struct {
			name, key, value string
		}{
			{"missing input price", "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK", ""},
			{"missing output price", "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK", ""},
			{"unverified model", "MEAL_PHOTO_MODEL", "claude-test"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				env := map[string]string{
					"MEAL_PHOTO_MODEL_CALLS": mode, "ANTHROPIC_API_KEY": syntheticKey(),
					"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "0.10", "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "0.50",
				}
				env[tc.key] = tc.value
				cfg, err := Load(func(key string) string { return env[key] })
				if err != nil {
					t.Fatalf("Load must allow startup: %v", err)
				}
				if err := cfg.Open(); !errors.Is(err, ErrRouteClosed) {
					t.Fatalf("Open = %v, want ErrRouteClosed", err)
				}
			})
		}
	}
}
