package mealphoto

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSystemPromptV3(t *testing.T) {
	const want = "2aa85df4fd6ebf51ef3c7ea1ff1f03c2053bc165a545a2ecc1f2b22a112dddb6"
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(SystemPrompt))); got != want {
		t.Errorf("system prompt SHA-256 = %s, want %s", got, want)
	}
}

func TestUserHint(t *testing.T) {
	for _, tc := range []struct{ market, want string }{
		{"DE", "Language: de-DE. Market: DE. Name the foods in this photo."},
		{"", "Language: de-DE. Name the foods in this photo."},
	} {
		if got := UserHint("de-DE", tc.market); got != tc.want {
			t.Errorf("UserHint with market %q = %q, want %q", tc.market, got, tc.want)
		}
	}
}

func TestSchema(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(Schema), &schema); err != nil {
		t.Fatal(err)
	}
	checkSchemaNode(t, schema)
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema has no top-level properties")
	}
	assertEnum(t, props["result"], []string{"food", "no_food", "unclear"})
	item := props["items"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	assertEnum(t, item["kind"], []string{"food", "drink"})
	assertEnum(t, item["recognition_confidence"], []string{"low", "medium", "high"})
	assertEnum(t, item["portion_confidence"], []string{"low", "medium", "high"})
	assertEnum(t, item["unit"], Units)
	assertEnum(t, item["unit"], []string{"g", "ml", "l", "glass", "cup", "piece", "slice", "tbsp", "tsp", "bowl", "plate", "portion"})
}

func checkSchemaNode(t *testing.T, node map[string]any) {
	t.Helper()
	for key := range node {
		switch key {
		case "type", "enum", "properties", "required", "additionalProperties", "items":
		default:
			t.Errorf("unsupported schema keyword %q", key)
		}
	}
	switch node["type"] {
	case "object":
		properties := node["properties"].(map[string]any)
		required := node["required"].([]any)
		if node["additionalProperties"] != false || len(required) != len(properties) {
			t.Errorf("object is open or has optional properties: %v", node)
		}
		for key, prop := range properties {
			if !slices.Contains(required, any(key)) {
				t.Errorf("optional property %s", key)
			}
			for _, nutrient := range []string{"nutrient", "energy", "kcal", "calorie", "protein", "fat", "carb", "sugar", "fibre", "fiber", "salt", "sodium"} {
				if strings.Contains(key, nutrient) {
					t.Errorf("nutrient key %s", key)
				}
			}
			checkSchemaNode(t, prop.(map[string]any))
		}
	case "array":
		checkSchemaNode(t, node["items"].(map[string]any))
	}
}

func assertEnum(t *testing.T, prop any, want []string) {
	t.Helper()
	raw := prop.(map[string]any)["enum"].([]any)
	got := make([]string, len(raw))
	for i, value := range raw {
		got[i] = value.(string)
	}
	if !slices.Equal(got, want) {
		t.Errorf("enum = %v, want %v", got, want)
	}
}
