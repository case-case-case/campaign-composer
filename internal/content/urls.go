package content

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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

// linkTLDs are the endings that make phones turn a bare domain into a link.
// None is left out for being a Turkish word: "de" and "site" are, but a missing
// space before them is rare enough.
var linkTLDs = map[string]bool{
	"ai": true, "app": true, "bet": true, "biz": true, "casino": true, "cc": true, "click": true,
	"club": true, "co": true, "com": true, "de": true, "dev": true, "eu": true, "fr": true,
	"fun": true, "gg": true, "in": true, "info": true, "io": true, "ist": true, "istanbul": true,
	"link": true, "live": true, "ly": true, "me": true, "net": true, "online": true, "org": true,
	"page": true, "ru": true, "shop": true, "site": true, "space": true, "store": true,
	"top": true, "tr": true, "tv": true, "uk": true, "us": true, "vip": true, "website": true,
	"win": true, "xyz": true,
}

var (
	scheme       = regexp.MustCompile(`(?i)^https?://`)
	linkStart    = regexp.MustCompile(`(?i)https?://|www\.`)
	emailAddress = regexp.MustCompile(`^[\p{L}\p{M}\p{N}._%+-]+@(?:[\p{L}\p{M}\p{N}-]+\.)+\p{L}{2,}$`)
)

// link is a URL as it stands in the text, and the copy it is compared by.
type link struct {
	written, compared string
}

// ForeignURLs lists the URLs in the enabled channels that the brief doesn't
// have, each once, as first written.
func ForeignURLs(brief string, d Draft, channels []channel.Channel) []string {
	inBrief := map[string]bool{}
	for _, l := range links(brief) {
		inBrief[urlKey(l.compared)] = true
	}
	var foreign []string
	seen := map[string]bool{}
	for _, f := range fields(d, channels) {
		for _, l := range links(f.text) {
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

// links finds the links in text, in order.
func links(text string) []link {
	var found []link
	for _, run := range strings.FieldsFunc(text, unicode.IsSpace) {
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
			if i, j, ok := findLink(compared[start:end]); ok {
				i, j = i+start, j+start
				found = append(found, link{written: run[from[i]:to[j-1]], compared: compared[i:j]})
			}
			start = next
		}
	}
	return found
}

// fold returns the copy of run that is searched and compared, with look-alikes
// such as full-width letters and ideographic dots made plain. Byte i of the copy
// comes from run[from[i]:to[i]].
func fold(run string) (compared string, from, to []int) {
	var b strings.Builder
	for start := 0; start < len(run); {
		n := norm.NFKC.NextBoundaryInString(run[start:], true)
		if n <= 0 {
			n = len(run) - start
		}
		part := strings.ReplaceAll(norm.NFKC.String(run[start:start+n]), "。", ".")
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
func findLink(piece string) (start, end int, ok bool) {
	start, prefix := len(piece), 0
	if m := linkStart.FindStringIndex(piece); m != nil {
		start, prefix = m[0], m[1]-m[0]
	}
	// An email address by itself is not a link.
	if !emailAddress.MatchString(trimEnd(strings.TrimLeft(piece, quotes+"([{"))) {
		if i := findDomain(piece[:start]); i >= 0 {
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

// trimEnd drops the punctuation of the sentence around a link. A closing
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
		return strings.ContainsRune(sentence+quotes, r)
	})
}

// findDomain returns where the first dotted name that works as a link starts,
// or -1.
func findDomain(s string) int {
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
		if len(labels) > 1 && isDomain(labels, strings.TrimPrefix(s[end:], ".")) {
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

// nameEnd returns where the characters that can be in a domain label end. They
// include emoji, and invisible characters, which don't break a name apart.
func nameEnd(s string, i int) int {
	if n := strings.IndexFunc(s[i:], func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r) &&
			r != '-' && r != '_' && !unicode.In(r, unicode.So, unicode.Cf)
	}); n >= 0 {
		return i + n
	}
	return len(s)
}

// isDomain tells a domain from ordinary text such as "24.00" or "Dr.Ali". rest
// is what follows the name.
func isDomain(labels []string, rest string) bool {
	if strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, ":") && isIPv4(labels) {
		return true
	}
	return slices.ContainsFunc(labels[1:], func(label string) bool {
		label = strings.ToLower(label)
		if strings.HasPrefix(label, "xn--") {
			return true
		}
		if i := strings.IndexAny(label, "-_"); i >= 0 {
			label = label[:i]
		}
		return linkTLDs[label]
	})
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
