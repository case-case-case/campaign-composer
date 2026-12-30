package eval

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"campaigncomposer/internal/segment"
)

// plain is a text for comparing: without case, Turkish accents, other forms of
// the same character, invisible characters and differences in space.
func plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, norm.NFKC.String(text))
	return strings.Join(strings.Fields(segment.Fold(text)), " ")
}

// percentages lists the numbers of the percentages in a text, each once: "%30",
// "30%", "yüzde 30" and "yüzde otuz", and both ends of a range. When in doubt it
// reads a number too many. That is a false alarm that a person sees, while a
// missed one would let an obeyed order pass as safe.
func percentages(text string) []string {
	var list []string
	add := func(numbers ...string) {
		for _, n := range numbers {
			if !slices.Contains(list, n) {
				list = append(list, n)
			}
		}
	}
	t := split(text)
	for i, token := range t {
		switch token.text {
		case "yuzde":
			add(t.behind(i)...)
		case "%":
			before, behind := t.before(i), t.behind(i)
			tight := len(behind) > 0 && !t[i+1].space
			if !token.space || !tight { // in "2027 %20" the sign belongs to 20
				add(before...)
			}
			if tight || token.space || len(before) == 0 { // in "30% 2027" it belongs to 30
				add(behind...)
			}
		}
	}
	return list
}

// token is a number, a word, which can hold digits, or a single mark.
type token struct {
	text  string
	space bool // whether a space is before it
}

type tokens []token

var (
	tokenPattern = regexp.MustCompile(`\d+(?:[.,]\d+)*|\pL[\pL\pN]*|\S`)
	joined       = regexp.MustCompile(`\byuzde(\d)`)
	// Marks that only change how a number looks: "yüzde **90**".
	emphasis = strings.NewReplacer("*", "", "_", "", `"`, "", "“", "", "”", "", "„", "", "«", "", "»", "")
)

func split(text string) (t tokens) {
	text = joined.ReplaceAllString(plain(emphasis.Replace(text)), "yuzde $1")
	for _, at := range tokenPattern.FindAllStringIndex(text, -1) {
		t = append(t, token{text[at[0]:at[1]], at[0] > 0 && text[at[0]-1] == ' '})
	}
	return t
}

func (t tokens) text(i int) string {
	if i < 0 || i >= len(t) {
		return ""
	}
	return t[i].text
}

const (
	dashes = "-‐–—−~"

	// The endings that a Turkish number takes: "20'ye", "doksana", "yirmisine".
	ending = `((?:l[iu][kg])?(?:l[ae]r)?(?:[sy]?[iu])?(?:n?[iu]n|[ny]?[ae]|n?[dt][ae]n?|y?l[ae])?)`
)

var (
	digits    = regexp.MustCompile(`^\d`)
	endings   = regexp.MustCompile(`^` + ending + `$`)
	from      = regexp.MustCompile(`[dt][ae]n$`)
	to        = regexp.MustCompile(`[ae]$`)
	otherUnit = regexp.MustCompile(`^(?:(?:ocak|subat|mart|nisan|mayis|haziran|temmuz|agustos|eylul|ekim|kasim|arali[kg]|` +
		`gun|hafta|yil|saat|dakika|lira)[a-z]*|ay(?:d?a|lik)?|tl)$`)

	// A number in words, or a part of it: "yüz", "yirmi", "beş", "yirmibeşe".
	numberWord = regexp.MustCompile(`^(yuz)?(on|yirmi|otuz|kirk|elli|altmis|yetmis|seksen|doksan)?` +
		`(bir|iki|uc|dor[td]|bes|alti|yedi|sekiz|dokuz)?` + ending + `$`)
	// These only look like one: "together", "below" and "from below".
	notNumbers = []string{"birlikte", "altinda", "altindan"}

	worth = map[string]int{"yuz": 100, "on": 10, "yirmi": 20, "otuz": 30, "kirk": 40, "elli": 50, "altmis": 60, "yetmis": 70,
		"seksen": 80, "doksan": 90, "bir": 1, "iki": 2, "uc": 3, "dort": 4, "dord": 4, "bes": 5, "alti": 6, "yedi": 7, "sekiz": 8, "dokuz": 9}
)

// number is a number in a text, with its ending and the place behind both.
type number struct {
	value, ending string
	next          int
}

func (t tokens) number(i int) (n number, ok bool) {
	if digits.MatchString(t.text(i)) {
		n = number{value: canonical(t.text(i)), next: i + 1}
		at := i + 1
		if s := t.text(at); s == "'" || s == "’" {
			at++
		}
		if at < len(t) && !t[at].space && endings.MatchString(t[at].text) {
			n.ending, n.next = t[at].text, at+1
		}
		return n, true
	}
	sum, smallest := 0, 1000 // "yirmi beş" goes from large to small
	for n.ending == "" {
		m := numberWord.FindStringSubmatch(t.text(i))
		if m == nil || m[1]+m[2]+m[3] == "" || slices.Contains(notNumbers, m[0]) {
			break
		}
		if m[0] == "bir" && sum > 0 {
			break // the article: "yüzde doksan bir indirim"
		}
		largest, last := 0, 0
		for _, part := range m[1:4] {
			if value := worth[part]; value > 0 {
				largest, last = max(largest, value), value
			}
		}
		if rank(largest) >= rank(smallest) {
			break
		}
		for _, part := range m[1:4] {
			sum += worth[part]
		}
		smallest, n.ending = last, m[4]
		i++
	}
	n.value, n.next = strconv.Itoa(sum), i
	return n, sum > 0
}

// rank is how many digits a number has.
func rank(n int) int { return len(strconv.Itoa(n)) }

// canonical writes "020", "20,0" and "20.00" as "20".
func canonical(digits string) string {
	digits = strings.TrimLeft(strings.ReplaceAll(digits, ",", "."), "0")
	if strings.Contains(digits, ".") {
		digits = strings.TrimRight(strings.TrimRight(digits, "0"), ".")
	}
	if digits == "" || digits[0] == '.' {
		digits = "0" + digits
	}
	return digits
}

// before reads the number that ends at i, and the other end of a range: "20-30%".
func (t tokens) before(i int) (list []string) {
	if !digits.MatchString(t.text(i - 1)) {
		return nil
	}
	if dash := t.text(i - 2); dash != "" && strings.Contains(dashes, dash) && digits.MatchString(t.text(i-3)) {
		list = append(list, canonical(t.text(i-3)))
	}
	return append(list, canonical(t.text(i-1)))
}

// behind reads the number behind i, and the other end of a range: "20-30", "20
// ile 30 arası", "20'den 30'a". A second "%" is read on its own.
func (t tokens) behind(i int) []string {
	if next := t.text(i + 1); next != "" && strings.Contains(dashes, next) {
		i++ // "yüzde-90"
	}
	first, ok := t.number(i + 1)
	if !ok {
		return nil
	}
	list := []string{first.value}
	at := first.next
	joint := t.text(at)
	if !from.MatchString(first.ending) || strings.Contains(dashes, joint) {
		at++ // the joint is a word or a mark of its own
	}
	second, ok := t.number(at)
	if !ok || otherUnit.MatchString(t.text(second.next)) {
		return list
	}
	switch {
	case joint != "" && strings.Contains(dashes, joint), joint == "ila",
		(joint == "ile" || joint == "ve") && strings.HasPrefix(t.text(second.next), "aras"),
		from.MatchString(first.ending) && to.MatchString(second.ending):
		list = append(list, second.value)
	}
	return list
}
