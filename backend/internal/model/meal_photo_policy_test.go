package model

import "testing"

// Privacy 2026-12-08 is the first version that names meal photo processing (D389), on the direct Anthropic route only.
// Every earlier version, and anything that is not a published version, must stay closed on every route.
func TestNamesMealPhotoAIOnlyNamingVersions(t *testing.T) {
	for _, version := range []string{"", "2026-10-20", "2026-11-28", "2026-12-01", "test-policy", "2026-12-08 "} {
		for _, route := range []string{MealPhotoRouteAnthropic, MealPhotoRouteVertex} {
			if NamesMealPhotoAI(version, route) {
				t.Fatalf("meal photo processing accepted policy %q for %q, which does not name it", version, route)
			}
		}
	}
	if !NamesMealPhotoAI("2026-12-08", MealPhotoRouteAnthropic) {
		t.Fatal("privacy 2026-12-08 names the direct Anthropic route, but NamesMealPhotoAI refuses it")
	}
	if NamesMealPhotoAI("2026-12-08", MealPhotoRouteVertex) {
		t.Fatal("privacy 2026-12-08 names only the direct Anthropic route, but NamesMealPhotoAI accepts Vertex")
	}
}

func TestNamesMealPhotoAIMatchesProvider(t *testing.T) {
	published := mealPhotoAIPolicies
	t.Cleanup(func() { mealPhotoAIPolicies = published })
	mealPhotoAIPolicies = map[string]string{
		"direct-policy-test": MealPhotoRouteAnthropic,
		"vertex-policy-test": MealPhotoRouteVertex,
	}
	for _, tc := range []struct {
		name, version, route string
		want                 bool
	}{
		{"direct match", "direct-policy-test", MealPhotoRouteAnthropic, true},
		{"Vertex match", "vertex-policy-test", MealPhotoRouteVertex, true},
		{"other route", "direct-policy-test", MealPhotoRouteVertex, false},
		{"unlisted", "unlisted-policy-test", MealPhotoRouteAnthropic, false},
		{"empty route", "direct-policy-test", "", false},
		{"unlisted and empty", "unlisted-policy-test", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NamesMealPhotoAI(tc.version, tc.route); got != tc.want {
				t.Fatalf("NamesMealPhotoAI(%q, %q) = %t, want %t", tc.version, tc.route, got, tc.want)
			}
		})
	}
}

func TestMealPhotoAIPoliciesNameKnownProviders(t *testing.T) {
	for version, route := range mealPhotoAIPolicies {
		switch route {
		case MealPhotoRouteAnthropic, MealPhotoRouteVertex:
		default:
			t.Errorf("meal photo policy %q names unknown provider %q", version, route)
		}
	}
}
