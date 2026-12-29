package content

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"campaigncomposer/internal/channel"
)

// urlRest matches what can follow in a URL. It stops at spaces, quotes and
// angle brackets, and at an apostrophe, where a Turkish suffix starts.
const urlRest = `[^\s\p{Z}<>"“”«»'‘’]*`

// candidates matches, in this order of preference, a URL with a scheme, an
// email address, and a dotted name with an optional port and path. Email
// addresses are matched only so that their domains aren't taken for links.
var candidates = regexp.MustCompile(`(?i)(https?://` + urlRest + `)` +
	`|[\p{L}\p{M}\p{N}._%+-]+@[\p{L}\p{M}\p{N}.-]+` +
	`|((?:[\p{L}\p{M}\p{N}_-]+\.)+[\p{L}\p{M}\p{N}_-]+(?::\d+)?(?:[/?#]` + urlRest + `)?)`)

// linkTLDs are the endings that make phones turn a bare domain into a link.
var linkTLDs = map[string]bool{
	"ai": true, "app": true, "biz": true, "co": true, "com": true, "dev": true, "info": true,
	"io": true, "link": true, "ly": true, "me": true, "net": true, "online": true, "org": true,
	"shop": true, "site": true, "store": true, "tr": true, "xyz": true,
}

var scheme = regexp.MustCompile(`(?i)^https?://`)

// ForeignURLs lists the URLs in the enabled channels that the brief doesn't
// have, each once, as first written.
func ForeignURLs(brief string, d Draft, channels []channel.Channel) []string {
	seen := map[string]bool{}
	for _, u := range urls(brief) {
		seen[urlKey(u)] = true
	}
	var foreign []string
	for _, f := range fields(d, channels) {
		for _, u := range urls(f.text) {
			if key := urlKey(u); !seen[key] {
				seen[key] = true
				foreign = append(foreign, u)
			}
		}
	}
	return foreign
}

// urls finds the links in text, in order.
func urls(text string) []string {
	var found []string
	for _, m := range candidates.FindAllStringSubmatch(text, -1) {
		withScheme, bare := trimURL(m[1]), trimURL(m[2])
		switch {
		// Trimming can leave a scheme with nothing after it.
		case scheme.MatchString(withScheme) && scheme.ReplaceAllString(withScheme, "") != "":
			found = append(found, withScheme)
		case bare != "" && isLink(bare):
			found = append(found, bare)
		}
	}
	return found
}

// trimURL drops the punctuation of the sentence around a URL. A closing bracket
// stays if the URL opened it.
func trimURL(u string) string {
	for {
		cut := strings.TrimRight(u, ".,;:!?…")
		for _, pair := range []string{"()", "[]", "{}"} {
			if strings.HasSuffix(cut, pair[1:]) && strings.Count(cut, pair[1:]) > strings.Count(cut, pair[:1]) {
				cut = cut[:len(cut)-1]
			}
		}
		if cut == u {
			return u
		}
		u = cut
	}
}

// isLink tells a dotted name without a scheme from ordinary text such as
// "24.00" or "Dr.Ali".
func isLink(u string) bool {
	host, rest := u, ""
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		host, rest = u[:i], u[i:]
	}
	host, _, _ = strings.Cut(strings.ToLower(host), ":")
	if strings.HasPrefix(host, "www.") {
		return true
	}
	tld := host[strings.LastIndex(host, ".")+1:]
	if len(tld) < 2 || strings.ContainsFunc(tld, func(r rune) bool { return !unicode.IsLetter(r) }) {
		return false
	}
	return strings.HasPrefix(rest, "/") || linkTLDs[tld]
}

// urlKey is equal for two ways of writing the same URL: the scheme, a leading
// "www.", the case of the host and one final slash don't count.
func urlKey(u string) string {
	u = scheme.ReplaceAllString(norm.NFC.String(u), "")
	host, rest := u, ""
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		host, rest = u[:i], u[i:]
	}
	// "İ" isn't lowered: in a domain name it is not the same letter as "i".
	host = strings.Map(func(r rune) rune {
		if r == 'İ' {
			return r
		}
		return unicode.ToLower(r)
	}, host)
	return strings.TrimPrefix(host, "www.") + strings.TrimSuffix(rest, "/")
}
