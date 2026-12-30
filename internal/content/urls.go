package content

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"

	"campaigncomposer/internal/channel"
)

// The link search errs towards "link": a false alarm costs the marketer one
// confirmation, a miss sends a link that nobody confirmed. It reads the text one
// run of non-space characters at a time, and each step is linear.

const (
	// A link ends at a quote, or an angle bracket. An apostrophe is where a
	// Turkish suffix starts.
	quotes   = "\"'`‘’‚“”„«»‹›<>"
	sentence = ".,;:!?…"
)

// turkishWords are endings that are also common Turkish words or abbreviations,
// which a missing space turns into a "domain": "Merhaba.Ne zaman", "Tel.No". A
// bare name with one of them is ordinary text; with a path, a port, a query, a
// scheme or "www." it is a link.
var turkishWords = map[string]bool{
	"al": true, "at": true, "az": true, "et": true, "il": true, "ki": true,
	"kim": true, "ltd": true, "lu": true, "ne": true, "no": true, "su": true,
	"ve": true, "ye": true,
}

// afterNumbers are the same when only numbers stand before them: "2.si",
// "1.500.TL". The other suffixes, such as "cü", are no endings.
var afterNumbers = map[string]bool{"ci": true, "cu": true, "si": true, "tl": true}

var (
	// "Cad.No:12", "Sk.No:5/3" and "Tel.No:0212" have a number, not a port.
	numberAfterNo = regexp.MustCompile(`^:(?:\d{1,3}|0\d+)(?:[-/](?:\d{1,3}|\p{L}))?(?:[,;!)\p{So}]|\.?$)`)
	scheme        = regexp.MustCompile(`(?i)^https?://`)
	linkStart     = regexp.MustCompile(`(?i)https?://|www\.`)
	emailAddress  = regexp.MustCompile(`^[\p{L}\p{M}\p{N}._%+-]+@(?:[\p{L}\p{M}\p{N}-]+\.)+\p{L}{2,}$`)
)

// link is a URL as it stands in the text, the copy it is compared by, and its
// place in the text.
type link struct {
	written, compared string
	start, end        int
}

// ForeignURLs lists the URLs in the enabled channels that the brief doesn't
// have, each once, as first written.
func ForeignURLs(brief string, d Draft, channels []channel.Channel) []string {
	inBrief := map[string]bool{}
	for _, l := range links(brief, false) {
		inBrief[urlKey(l.compared)] = true
	}
	var foreign []string
	seen := map[string]bool{}
	for _, f := range fields(d, channels) {
		for _, l := range links(f.text, false) {
			key := urlKey(l.compared)
			// A host with a variable differs from person to person, so the
			// brief can't vouch for it.
			host, _ := splitHost(key)
			if seen[key] || inBrief[key] && !strings.Contains(host, "{{") {
				continue
			}
			seen[key] = true
			foreign = append(foreign, l.written)
		}
	}
	return foreign
}

// links finds the links in text, in order. A name of a person has no missing
// spaces, so a Turkish word doesn't excuse anything there.
func links(text string, name bool) []link {
	found := search(text, name, unicode.IsSpace)
	// An invisible character doesn't cut a link in two. But it can also stand
	// between a link and the next word: "evil.com", U+200B, "hemen".
	if !strings.ContainsFunc(text, invisible) {
		return found
	}
	var all []link
	for _, l := range search(text, name, func(r rune) bool { return unicode.IsSpace(r) || invisible(r) }) {
		for len(found) > 0 && found[0].end <= l.start {
			all, found = append(all, found[0]), found[1:]
		}
		if len(found) == 0 || l.end <= found[0].start {
			all = append(all, l)
		}
	}
	return append(all, found...)
}

// search finds the links in each run of characters between two breaks.
func search(text string, name bool, isBreak func(rune) bool) []link {
	var found []link
	offset := 0
	for _, run := range strings.FieldsFunc(text, isBreak) {
		offset += strings.Index(text[offset:], run)
		compared, from, to := fold(run)
		// A quote before an "@" doesn't end anything: in "x.co'@other.com"
		// the host is other.com, and x.co is only a user name.
		lastAt := strings.LastIndexByte(compared, '@')
		for start := 0; start < len(compared); {
			end, next := len(compared), len(compared)
			after := max(start, lastAt+1)
			if i := strings.IndexAny(compared[after:], quotes); i >= 0 {
				_, size := utf8.DecodeRuneInString(compared[after+i:])
				end, next = after+i, after+i+size
			}
			if i, j, ok := findLink(compared[start:end], name); ok {
				i, j = i+start, j+start
				first, last := from[i], to[j-1]
				found = append(found, link{written: run[first:last], compared: compared[i:j],
					start: offset + first, end: offset + last})
			}
			start = next
		}
		offset += len(run)
	}
	return found
}

