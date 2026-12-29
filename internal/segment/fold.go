package segment

import (
	"slices"
	"strings"
	"unicode"
)

// Fold reduces a city name to a form that ignores case, surrounding space and
// Turkish accents, including the dot on i, whether an accent is part of its
// letter or a separate combining mark. It is only used for matching.
func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		switch r {
		case 'ı', 'İ':
			return 'i'
		case 'ç', 'Ç':
			return 'c'
		case 'ğ', 'Ğ':
			return 'g'
		case 'ö', 'Ö':
			return 'o'
		case 'ş', 'Ş':
			return 's'
		case 'ü', 'Ü':
			return 'u'
		}
		return unicode.ToLower(r)
	}, strings.TrimSpace(s))
}

// canonicalCities replaces each name with its spelling in Cities and drops
// repeats. A name that matches no city is kept, for Validate to report.
func canonicalCities(names []string) []string {
	var out []string
	for _, name := range names {
		if i := slices.IndexFunc(Cities, func(city string) bool { return Fold(city) == Fold(name) }); i >= 0 {
			name = Cities[i]
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
