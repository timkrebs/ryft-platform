package aigateway

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"regexp"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

const (
	// ModelTimeout bounds a model exchange from the start of the write.
	ModelTimeout = 20 * time.Second
	// MaxTokens caps the model's answer.
	MaxTokens = 2048
	// MaxInputTokens covers the verified model's 1568px-square image, the
	// prompt, the schema, and the framing allowance. TestMealPhotoInputBound
	// pins it to the request and intake limits (D387).
	MaxInputTokens = 7651
	// Allow for provider message framing and the extra structured-output prompt.
	messageFramingTokens = 1024
	// AnthropicVersion is the Messages API version used on the direct API.
	AnthropicVersion = "2026-10-21"
	// VertexAnthropicVersion is the Messages API version sent in Vertex bodies.
	VertexAnthropicVersion = "vertex-2023-10-16"
)

const (
	anthropic = model.MealPhotoRouteAnthropic
	vertex    = model.MealPhotoRouteVertex
	eu        = "eu"

	callsOff      = "off"
	callsOn       = "on"
	callsRecorded = "recorded"

	keyEnv = "ANTHROPIC_API_KEY"
)

var (
	// ErrCallsOff means model calls are disabled.
	ErrCallsOff = errors.New("meal photo model calls are off")
	// ErrRouteClosed means the route lacks credentials or a priced usage bound.
	ErrRouteClosed = errors.New("meal photo provider route is closed")
)

var (
	modelPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9.@_-]{1,63}$`)
	decimalPattern = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)$`)
)

// fmt skips formatting methods on unexported fields and can dereference
// pointers while rendering an invalid verb. It cannot inspect a closure's data.
type secret struct{ reveal func() string }

const redacted = "[redacted]"

func newSecret(value string) secret {
	return secret{reveal: func() string { return value }}
}

func (s secret) value() string {
	if s.reveal == nil {
		return ""
	}
	return s.reveal()
}

func (secret) String() string               { return redacted }
func (secret) GoString() string             { return redacted }
func (secret) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (secret) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
func (secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (secret) Format(w fmt.State, _ rune)   { _, _ = io.WriteString(w, redacted) }

// Config holds the model route, budget and prices loaded from the environment.
type Config struct {
	Provider, Model, Calls        string
	VertexProject, VertexLocation string
	MonthlyCeilingMicroUSD        int64

	apiKey                  secret
	inputPrice, outputPrice *big.Rat // USD per million tokens, numerically micro-USD per token.
}

// Load reads and validates the meal photo environment settings. ErrRouteClosed
// accompanies valid settings whose direct provider credential is missing or invalid.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Provider:       envDefault(getenv, "MEAL_PHOTO_PROVIDER", anthropic),
		Model:          envDefault(getenv, "MEAL_PHOTO_MODEL", "claude-haiku-5-5"),
		Calls:          envDefault(getenv, "MEAL_PHOTO_MODEL_CALLS", callsOff),
		VertexProject:  getenv("MEAL_PHOTO_VERTEX_PROJECT"),
		VertexLocation: envDefault(getenv, "MEAL_PHOTO_VERTEX_LOCATION", eu),
		apiKey:         newSecret(getenv(keyEnv)),
	}
	if cfg.Provider != anthropic && cfg.Provider != vertex {
		return Config{}, errors.New("invalid MEAL_PHOTO_PROVIDER")
	}
	if !modelPattern.MatchString(cfg.Model) {
		return Config{}, errors.New("invalid MEAL_PHOTO_MODEL")
	}
	switch cfg.Calls {
	case callsOff, callsOn:
	case callsRecorded:
		if getenv("K_SERVICE") != "" {
			return Config{}, errors.New("recorded model calls require a local stack")
		}
	default:
		return Config{}, errors.New("invalid MEAL_PHOTO_MODEL_CALLS")
	}
	if cfg.VertexLocation != eu {
		return Config{}, errors.New("MEAL_PHOTO_VERTEX_LOCATION must be eu")
	}
	var routeErr error
	if cfg.Calls == callsOn {
		if cfg.Provider == anthropic && !validCredential(cfg.apiKey.value()) {
			routeErr = fmt.Errorf("%w: %s is required for direct model calls", ErrRouteClosed, keyEnv)
		}
		if cfg.Provider == vertex && cfg.VertexProject == "" {
			return Config{}, errors.New("MEAL_PHOTO_VERTEX_PROJECT is required for Vertex model calls")
		}
	}

	var err error
	cfg.inputPrice, err = tokenPrice(getenv, "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK")
	if err != nil {
		return Config{}, err
	}
	cfg.outputPrice, err = tokenPrice(getenv, "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK")
	if err != nil {
		return Config{}, err
	}
	if cfg.inputPrice != nil && cfg.outputPrice != nil {
		if _, err := cfg.cost(MaxInputTokens, MaxTokens); err != nil {
			return Config{}, errors.New("meal photo token prices exceed the supported cost range")
		}
	}
	ceiling, err := decimalEnv(getenv, "MEAL_PHOTO_MONTHLY_CEILING_USD", "0", true)
	if err != nil {
		return Config{}, err
	}
	ceiling.Mul(ceiling, big.NewRat(1_000_000, 1))
	micros := new(big.Int).Quo(ceiling.Num(), ceiling.Denom())
	if !micros.IsInt64() {
		return Config{}, errors.New("MEAL_PHOTO_MONTHLY_CEILING_USD exceeds the supported range")
	}
	cfg.MonthlyCeilingMicroUSD = micros.Int64()
	return cfg, routeErr
}

