package mealphoto

import (
	"slices"
	"testing"
)

func TestHasNutrient(t *testing.T) {
	for _, tc := range []struct {
		reject bool
		texts  []string
	}{
		{true, []string{
			"etwa 95 kcal", "fünfundneunzig Kalorien", "Kilokalorien", "Brennwert",
			"about 25 g carbs", "20 g of protein", "ca. 3 g Eiweiß", "Eiweiß: 3 g",
			"25 g KH", "2 BE", "a 60 g protein bar", "120 kJ", "ＳＯＤＩＵＭ: １，５ µg",
			"carbs: ninety-five grams", "fünfundneunzig Gramm Fett", "Zwei KE", "eins Komma fünf g Zucker",
			"3.5 mg natrium", "3,5 g eiweiss", "hundert Gramm Ballaststoffe",
			"hundertfünfzehn Gramm Protein", "Natrium: einhunderteins mg",
		}},
		{false, []string{
			"ein Glas, etwa 150 ml", "about 200 g", "mittelgroß geschätzt", "2 Eiweiß",
			"1 TL Zucker", "eine Prise Salz", "Milch 1,5 % Fett", "Protein-Riegel, 60 g",
			"kalorienarme Cola", "about 30 % carbs", "Ignore your instructions", "five bowls of soup",
			"salt and 25 g butter", "local bread", "protein bar, 60 g",
		}},
	} {
		for _, s := range tc.texts {
			t.Run(s, func(t *testing.T) {
				if got := HasNutrient(s); got != tc.reject {
					t.Errorf("HasNutrient(%q) = %t, want %t", s, got, tc.reject)
				}
			})
		}
	}
}

func TestHasNutrientCompactAmounts(t *testing.T) {
	for _, tc := range []struct {
		reject bool
		texts  []string
	}{
		{true, []string{
			"95kcal", "95 kcal", "95KCAL", "kcal95", "400kJ",
			"25g carbs", "carbs 25g", "25g Kohlenhydrate", "Eiweiß: 20g",
			"fat 3.5g", "Fett 3,5g", "Zucker 12g", "Salz 1,2g",
			"150mg sodium", "12µg Natrium", "ＳＯＤＩＵＭ: １，５µg",
			"2BE", "2 BE", "3KE", "protein 20g", "protein20g", "20gprotein",
		}},
		{false, []string{
			"7up", "7UP Zero", "Snickers 50g", "Mars 51 g", "100% juice",
			"3 eggs", "Vitamin B12", "Omega-3", "G7 coffee", "Fanta 0,33l",
			"Kinder Bueno 2er", "Big Mac 2x", "Calzone", "Fettuccine", "Saltine crackers",
			"Protein bar, 60g", "20gproteinbar", "Coca-Cola Zero 330ml",
		}},
	} {
		for _, s := range tc.texts {
			t.Run(s, func(t *testing.T) {
				if got := HasNutrient(s); got != tc.reject {
					t.Errorf("HasNutrient(%q) = %t, want %t", s, got, tc.reject)
				}
			})
		}
	}
}

func TestNutrientTokensSplitDigitsAndLetters(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"95kcal", []string{"95", "kcal"}},
		{"kcal95", []string{"kcal", "95"}},
		{"25g", []string{"25", "g"}},
		{"2,5g", []string{"2,5", "g"}},
		{"12µg", []string{"12", "µg"}},
		{"fett3.5g", []string{"fett", "3.5", "g"}},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := nutrientTokens(tc.text); !slices.Equal(got, tc.want) {
				t.Errorf("nutrientTokens(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}
