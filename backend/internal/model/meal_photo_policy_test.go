package model

import "testing"

func TestNamesMealPhotoAIClosesUntilPublication(t *testing.T) {
	for _, version := range []string{"", "2026-12-01", "test-policy"} {
		for _, route := range []string{MealPhotoRouteAnthropic, MealPhotoRouteVertex} {
			if NamesMealPhotoAI(version, route) {
				t.Fatalf("meal photo processing accepted unpublished policy %q for %q", version, route)
			}
		}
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
