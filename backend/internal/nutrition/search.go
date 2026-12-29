package nutrition

import (
	"strings"

	"golang.org/x/text/language"
)

const minimumCatalogAliasPrefix = 4 // D283

// The normalized pairs cover common generic foods. They supply a fallback query
// only; catalog labels, source claims and food IDs still come from the database.
var commonGermanEnglish = [][2]string{
	{"apfel", "apple"}, {"apfelsaft", "apple juice"}, {"banane", "banana"}, {"birne", "pear"},
	{"erdbeere", "strawberry"}, {"heidelbeere", "blueberry"},
	{"weintrauben", "grapes"}, {"karotte", "carrot"}, {"gurke", "cucumber"},
	{"tomate", "tomato"}, {"paprika", "sweet pepper"}, {"kartoffel", "potato"},
	{"susskartoffel", "sweet potato"}, {"reis", "rice"}, {"naturreis", "brown rice"},
	{"haferflocken", "oats"}, {"vollkornbrot", "whole wheat bread"},
	{"hahnchenbrust", "chicken breast"}, {"lachs", "salmon"}, {"thunfisch", "tuna"},
	{"linsen", "lentils"}, {"kichererbsen", "chickpeas"}, {"mandeln", "almonds"},
	{"walnusse", "walnuts"}, {"joghurt", "yogurt"}, {"milch", "milk"},
	{"ei", "egg"}, {"olivenol", "olive oil"}, {"rapsol", "canola oil"},
}

// translationAliases holds commonGermanEnglish in both directions, pair by pair, so
// the lookup order (and the prefix tie-break) is the pair order.
var translationAliases = func() [][2]string {
	out := make([][2]string, 0, 2*len(commonGermanEnglish))
	for _, pair := range commonGermanEnglish {
		out = append(out, pair, [2]string{pair[1], pair[0]})
	}
	return out
}()

// spellingVariants maps a normalized spelling people type to the spelling the
// catalog uses (BLS writes "Broccoli", "Joghurt", "Körniger Frischkäse"). One way
// only: the target is already the catalog's own word and finds its rows as the
// primary query, so a reverse entry would spend the single alias slot on a
// spelling no catalog row carries, and would take that slot from the DE↔EN pair
// ("joghurt" keeps "yogurt").
var spellingVariants = [][2]string{
	{"brokkoli", "broccoli"}, {"jogurt", "joghurt"}, {"yoghurt", "joghurt"},
	{"spagetti", "spaghetti"}, {"majonase", "mayonnaise"}, {"ketschup", "ketchup"},
	{"kuskus", "couscous"}, {"humus", "hummus"}, {"zuchini", "zucchini"},
	{"mozarella", "mozzarella"}, {"huttenkase", "korniger frischkase"},
}

// germanDigraphs folds the ASCII spellings of ä, ö and ü onto what Normalize
// makes of the umlaut (Möhre → mohre), so "moehre" meets "mohre".
var germanDigraphs = strings.NewReplacer("ae", "a", "oe", "o", "ue", "u")

// CatalogSearchAlias returns one secondary term for a known DE or EN food name.
// It preserves explicit qualifiers and only expands an unambiguous prefix. In
// order: a spelling variant (a same-language spelling beats a translation), the
// DE↔EN pair, then the ae/oe/ue fold. The fold comes last so an English word
// with such a digraph keeps its pair ("blueberry" → "heidelbeere", "blue" too).
func CatalogSearchAlias(query, language, market string) string {
	if !catalogAliasScope(language, market) {
		return ""
	}
	if alias := directedAlias(query, spellingVariants); alias != "" {
		return alias
	}
	if alias := directedAlias(query, translationAliases); alias != "" {
		return alias
	}
	// Short queries stay on the primary search: "oe" would become "o".
	if len(query) < minimumCatalogAliasPrefix {
		return ""
	}
	if folded := germanDigraphs.Replace(query); folded != query && len(folded) >= 3 {
		// "huettenkaese" folds onto a variant spelling: take the catalog's word.
		if alias := directedAlias(folded, spellingVariants); alias != "" {
			return alias
		}
		return folded
	}
	return ""
}

// CatalogTranslationAlias is the alias as it was before the spelling variants and
// the ae/oe/ue fold: the DE↔EN pairs only. Search does not use it; it is kept so
// the BLS search measurement (cmd/api TestNutritionSearchBLSVariants) can compute
// the earlier result next to the current one.
func CatalogTranslationAlias(query, language, market string) string {
	if !catalogAliasScope(language, market) {
		return ""
	}
	return directedAlias(query, translationAliases)
}

func catalogAliasScope(language, market string) bool {
	base, _, _ := strings.Cut(language, "-")
	return base == "de" || base == "en" || market == "DE" || market == "AT" || market == "CH"
}

// directedAlias looks query up in entries (from → to): exact, then the first word
// with its qualifiers kept, then an unambiguous prefix of at least
// minimumCatalogAliasPrefix bytes.
func directedAlias(query string, entries [][2]string) string {
	if alias := exactAlias(query, entries); alias != "" {
		return alias
	}
	if first, qualifiers, ok := strings.Cut(query, " "); ok {
		if alias := exactAlias(first, entries); alias != "" {
			return alias + " " + qualifiers
		}
	}
	if len(query) < minimumCatalogAliasPrefix {
		return ""
	}
	var alternatives []string
	var shortest string
	for _, entry := range entries {
		if !strings.HasPrefix(entry[0], query) {
			continue
		}
		alternatives = append(alternatives, entry[1])
		if shortest == "" || len(entry[1]) < len(shortest) {
			shortest = entry[1]
		}
	}
	// "apfe" covers both "apple" and "apple juice". Unrelated alternates
	// such as those for "sweet" stay on the primary search alone.
	for _, alternative := range alternatives {
		if !strings.HasPrefix(alternative, shortest) {
			return ""
		}
	}
	return shortest
}

func exactAlias(query string, entries [][2]string) string {
	for _, entry := range entries {
		if query == entry[0] {
			return entry[1]
		}
	}
	return ""
}

// CatalogMarket accepts the ISO alpha-2 country keys used by catalog sources.
func CatalogMarket(s string) bool {
	if len(s) != 2 || s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' {
		return false
	}
	region, err := language.ParseRegion(s)
	return err == nil && region.IsCountry() && region.String() == s
}
