package model

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// D477: PublicGap counts a scan only when neither the public catalog nor the account's own links answer it, and the
// internal OwnLinked flag never reaches the wire.
func TestFoodBarcodeResultPublicGap(t *testing.T) {
	public := []FoodSummary{{ID: uuid.New(), Name: "Milch 1,5 %"}}
	for _, tc := range []struct {
		name string
		r    FoodBarcodeResult
		gap  bool
	}{
		{"unknown", FoodBarcodeResult{Matches: []FoodSummary{}}, true},
		{"own link only", FoodBarcodeResult{Matches: []FoodSummary{}, OwnLinked: true}, false},
		{"own link, include_own false", FoodBarcodeResult{Matches: []FoodSummary{}, OwnLinked: true, OwnMatches: nil}, false},
		{"public", FoodBarcodeResult{Matches: public}, false},
		{"public and own", FoodBarcodeResult{Matches: public, OwnLinked: true}, false},
	} {
		if got := tc.r.PublicGap(); got != tc.gap {
			t.Errorf("%s: PublicGap = %t, want %t", tc.name, got, tc.gap)
		}
	}
	body, err := json.Marshal(FoodBarcodeResult{GTIN: "04099999123452", Matches: []FoodSummary{}, OwnLinked: true})
	if err != nil || string(body) != `{"gtin":"04099999123452","matches":[],"conflicted":false,"truncated":false}` {
		t.Fatalf("include_own false with an own link: %s %v", body, err)
	}
	body, err = json.Marshal(FoodBarcodeResult{GTIN: "04099999123452", Matches: []FoodSummary{}, OwnMatches: []FoodBarcodeOwnMatch{}})
	if err != nil || string(body) != `{"gtin":"04099999123452","matches":[],"conflicted":false,"truncated":false,"own_matches":[]}` {
		t.Fatalf("include_own true without links: %s %v", body, err)
	}
}
