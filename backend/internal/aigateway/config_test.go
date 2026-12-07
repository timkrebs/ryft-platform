package aigateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func syntheticKey() string { return "sk-test-" + strings.Repeat("x", 8) }

func TestLoadDefaultsAndGates(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "anthropic" || cfg.Model != "claude-haiku-5-5" || cfg.Calls != "off" ||
		cfg.VertexLocation != "eu" || cfg.MonthlyCeilingMicroUSD != 0 {
		t.Errorf("default config = %v", cfg)
	}
	if err := cfg.Open(); !errors.Is(err, ErrCallsOff) {
		t.Errorf("Open = %v, want calls off", err)
	}
	cfg.Calls = "on"
	if err := cfg.Open(); !errors.Is(err, ErrRouteClosed) {
		t.Errorf("Open = %v, want route closed", err)
	}
	cfg.Provider = "vertex"
	if err := cfg.Open(); !errors.Is(err, ErrRouteClosed) {
		t.Errorf("Open for Vertex = %v, want route closed", err)
	}

	local := loadConfig(t, map[string]string{"MEAL_PHOTO_MODEL_CALLS": "recorded"})
	if err := local.Open(); err != nil {
		t.Errorf("Open recorded = %v", err)
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"provider", map[string]string{"MEAL_PHOTO_PROVIDER": "local"}},
		{"calls", map[string]string{"MEAL_PHOTO_MODEL_CALLS": "true"}},
		{"model begins with punctuation", map[string]string{"MEAL_PHOTO_MODEL": "-abc"}},
		{"uppercase model", map[string]string{"MEAL_PHOTO_MODEL": "Haiku"}},
		{"one-character model", map[string]string{"MEAL_PHOTO_MODEL": "a"}},
		{"long model", map[string]string{"MEAL_PHOTO_MODEL": strings.Repeat("a", 65)}},
		{"recorded on Cloud Run", map[string]string{"MEAL_PHOTO_MODEL_CALLS": "recorded", "K_SERVICE": "api"}},
		{"missing key", map[string]string{"MEAL_PHOTO_MODEL_CALLS": "on"}},
		{"missing project", map[string]string{"MEAL_PHOTO_PROVIDER": "vertex", "MEAL_PHOTO_MODEL_CALLS": "on"}},
		{"Vertex location", map[string]string{"MEAL_PHOTO_VERTEX_LOCATION": "europe-west1"}},
		{"zero input price", map[string]string{"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "0"}},
		{"negative output price", map[string]string{"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "-0.5"}},
		{"nondecimal price", map[string]string{"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": "1/2"}},
		{"nonfinite price", map[string]string{"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "NaN"}},
		{"negative ceiling", map[string]string{"MEAL_PHOTO_MONTHLY_CEILING_USD": "-1"}},
		{"unrepresentable ceiling", map[string]string{"MEAL_PHOTO_MONTHLY_CEILING_USD": "99999999999999999999"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Load(func(key string) string { return tc.env[key] }); err == nil {
				t.Error("configuration was accepted")
			}
		})
	}
}

func TestConfigRedactsKey(t *testing.T) {
	key := syntheticKey()
	cfg := loadConfig(t, map[string]string{"MEAL_PHOTO_MODEL_CALLS": "on", "ANTHROPIC_API_KEY": key})
	formatted := fmt.Sprintf("%v %+v %#v", cfg, cfg, cfg)
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("test", "config", cfg)
	for _, output := range []string{formatted, log.String()} {
		if strings.Contains(output, key) || !strings.Contains(output, cfg.Model) {
			t.Error("configuration output missed the model or exposed the key")
		}
	}
}

func TestNestedConfigRedactsKey(t *testing.T) {
	key := syntheticKey()
	cfg := loadConfig(t, map[string]string{"MEAL_PHOTO_MODEL_CALLS": "on", "ANTHROPIC_API_KEY": key})
	holder := struct {
		Label  string
		config Config
	}{Label: "model settings", config: cfg}
	format := "%v %+v %#v %s"
	formatted := fmt.Sprintf(format, holder, holder, holder, holder)
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("test", "holder", holder)
	wire, err := json.Marshal(holder)
	if err != nil || !bytes.Contains(wire, []byte(holder.Label)) || !strings.Contains(log.String(), holder.Label) {
		t.Fatal("holder did not appear in JSON and logs")
	}
	for _, output := range []string{formatted, log.String(), string(wire)} {
		if strings.Contains(output, key) {
			t.Error("nested configuration exposed the key")
		}
	}
}

func TestSecretRedactsEveryRepresentation(t *testing.T) {
	value := newSecret(syntheticKey())
	if got := fmt.Sprintf("%v %+v %#v %s %q %x %d", value, value, value, value, value, value, value); got != strings.TrimSpace(strings.Repeat("[redacted] ", 7)) {
		t.Fatal("secret formatter did not redact")
	}
	jsonValue, jsonErr := json.Marshal(value)
	textValue, textErr := value.MarshalText()
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("test", "secret", value)
	if jsonErr != nil || textErr != nil || string(jsonValue) != `"[redacted]"` || string(textValue) != "[redacted]" ||
		value.String() != "[redacted]" || value.GoString() != "[redacted]" || !strings.Contains(log.String(), `"secret":"[redacted]"`) {
		t.Fatal("secret did not redact in its string, JSON, text or log representation")
	}
}

func TestConfigPricesAndCeiling(t *testing.T) {
	cfg := loadConfig(t, map[string]string{
		"MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK":  "0.10",
		"MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": "0.50",
		"MEAL_PHOTO_MONTHLY_CEILING_USD":       "12.3456789",
	})
	if cfg.MonthlyCeilingMicroUSD != 12_345_678 {
		t.Errorf("monthly ceiling = %d, want 12,345,678 micro-USD", cfg.MonthlyCeilingMicroUSD)
	}
	if got, err := cfg.ReservationCostMicroUSD(); err != nil || got != 1790 {
		t.Fatalf("reservation cost = %d, %v, want 1,790 micro-USD", got, err)
	}
	for _, tc := range []struct {
		input, output int
		want          int64
	}{
		{0, 0, 0}, {3100, 300, 460}, {1, 1, 1}, {6, 1, 2},
	} {
		got, err := cfg.cost(tc.input, tc.output)
		if err != nil || got != tc.want {
			t.Errorf("cost(%d, %d) = %d, %v, want %d", tc.input, tc.output, got, err, tc.want)
		}
	}
}

func loadConfig(t *testing.T, env map[string]string) Config {
	t.Helper()
	cfg, err := Load(func(key string) string {
		if value, ok := env[key]; ok {
			return value
		}
		switch key {
		case "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK":
			return "0.10"
		case "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK":
			return "0.50"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
