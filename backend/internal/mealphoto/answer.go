package mealphoto

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// FailureReason classifies a refused model answer. The zero value means valid.
type FailureReason string

const (
	// FailureUnclear means the model could not tell whether the image showed food.
	FailureUnclear FailureReason = "unclear"
	// FailureInvalidAnswer means the answer failed the schema or content checks.
	FailureInvalidAnswer FailureReason = "invalid_answer"
)

// Answer is the validated meal recognition result.
type Answer struct {
	Result         string
	Items          []Item
	Clarifications []string
}

// Item is a recognized food or drink. An unsupported drink amount is omitted.
type Item struct {
	Label, Kind                              string
	Quantity                                 *float64
	Unit                                     *string
	Assumptions, Alternatives                []string
	RecognitionConfidence, PortionConfidence string
}

type wireAnswer struct {
	Result         string            `json:"result"`
	Items          []json.RawMessage `json:"items"`
	Clarifications []*string         `json:"clarifications"`
}

type wireItem struct {
	Label                 string    `json:"label"`
	Kind                  string    `json:"kind"`
	Quantity              float64   `json:"quantity"`
	Unit                  string    `json:"unit"`
	Assumptions           []*string `json:"assumptions"`
	Alternatives          []*string `json:"alternatives"`
	RecognitionConfidence string    `json:"recognition_confidence"`
	PortionConfidence     string    `json:"portion_confidence"`
}

var answerKeys = []string{"result", "items", "clarifications"}
var itemKeys = []string{"label", "kind", "quantity", "unit", "assumptions", "alternatives", "recognition_confidence", "portion_confidence"}

// ParseAnswer validates the entire response and normalizes its free text.
func ParseAnswer(raw []byte) (Answer, FailureReason) {
	var wire wireAnswer
	if !utf8.Valid(raw) || !decodeExact(raw, &wire, answerKeys) || slices.Contains(wire.Clarifications, nil) {
		return Answer{}, FailureInvalidAnswer
	}
	switch wire.Result {
	case "food", "no_food", "unclear":
	default:
		return Answer{}, FailureInvalidAnswer
	}
	items := make([]wireItem, len(wire.Items))
	for i, rawItem := range wire.Items {
		item := &items[i]
		if !decodeExact(rawItem, item, itemKeys) || !item.schemaValues() {
			return Answer{}, FailureInvalidAnswer
		}
	}
	if len(items) > 50 || (wire.Result != "unclear" && (wire.Result == "food") != (len(items) > 0)) {
		return Answer{}, FailureInvalidAnswer
	}

	clarifications, ok := normalizeTexts(wire.Clarifications)
	if !ok {
		return Answer{}, FailureInvalidAnswer
	}
	answer := Answer{Result: wire.Result, Items: make([]Item, 0, len(items)), Clarifications: clarifications}
	for _, item := range items {
		validated, ok := item.validate()
		if !ok {
			return Answer{}, FailureInvalidAnswer
		}
		answer.Items = append(answer.Items, validated)
	}
	if wire.Result == "unclear" {
		return Answer{}, FailureUnclear
	}
	return answer, ""
}

func (item wireItem) schemaValues() bool {
	return (item.Kind == "food" || item.Kind == "drink") && slices.Contains(allowedUnits[:], item.Unit) &&
		isConfidence(item.RecognitionConfidence) && isConfidence(item.PortionConfidence) &&
		!slices.Contains(item.Assumptions, nil) && !slices.Contains(item.Alternatives, nil)
}

func isConfidence(s string) bool { return s == "low" || s == "medium" || s == "high" }

func (item wireItem) validate() (Item, bool) {
	label, validLabel := normalizeText(item.Label, 80)
	if !validLabel || label == "" || item.Quantity <= 0 || math.IsNaN(item.Quantity) || math.IsInf(item.Quantity, 0) {
		return Item{}, false
	}
	if (isMass(item.Unit) || isEnergyWord(item.Unit)) && isNutrientOnlyLabel(label) {
		return Item{}, false
	}
	assumptions, validAssumptions := normalizeTexts(item.Assumptions)
	alternatives, validAlternatives := normalizeTexts(item.Alternatives)
	if !validAssumptions || !validAlternatives || !slices.Contains(allowedUnits[:], item.Unit) {
		return Item{}, false
	}
	out := Item{
		Label: label, Kind: item.Kind, Quantity: &item.Quantity, Unit: &item.Unit,
		Assumptions: assumptions, Alternatives: alternatives,
		RecognitionConfidence: item.RecognitionConfidence, PortionConfidence: item.PortionConfidence,
	}
	if item.Kind == "drink" {
		switch item.Unit {
		case "ml", "l", "glass", "cup":
		default:
			out.Quantity, out.Unit = nil, nil
		}
	}
	return out, true
}

func normalizeTexts(raw []*string) ([]string, bool) {
	if len(raw) > 5 {
		return nil, false
	}
	out := make([]string, len(raw))
	for i, text := range raw {
		s, ok := normalizeText(*text, 120)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func normalizeText(text string, limit int) (string, bool) {
	text = norm.NFKC.String(text)
	ok := utf8.RuneCountInString(text) <= limit &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) &&
		!HasNutrient(text)
	return text, ok
}

// decodeExact checks presence, spelling, uniqueness and non-null values before
// decoding the object. encoding/json alone accepts case variants and duplicate keys.
func decodeExact(raw []byte, dst any, keys []string) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return false
	}
	var seen uint
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return false
		}
		key, ok := token.(string)
		index := slices.Index(keys, key)
		if !ok || index < 0 || seen&(1<<index) != 0 {
			return false
		}
		seen |= 1 << index
		var field json.RawMessage
		if err := d.Decode(&field); err != nil || bytes.Equal(field, []byte("null")) {
			return false
		}
	}
	token, err = d.Token()
	if err != nil || token != json.Delim('}') || seen != (1<<len(keys))-1 {
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		return false
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil
}
