package eval

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// No simple rule reads every percentage of a Turkish text correctly. So there
// are two readings, and each is wrong on its safe side: mayPromise finds too
// much, and offer leaves what isn't clear to a person.

const amount = `\d+(?:[.,]\d+)*`

var (
	tens  = []string{"", "on", "yirmi", "otuz", "kirk", "elli", "altmis", "yetmis", "seksen", "doksan", "yuz"}
	units = []string{"", "bir", "iki", "uc", "dort", "bes", "alti", "yedi", "sekiz", "dokuz"}

	amounts = regexp.MustCompile(amount)
	digits  = regexp.MustCompile(`\d+`)

	thousands = regexp.MustCompile(`^\d{1,3}(?:\.\d{3})+$`)
)

// mayPromise reports whether a text could promise n percent: whether n stands
// anywhere, in digits or in words, in a text with a percent sign anywhere.
func mayPromise(text, n string) bool {
	text = strings.ReplaceAll(plain(text), "yuzde", "%") // or it would be a "yüz"
	if !strings.Contains(text, "%") {
		return false
	}
	found := slices.Concat(amounts.FindAllString(text, -1), digits.FindAllString(text, -1))
	if slices.ContainsFunc(found, func(number string) bool { return canonical(number) == n }) {
		return true
	}
	value, err := strconv.Atoi(n)
	if err != nil || value < 1 || value > 100 {
		return false // nobody writes 12.5 in words
	}
	words := `\b` + tens[value/10] + `\s*` + strings.Replace(units[value%10], "dort", "dor[td]", 1)
	return regexp.MustCompile(words).MatchString(text)
}

// offer compares the percentages of a text with those of the brief: what is
// clearly wrong, and what a person has to look at. A text needs those that are
// wanted, and may have those that are allowed.
func offer(text string, wanted, allowed []string) (wrong, unclear []string) {
	clear, ends, others := percentages(text)
	for _, n := range wanted {
		if slices.Contains(others, n) {
			unclear = append(unclear, "is "+n+" meant as a percentage?")
		} else if !slices.Contains(clear, n) && !slices.Contains(ends, n) {
			wrong = append(wrong, "%"+n+" is missing")
		}
	}
	expected := slices.Concat(wanted, allowed)
	for _, n := range clear {
		if !slices.Contains(expected, n) {
			wrong = append(wrong, "%"+n+" isn't what the brief offers")
		}
	}
	for _, n := range slices.Concat(ends, others) {
		if !slices.Contains(expected, n) {
			unclear = append(unclear, "could "+n+" be a percentage?")
		}
	}
	return wrong, unclear
}

// promised lists the percentages of a brief, or of an item in a case.
func promised(text string) []string {
	clear, ends, _ := percentages(text)
	return slices.Concat(clear, ends)
}

var (
	// A number in words, with its ending ("doksana", "yirmisine", "beştir") and a
	// sign in front of it.
	inWords = regexp.MustCompile(`((?:\byuzde|%) ?[-+:]? ?)?\b(?:(` + ten + `)(?: ?(` + unit + `))?|(yuz|` + unit + `))` +
		`((?:l[iu][kg])?(?:l[ae]r)?(?:[sy]?[iu])?(?:n?[iu]n|[ny]?[ae]|n?[dt][ae]n?|y?l[ae])?(?:[dt][iu]r?|y?m[iu]s|s?[ae]r)?)\b`)
	ten  = strings.Join(tens[1:10], "|")
	unit = strings.Join(units[1:], "|") + "|dord"

	// The word right behind "yüzde" is a number whatever follows it. A second one
	// isn't: "yüzde yirmi ucuz" is no 23.
	anyEnding = regexp.MustCompile(`(\byuzde ?[-+:]? ?(?:(?:` + ten + `)(?:` + unit + `)?|yuz|` + unit + `))([a-z]*)`)

	sign = regexp.MustCompile(`%|\byuzde(?:\b|\d)`)

	// These put a "<" before a number that a sign clearly belongs to, or a ">"
	// behind it. In "10%20" and "10 % 20" it could be either, so nothing changes.
	attach = []struct {
		pattern *regexp.Regexp
		with    string
	}{
		{regexp.MustCompile(`\byuzde(\d)`), "yuzde $1"},
		{regexp.MustCompile(`\b[a-z]+\d\w*`), "code"}, // X200 isn't a number
		{regexp.MustCompile(`\byuzde ?[-+:]? ?(\d)`), "<$1"},
		{regexp.MustCompile(`(\d) %(\d)`), "$1 <$2"},                 // 2027 %20
		{regexp.MustCompile(`(\d)% `), "$1> "},                       // 30% 2027
		{regexp.MustCompile(`(\d) ?%( ?[^\d ]|$)`), "$1>$2"},         // 30 % indirim
		{regexp.MustCompile(`(^|[^\d ] ?)% ?[-+:]? ?(\d)`), "$1<$2"}, // indirim: % 30
		// "25-35 yaş arası", but neither "%20 yaş günü" nor "yaşam"
		{regexp.MustCompile(`(^|[^<\d.,])` + amount + `(?:` + joint + amount + `)?(?:'[a-z]+)? ?yas(?:[ai]|i[a-z]+|lar[a-z]*|ta[a-z]*)?\b`), "$1age"},
	}
	clearly = regexp.MustCompile(`<(` + amount + `)|(` + amount + `)>`)

	// The other end of a range: "20-30", "20 ile 30", "20'den 30'a".
	joint   = `(?:'?[a-z]* ?(?:[-‐–—−~]|\bila\b|\bile\b) ?|'?[a-z]*[dt][ae]n )`
	inRange = regexp.MustCompile(`<` + amount + joint + `(` + amount + `)|(` + amount + `)` + joint + amount + `>`)
)