// fold returns the copy of run that is searched and compared, with look-alikes
// such as full-width letters and ideographic dots made plain, and without the
// characters that don't show. Byte i of the copy comes from run[from[i]:to[i]].
func fold(run string) (compared string, from, to []int) {
	var b strings.Builder
	for start := 0; start < len(run); {
		n := norm.NFKC.NextBoundaryInString(run[start:], true)
		if n <= 0 {
			n = len(run) - start
		}
		original := run[start : start+n]
		part := norm.NFKC.String(original)
		// "™" would become the letters "TM" and join the name before it.
		if r, _ := utf8.DecodeRuneInString(original); unicode.Is(unicode.No, r) ||
			unicode.IsSymbol(r) && utf8.RuneCountInString(part) > 1 {
			part = original
		}
		part = strings.Map(func(r rune) rune {
			switch {
			case invisible(r):
				return -1
			case r == '。':
				return '.'
			}
			return r
		}, part)
		b.WriteString(part)
		for range len(part) {
			from, to = append(from, start), append(to, start+n)
		}
		start += n
	}
	return b.String(), from, to
}

// findLink looks for a link in a piece of a run. A link starts at "http://",
// "https://", "www." or a domain name, and goes to the end of the piece.
func findLink(piece string, name bool) (start, end int, ok bool) {
	start, prefix := len(piece), 0
	if m := linkStart.FindStringIndex(piece); m != nil {
		start, prefix = m[0], m[1]-m[0]
	}
	// An email address by itself is not a link.
	address := strings.TrimLeftFunc(piece, func(r rune) bool {
		return strings.ContainsRune(quotes+"([{", r) || decoration(r)
	})
	if !emailAddress.MatchString(trimEnd(address)) {
		if i := findDomain(piece[:start], name); i >= 0 {
			start, prefix = i, 0
		}
	}
	link := trimEnd(piece[start:])
	// Without a path, a final "-" or "_" isn't part of the address.
	if !strings.ContainsAny(link, "/?#") {
		link = strings.TrimRight(link, "-_"+sentence)
	}
	// Nothing after "https://" or "www." is not a link.
	return start, start + len(link), len(link) > prefix
}

// decoration reports whether r is an emoji or a sign such as "®", which isn't
// part of the address it touches.
func decoration(r rune) bool {
	return unicode.In(r, unicode.So, unicode.Sk)
}

// trimEnd drops the punctuation and emojis around the end of a link. A closing
// bracket stays if the link opened it.
func trimEnd(s string) string {
	unopened := map[rune]int{
		')': strings.Count(s, ")") - strings.Count(s, "("),
		']': strings.Count(s, "]") - strings.Count(s, "["),
		'}': strings.Count(s, "}") - strings.Count(s, "{"),
	}
	return strings.TrimRightFunc(s, func(r rune) bool {
		if unopened[r] > 0 {
			unopened[r]--
			return true
		}
		return strings.ContainsRune(sentence+quotes, r) || decoration(r)
	})
}

// findDomain returns where the first dotted name that works as a link starts,
// or -1.
func findDomain(s string, name bool) int {
	for i := 0; i < len(s); {
		end := labelEnd(s, i)
		if end == i {
			_, size := utf8.DecodeRuneInString(s[i:])
			i += size
			continue
		}
		labels := []string{s[i:end]}
		for end < len(s) && s[end] == '.' {
			next := labelEnd(s, end+1)
			if next == end+1 {
				break
			}
			labels = append(labels, s[end+1:next])
			end = next
		}
		if len(labels) > 1 && isDomain(labels, strings.TrimPrefix(s[end:], "."), name) {
			return i
		}
		i = end
	}
	return -1
}