func envDefault(getenv func(string) string, name, fallback string) string {
	if v := getenv(name); v != "" {
		return v
	}
	return fallback
}

func tokenPrice(getenv func(string) string, name string) (*big.Rat, error) {
	if getenv(name) == "" {
		return nil, nil
	}
	return decimalEnv(getenv, name, "", false)
}

func decimalEnv(getenv func(string) string, name, fallback string, zeroOK bool) (*big.Rat, error) {
	value := envDefault(getenv, name, fallback)
	if decimalPattern.MatchString(value) {
		if rat, ok := new(big.Rat).SetString(value); ok && (zeroOK || rat.Sign() > 0) {
			return rat, nil
		}
	}
	return nil, fmt.Errorf("invalid decimal in %s", name)
}

// String formats the public model settings.
func (c Config) String() string { return c.LogValue().String() }

// GoString formats the public settings for Go-syntax formatting.
func (c Config) GoString() string { return c.String() }

// LogValue provides credential-free configuration fields to slog.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("provider", c.Provider),
		slog.String("model", c.Model),
		slog.String("calls", c.Calls),
		slog.String("vertex_location", c.VertexLocation),
		slog.Int64("monthly_ceiling_micro_usd", c.MonthlyCeilingMicroUSD),
	)
}

// Open checks whether the model route is enabled and has its provider settings.
func (c Config) Open() error {
	if c.Calls == "" || c.Calls == callsOff {
		return ErrCallsOff
	}
	if !c.hasUsageBound() {
		return ErrRouteClosed
	}
	switch c.Calls {
	case callsRecorded:
		return nil
	case callsOn:
		if (c.Provider == anthropic && validCredential(c.apiKey.value())) ||
			(c.Provider == vertex && c.VertexProject != "" && c.VertexLocation == eu) {
			return nil
		}
	}
	return ErrRouteClosed
}

func validCredential(s string) bool {
	for _, r := range s {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return s != ""
}

// hasUsageBound is the allow-list for the image, text and structured-output
// accounting of the configured model. D0 measured about 3,100 input tokens.
func (c Config) hasUsageBound() bool {
	return c.Model == "claude-haiku-5-5" && c.inputPrice != nil && c.outputPrice != nil
}

// ReservationCostMicroUSD prices the maximum billable usage of one request.
func (c Config) ReservationCostMicroUSD() (int64, error) {
	if !c.hasUsageBound() {
		return 0, ErrRouteClosed
	}
	return c.cost(MaxInputTokens, MaxTokens)
}

func (c Config) cost(input, output int) (int64, error) {
	in := new(big.Rat).Mul(c.inputPrice, big.NewRat(int64(input), 1))
	out := new(big.Rat).Mul(c.outputPrice, big.NewRat(int64(output), 1))
	total := in.Add(in, out)

	var whole, fraction big.Int
	whole.QuoRem(total.Num(), total.Denom(), &fraction)
	if fraction.Sign() > 0 {
		whole.Add(&whole, big.NewInt(1))
	}
	if !whole.IsInt64() {
		return 0, ErrProvider
	}
	return whole.Int64(), nil
}
