package nutrition

import "testing"

func TestCatalogSearchAlias(t *testing.T) {
	for _, tc := range []struct{ query, language, market, want string }{
		{"Apfe", "de-DE", "", "apple"},
		{"Apfels", "de", "", "apple juice"},
		{"Apfel", "de", "", "apple"},
		{"Apfelsaft", "de", "", "apple juice"},
		{"Appl", "en-US", "", "apfel"},
		{"Apple Juice", "en", "", "apfelsaft"},
		{"Hähn", "fr", "CH", "chicken breast"},
		{"Apfe", "fr", "FR", ""},
		{"Apf", "de", "DE", ""},
		{"Sweet", "en", "", ""},
		{"Quinoa", "en", "", ""},
		{"Ei", "de", "", "egg"},
		{"Karotte", "de", "DE", "carrot"},
		{"Haferflocken", "de", "DE", "oats"},
		// The catalog spelling keeps its pair, and gets no reverse variant: the table is one way.
		{"Joghurt", "de", "DE", "yogurt"},
		{"Broccoli", "de", "DE", ""},
		// The fold does not take an English word's pair.
		{"Blueberry", "en", "", "heidelbeere"},
		{"Blue", "en", "", "heidelbeere"},
		{"Apfel roh", "de", "DE", "apple roh"},
	} {
		t.Run(tc.query+"/"+tc.language, func(t *testing.T) {
			if got := CatalogSearchAlias(Normalize(tc.query), tc.language, tc.market); got != tc.want {
				t.Errorf("alias = %q, want %q", got, tc.want)
			}
		})
	}
}

// Each entry of the one-way table, and the spellings that reach it.
func TestCatalogSearchAliasSpellingVariants(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"Brokkoli", "broccoli"},
		{"Jogurt", "joghurt"},
		{"Yoghurt", "joghurt"},
		{"Spagetti", "spaghetti"},
		{"Majonase", "mayonnaise"},
		{"Ketschup", "ketchup"},
		{"Kuskus", "couscous"},
		{"Humus", "hummus"},
		{"Zuchini", "zucchini"},
		{"Mozarella", "mozzarella"},
		{"Hüttenkäse", "korniger frischkase"},
		// No entry, then the fold, which lands on an entry.
		{"Huettenkaese", "korniger frischkase"},
		// The first word with its qualifiers, as for the DE↔EN pairs.
		{"Brokkoli gekocht", "broccoli gekocht"},
		{"Jogurt 1,5 %", "joghurt 1 5"},
		// An unambiguous prefix of at least four characters.
		{"Brok", "broccoli"},
		{"Brokko", "broccoli"},
		{"Zuch", "zucchini"},
		// Under the prefix minimum.
		{"Bro", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			if got := CatalogSearchAlias(Normalize(tc.query), "de", "DE"); got != tc.want {
				t.Errorf("alias = %q, want %q", got, tc.want)
			}
		})
	}
}

// A same-language spelling beats a translation. The shipped tables share no
// term, so a test entry shows the order: "karotte" as a variant key wins over
// its pair "carrot", exactly, with qualifiers and as a prefix.
func TestCatalogSearchAliasVariantBeforeTranslation(t *testing.T) {
	shipped := spellingVariants
	t.Cleanup(func() { spellingVariants = shipped })
	spellingVariants = append(append([][2]string{}, shipped...), [2]string{"karotte", "mohre"})
	for _, tc := range []struct{ query, want string }{
		{"karotte", "mohre"},
		{"karotte roh", "mohre roh"},
		{"karo", "mohre"},
		// No variant: the pair still answers.
		{"apfel", "apple"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			if got := CatalogSearchAlias(tc.query, "de", "DE"); got != tc.want {
				t.Errorf("CatalogSearchAlias = %q, want %q", got, tc.want)
			}
			if got := CatalogTranslationAlias(tc.query, "de", "DE"); got == tc.want && tc.query != "apfel" {
				t.Errorf("CatalogTranslationAlias = %q: the variant leaked into the pre-variant alias", got)
			}
		})
	}
}

// Every DE↔EN term, and every prefix of four or more characters of it, keeps the
// alias it had before the variants: a later variant key or the fold cannot
// silently replace a translation.
func TestCatalogSearchAliasKeepsTranslations(t *testing.T) {
	for _, pair := range commonGermanEnglish {
		for _, term := range pair {
			for n := minimumCatalogAliasPrefix; n <= len(term); n++ {
				query := term[:n]
				if got, want := CatalogSearchAlias(query, "de", "DE"), CatalogTranslationAlias(query, "de", "DE"); got != want {
					t.Errorf("%q: alias %q, translation %q", query, got, want)
				}
			}
			if got, want := CatalogSearchAlias(term, "de", "DE"), CatalogTranslationAlias(term, "de", "DE"); got != want {
				t.Errorf("%q: alias %q, translation %q", term, got, want)
			}
		}
	}
}

// No shipped variant key is a DE↔EN term, so the one-way table hides no pair.
func TestSpellingVariantsHideNoTranslation(t *testing.T) {
	for _, entry := range spellingVariants {
		if alias := exactAlias(entry[0], translationAliases); alias != "" {
			t.Errorf("variant %q is also a translation term (→ %q)", entry[0], alias)
		}
		if entry[0] == entry[1] || entry[0] != Normalize(entry[0]) || entry[1] != Normalize(entry[1]) {
			t.Errorf("variant %q → %q is not a normalized change of spelling", entry[0], entry[1])
		}
	}
}

func TestCatalogSearchAliasDigraphFold(t *testing.T) {
	for _, tc := range []struct{ query, language, market, want string }{
		{"Moehre", "de", "DE", "mohre"},
		{"Muesli", "de", "DE", "musli"},
		{"Kaese", "de", "DE", "kase"},
		{"Kaese Gouda", "de", "DE", "kase gouda"},
		{"Suesskartoffel", "de", "DE", "susskartoffel"},
		// Already folded by Normalize: nothing differs, no alias.
		{"Möhre", "de", "DE", ""},
		{"Müsli", "de", "DE", ""},
		// Only from four characters, and only to a result of at least three.
		{"oe", "de", "DE", ""},
		{"Mue", "de", "DE", ""},
		{"Aloe", "de", "DE", "alo"},
		{"Moeh", "de", "DE", "moh"},
		// The language and market guard holds for the fold too.
		{"Moehre", "fr", "FR", ""},
		{"Moehre", "fr", "AT", "mohre"},
	} {
		t.Run(tc.query+"/"+tc.language+"/"+tc.market, func(t *testing.T) {
			if got := CatalogSearchAlias(Normalize(tc.query), tc.language, tc.market); got != tc.want {
				t.Errorf("alias = %q, want %q", got, tc.want)
			}
		})
	}
}

// CatalogTranslationAlias is the alias before the variants: the measurement's "before".
func TestCatalogTranslationAlias(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"brokkoli", ""},
		{"moehre", ""},
		{"muesli", ""},
		{"jogurt", ""},
		{"apfe", "apple"},
		{"karotte", "carrot"},
		{"joghurt", "yogurt"},
		{"blueberry", "heidelbeere"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			if got := CatalogTranslationAlias(tc.query, "de", "DE"); got != tc.want {
				t.Errorf("alias = %q, want %q", got, tc.want)
			}
		})
	}
	if got := CatalogTranslationAlias("apfel", "fr", "FR"); got != "" {
		t.Errorf("outside the guard: alias = %q, want none", got)
	}
}
