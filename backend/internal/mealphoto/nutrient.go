package mealphoto

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const germanOnes = "ein|zwei|drei|vier|fünf|sechs|sieben|acht|neun"
const germanTens = "zwanzig|dreissig|vierzig|fünfzig|sechzig|siebzig|achtzig|neunzig"
const germanTeens = "zehn|elf|zwölf|dreizehn|vierzehn|fünfzehn|sechzehn|siebzehn|achtzehn|neunzehn"
const germanUnderHundred = "eins|" + germanOnes + "|" + germanTeens + "|(?:(?:" + germanOnes + ")und)?(?:" + germanTens + ")"

var germanNumber = regexp.MustCompile(
	"^(?:null|eine[mnr]?|" + germanUnderHundred + "|(?:" + germanOnes + ")?hundert(?:(?:und)?(?:" + germanUnderHundred + "))?)$",
)

// HasNutrient reports whether text contains an energy word, a nutrient with
// a mass amount, or a bread or carbohydrate exchange amount.
func HasNutrient(text string) bool {
	words := nutrientTokens(cases.Fold().String(norm.NFKC.String(text)))
	for i, word := range words {
		if isEnergyWord(word) {
			return true
		}
		switch word {
		case "be", "ke":
			if i > 0 && isNumber(words[i-1]) {
				return true
			}
		default:
			if isNutrientWord(word) && (massBefore(words[:i]) || massAfter(words[i+1:])) {
				return true
			}
			if i > 0 && isNumber(words[i-1]) && isJoinedMassNutrient(word) {
				return true
			}
		}
	}
	return false
}

// isNutrientOnlyLabel matches a whole label, allowing nutrition-label qualifiers.
func isNutrientOnlyLabel(label string) bool {
	folded := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, norm.NFD.String(cases.Fold().String(label)))
	words := nutrientTokens(folded)
	qualified := len(words) > 1
	if qualified && words[len(words)-1] == "gesamt" {
		words = words[:len(words)-1]
	}
	for len(words) > 1 && isNutrientQualifier(words[0]) {
		words = words[1:]
	}
	name := strings.Join(words, " ")
	switch name {
	case "sugar", "zucker", "salt", "salz":
		return qualified // The plain words can name ingredients.
	case "energy", "energie", "fatty acid", "fatty acids":
		return true
	default:
		return isNutrientWord(name) || isEnergyWord(name)
	}
}

func isNutrientQualifier(word string) bool {
	switch word {
	case "total", "net", "dietary", "saturated", "unsaturated", "monounsaturated", "polyunsaturated", "trans", "added",
		"gesamt", "davon", "gesattigte", "gesattigtes", "ungesattigte", "ungesattigtes",
		"zugesetzt", "zugesetzte", "zugesetzter", "zugesetztes":
		return true
	}
	return false
}

func isEnergyWord(word string) bool {
	switch word {
	case "kcal", "kj", "cal", "kalorie", "kalorien", "kilokalorie", "kilokalorien",
		"calorie", "calories", "kilocalorie", "kilocalories", "joule", "joules", "kilojoule", "kilojoules", "brennwert":
		return true
	}
	return false
}

func isNutrientWord(word string) bool {
	switch word {
	case "protein", "proteins", "proteine", "eiweiss", "eiweisse", "fat", "fats", "fett", "fette", "gesamtfett",
		"fettsäure", "fettsäuren", "fettsaure", "fettsauren", "fettsaeure", "fettsaeuren",
		"carb", "carbs", "carbohydrate", "carbohydrates", "kohlenhydrat", "kohlenhydrate", "kh",
		"sugar", "sugars", "zucker", "gesamtzucker", "fibre", "fibres", "fiber", "fibers", "ballaststoff", "ballaststoffe",
		"salt", "salz", "sodium", "natrium", "macro", "macros", "macronutrient", "macronutrients", "makro", "makros",
		"makronährstoff", "makronährstoffe", "makronahrstoff", "makronahrstoffe":
		return true
	}
	return false
}

// isJoinedMassNutrient recognizes the unit and nutrient in text like "20gprotein".
func isJoinedMassNutrient(word string) bool {
	for i := range word {
		if isMass(word[:i]) && isNutrientWord(word[i:]) {
			return true
		}
	}
	return false
}

func massBefore(words []string) bool {
	n := len(words)
	if n > 0 && words[n-1] == "of" {
		n--
	}
	return n >= 2 && isMass(words[n-1]) && isNumber(words[n-2])
}

func massAfter(words []string) bool {
	if len(words) < 2 || !isNumber(words[0]) {
		return false
	}
	for i := 1; i < len(words); i++ {
		if isMass(words[i]) {
			return true
		}
		if isNumber(words[i]) {
			continue
		}
		switch words[i] {
		case "and", "und", "point", "komma":
			if i+1 < len(words) && isNumber(words[i+1]) {
				continue
			}
		}
		return false
	}
	return false
}

func isMass(word string) bool {
	switch word {
	case "g", "mg", "μg", "µg", "gramm", "gram", "grams":
		return true
	}
	return false
}

func isNumber(word string) bool {
	if strings.IndexFunc(word, func(r rune) bool {
		return !unicode.IsDigit(r) && r != '.' && r != ','
	}) < 0 {
		return true // Tokens with decimal punctuation always contain digits.
	}
	switch word {
	case "zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
		"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen",
		"twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety", "hundred":
		return true
	}
	return germanNumber.MatchString(word)
}

func nutrientTokens(text string) []string {
	runes := []rune(text)
	var words []string
	start := 0
	for i, r := range runes {
		letter, digit := unicode.IsLetter(r), unicode.IsDigit(r)
		decimal := (r == ',' || r == '.') && i > 0 && i+1 < len(runes) &&
			unicode.IsDigit(runes[i-1]) && unicode.IsDigit(runes[i+1])
		if letter || digit || decimal {
			if i > start && (letter && unicode.IsDigit(runes[i-1]) || digit && unicode.IsLetter(runes[i-1])) {
				words = append(words, string(runes[start:i]))
				start = i
			}
			continue
		}
		if start < i {
			words = append(words, string(runes[start:i]))
		}
		start = i + 1
	}
	if start < len(runes) {
		words = append(words, string(runes[start:]))
	}
	return words
}