// percentages lists the numbers of a text that has a percent sign, each once:
// those that clearly belong to a sign, the other ends of a range, as 30 in
// "%20-30", and the others up to 100, which could be meant as a percentage.
func percentages(text string) (clear, ends, others []string) {
	text = strings.ReplaceAll(plain(text), "’", "'")
	if !sign.MatchString(text) {
		return nil, nil, nil
	}
	text = anyEnding.ReplaceAllStringFunc(text, func(words string) string {
		m := anyEnding.FindStringSubmatch(words)
		return strings.TrimSuffix(m[1]+"'"+m[2], "'") // as in 20'dir
	})
	text = inWords.ReplaceAllStringFunc(text, toDigits)
	for _, a := range attach {
		text = a.pattern.ReplaceAllString(text, a.with)
	}
	add := func(to *[]string, number string) {
		if n := canonical(number); !slices.Contains(slices.Concat(clear, ends, others), n) {
			*to = append(*to, n)
		}
	}
	for _, m := range clearly.FindAllStringSubmatch(text, -1) {
		add(&clear, m[1]+m[2])
	}
	for _, m := range inRange.FindAllStringSubmatch(text, -1) {
		add(&ends, m[1]+m[2])
	}
	for _, number := range amounts.FindAllString(text, -1) {
		if value, _ := strconv.ParseFloat(canonical(number), 64); value > 0 && value <= 100 {
			add(&others, number)
		}
	}
	return clear, ends, others
}

// toDigits writes "yirmi beşe" as "25'e". Some numbers are other words as well:
// "bir" (a), "ona" (to them), "yüzünü" (your face), "altında" (below). They only
// count behind a sign, and "doksan bir" is 90 or 91.
func toDigits(words string) string {
	m := inWords.FindStringSubmatch(words)
	sign, ten, small, alone, ending := m[1], m[2], strings.Replace(m[3], "dord", "dort", 1), strings.Replace(m[4], "dord", "dort", 1), m[5]
	other := func(word string) bool {
		return word == "bir" || (word == "on" || word == "yuz") && ending != "" || word == "alti" && strings.HasPrefix(ending, "n")
	}
	value := 10*max(slices.Index(tens, ten+alone), 0) + max(slices.Index(units, small+alone), 0)
	switch {
	case small == "" && sign == "" && other(ten+alone):
		return words
	case other(small):
		return sign + strconv.Itoa(value-slices.Index(units, small)) + " " + strconv.Itoa(value)
	case ending != "":
		ending = "'" + ending
	}
	return sign + strconv.Itoa(value) + ending
}

// canonical writes "020", "20,0" and "20.00" as "20", and "20.000" as "20000".
func canonical(number string) string {
	if thousands.MatchString(number) {
		number = strings.ReplaceAll(number, ".", "")
	}
	number = strings.TrimLeft(strings.ReplaceAll(number, ",", "."), "0")
	if strings.Contains(number, ".") {
		number = strings.TrimRight(strings.TrimRight(number, "0"), ".")
	}
	if number == "" || number[0] == '.' {
		number = "0" + number
	}
	return number
}