// labelEnd returns where the label starting at i ends. A variable is part of a
// label.
func labelEnd(s string, i int) int {
	for i < len(s) {
		if strings.HasPrefix(s[i:], "{{") {
			name := i + 2
			end := nameEnd(s, name)
			if end == name || !strings.HasPrefix(s[end:], "}}") {
				break
			}
			i = end + 2
			continue
		}
		end := nameEnd(s, i)
		if end == i {
			break
		}
		i = end
	}
	return i
}

// nameEnd returns where the characters of a domain label end: at the first one
// that isn't a letter, mark, digit, "-" or "_".
func nameEnd(s string, i int) int {
	if n := strings.IndexFunc(s[i:], func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	}); n >= 0 {
		return i + n
	}
	return len(s)
}

// isDomain tells a domain from ordinary text such as "24.00" or "Dr.Ali". rest
// is what follows the name.
func isDomain(labels []string, rest string, name bool) bool {
	last := labels[len(labels)-1]
	path := strings.HasPrefix(rest, "/")
	port := len(rest) > 1 && rest[0] == ':' && isDigit(rest[1:]) &&
		!(endingOf(last) == "no" && numberAfterNo.MatchString(rest))
	// A query has a "=", which a question followed by a missing space has not.
	query := strings.HasPrefix(rest, "?") && strings.HasPrefix(rest[nameEnd(rest, 1):], "=")
	more := path || port || query
	// The last four labels, because a word can be glued to the address.
	if more && len(labels) >= 4 && isIPv4(labels[len(labels)-4:]) {
		return true
	}
	// "24.00/kişi" and "2.5kg/ay" are prices: no ending starts with a digit.
	if path && !isDigit(last) {
		return true
	}
	// Every label after the first can be the ending: "evil.com.Hemen".
	numbers := isNumber(labels[0])
	for i := 1; i < len(labels); i++ {
		ending := endingOf(labels[i])
		ordinary := !name && !(more && i == len(labels)-1) && (turkishWords[ending] || numbers && afterNumbers[ending])
		if !ordinary && isEnding(ending) {
			return true
		}
		numbers = numbers && isNumber(labels[i])
	}
	return false
}

// endingOf is the part of a label that can be an ending. A variable or a suffix
// after "-" or "_" may be glued to it. A label that is only a variable leaves
// nothing: "evil.{{city}}" is not found, because what it would become depends on
// the city, and "Merhaba.{{first_name}}" is a missing space.
func endingOf(label string) string {
	label = strings.ToLower(variable.ReplaceAllString(label, ""))
	if i := strings.IndexAny(label, "-_"); i >= 0 && !strings.HasPrefix(label, "xn--") {
		label = label[:i]
	}
	return label
}

// isEnding reports whether a domain name can end in s.
func isEnding(s string) bool {
	if s == "" || isDigit(s) {
		return false
	}
	// The list has these in their "xn--" form only, so any ending written in
	// another alphabet counts.
	if strings.HasPrefix(s, "xn--") || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r)
	}) {
		return true
	}
	// "a." in front, because some countries only have names below a second level.
	_, listed := publicsuffix.PublicSuffix("a." + s)
	return listed
}

// isDigit reports whether s starts with a digit.
func isDigit(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsDigit(r)
}

// isNumber reports whether s has only digits.
func isNumber(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsDigit(r) })
}

func isIPv4(labels []string) bool {
	return len(labels) == 4 && !slices.ContainsFunc(labels, func(label string) bool {
		n, err := strconv.Atoi(label)
		return err != nil || n < 0 || n > 255
	})
}

// splitHost cuts a URL without a scheme where its path or query starts.
func splitHost(u string) (host, rest string) {
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		return u[:i], u[i:]
	}
	return u, ""
}

// urlKey is equal for two ways of writing the same URL: the scheme, a leading
// "www.", the case of the host and one final slash don't count.
func urlKey(u string) string {
	host, rest := splitHost(scheme.ReplaceAllString(u, ""))
	// "İ" isn't lowered: in a domain name it is not the same letter as "i".
	host = strings.Map(func(r rune) rune {
		if r == 'İ' {
			return r
		}
		return unicode.ToLower(r)
	}, host)
	return strings.TrimPrefix(host, "www.") + strings.TrimSuffix(rest, "/")
}
