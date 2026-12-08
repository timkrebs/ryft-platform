package nutrition

import "testing"

// Pins the server's market list as docs/API.md → NutritionRecognitionImagePost.market publishes it (the app's MR1):
// a two-letter CLDR region that is a country, in upper case. That is every assigned ISO 3166-1 alpha-2 code plus a few
// reserved ones CLDR treats as countries (UK, XK, AC, EA, IC, TA); groupings, private-use and unknown codes, lower
// case and UN M.49 numbers are refused.
func TestCatalogMarket(t *testing.T) {
	for market, want := range map[string]bool{
		"DE": true, "AT": true, "CH": true, "GB": true, "US": true,
		"UK": true, "XK": true, "AC": true, "EA": true, "IC": true, "TA": true,
		"EU": false, "QO": false, "XX": false, "ZZ": false, "AA": false,
		"de": false, "De": false, "D": false, "DEU": false, "150": false, "001": false, "": false,
	} {
		if got := CatalogMarket(market); got != want {
			t.Errorf("CatalogMarket(%q) = %t, want %t", market, got, want)
		}
	}
}
