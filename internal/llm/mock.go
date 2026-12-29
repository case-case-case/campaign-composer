package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

const (
	pieceBytes = 12
	pieceDelay = 30 * time.Millisecond

	// defaultDays is the window when the brief gives none. The marketer sees it
	// in the description of the audience.
	defaultDays = 30
)

// Mock stands in for the model when there is no API key. It reads a few fixed
// phrases, always answers the same, and doesn't try to understand more. What
// looks like a limit and isn't one of these phrases goes into "unsupported",
// and nothing in there is applied. Its text promises nothing that isn't in the
// brief. Delay is the time between two pieces of streamed text.
type Mock struct {
	Delay time.Duration
}

// NewMock returns a Mock that streams its text in small steps, as a real model does.
func NewMock() Client { return &Mock{Delay: pieceDelay} }

func (*Mock) Name() string { return "mock" }

// The patterns see the brief as folded words with one space between them, so they
// only need lower case and no Turkish letters. A punctuation mark is a word of
// its own, and "|" stands for a word that has been read already.
const (
	word  = `[^ |.,:][^ |]*`
	gap   = `(?: [^ |.][^ |]*)` // a word in between, in the same sentence
	count = `(?:[^ |]*\d[^ |]*|(?:iki|uc|dort|bes|alti|yedi|sekiz|dokuz|on|yirmi|otuz|elli|yuz|bin)(?:'?[dt][ae]n)?)`
	buy   = `(?:satin al|satin alma yap|alisveris yap|siparis ver)`
	until = `('[a-z]{1,3} (?:varan|kadar))?`
)

var (
	campaign = regexp.MustCompile(`indirim|kampanya|firsat|gonder|mesaj|\bsms\b|e-?posta|\be?-?mail|` +
		`musteri|kullanici|hatirlat|duyur|davet|sepet|satin al|alisveris|siparis`)

	// A city can have a suffix after an apostrophe, or one of these without it.
	city = `\b(` + segment.Fold(strings.Join(segment.Cities, "|")) + `)(?:'[a-z]*|` +
		`[dt][ae](?:n|ki(?:ler(?:[ei]|in)?)?)?|y?[aeiu]|n?[iu]n|l[iu](?:l[ae]r(?:[aei]|in)?)?)?(?: |$)`
	cities = regexp.MustCompile(city + `(?:(?:yasayan|oturan)[a-z]*)?`)
	// Only a clause that starts with the cities: "X'teki müşteriler ve Y hariç"
	// excludes more than Y.
	exclusion = regexp.MustCompile(`(?:^|[.,:] |\bama )` + city + `(?:(?:, |ve |ile |veya )?` + city + `)*(?:haric|disinda)[a-z]*`)

	days      = regexp.MustCompile(`\bson (\d{1,3}) gun(?:de|dur|luk)?(?: icinde| icerisinde| boyunca)?(?: |$)`)
	cart      = regexp.MustCompile(`\bsepet[a-z]*` + gap + `{0,5} (?:ekle|koy|at|ol|bulun)(?:y?[ae]n|y?[iu]p|mis|[dt]i)[a-z]*`)
	notAdded  = regexp.MustCompile(`\bsepet[a-z]*` + gap + `{0,5} ekleme(?:yen|mis|di)[a-z]*`)
	abandoned = regexp.MustCompile(`\bsepet[a-z]*(?:` + gap + `{0,3} (?:terk(?: e[dt])?|birak|unut|kalan|bekleyen)|` + gap + `{0,5} alma(?:yan|mis|di|dan))[a-z]*`)
	bought    = regexp.MustCompile(`\b` + buy + `(?:an|en|mis|[dt]i)[a-z]*`)
	notBought = regexp.MustCompile(`\b(?:hic |henuz )?` + buy + `m[ae](?:y[ae]n|mis|di|d[ae]n)[a-z]*`)

	// The words that these five may hold, or have in front, without saying more
	// than the condition does. Any other one is shown: "sepetine 2 telefon ekleyen".
	plain = regexp.MustCompile(`^(?:[.,:|]|ve|veya|ama|fakat|ancak|da|de|bir|sey|hic|henuz|icin|olup|bizden|` +
		`(?:musteri|kullanici|urun|sepet|satin|al|alisveris|yap|siparis|ver|ekle|koy|at|ol|kal|bekle|bulun|terk|e[dt]|birak|unut)[a-z]*)$`)

	// Words that turn around what stands before them, and negated verbs.
	negation = regexp.MustCompile(`^(?:(?:degil|haric|disinda|yerine|yok)[a-z]*|` +
		`[a-z]{2,}m(?:[ae](?:(?:y[ae](?:n|c|lim)|mis|di)[a-z]*|sin|sinl[ae]r|z)|[iu]yor[a-z]*)|` +
		`(?:gonder|yolla|ilet|at|yaz|duyur|kullan|bahset|ver)m[ae](?:y[iu]n(?:iz)?)?)$`)
	readNegations = []*regexp.Regexp{exclusion, notAdded, abandoned, notBought}
	// A comma after one of these continues a list.
	listed = regexp.MustCompile(`^(?:` + city + `|[a-z]+[ae]n(?:l[ae]r[a-z]*)?$)`)

	ordinal    = regexp.MustCompile(`^\d{1,2}\.$`)
	percentage = regexp.MustCompile(`%\d|\byuzde \d`)
	only       = regexp.MustCompile(`\b(?:sadece|yalniz|yalnizca) (?:bir )?(?:(sms)\b|e-?posta|e?-?mail)`)
	sms        = regexp.MustCompile(`\bsms`)
	email      = regexp.MustCompile(`\be-?posta|\be?-?mail`)

	// The number of a discount stands right before "indirim", or after a colon.
	discount = regexp.MustCompile(`(\ben (?:az|cok|fazla) )?(?:%|\byuzde )(\d{1,3})(?:'?l[iu]k)?` + until + ` indirim[a-z]*|` +
		`\bindirim[a-z]*(?: [a-z]+)? : (?:%|yuzde )(\d{1,3})` + until + `(?: |$)`)

	period = regexp.MustCompile(`\b(?:(?:son|bu|gecen|her|ilk|bir|uzun|yakin|daha|` + count + `) )*` +
		`(?:dun|hic|henuz|bugun|yarin|gecen|once(?:den|ki)?|eskiden|(?:sure|zaman)d(?:[iu]r|a)|` +
		`(?:gun|hafta|ay|yil|sene)(?:[dt][ae]n?|d[iu]r|l[iu]k|l[ae]r[a-z]*|ki)?|` +
		`(?:ocak|subat|mart|nisan|mayis|haziran|temmuz|agustos|eylul|ekim|kasim|aralik)(?:'?[dt][ae]n?)?)` +
		`(?: (?:icinde|icerisinde|boyunca|once|beri))?(?: |$)|(?:son )?` + count + ` (?:gun|saat)[a-z]*`)

	// What is shown if nothing has read it.
	unread = []*regexp.Regexp{
		period,
		regexp.MustCompile(`(?:\ben (?:az|cok|fazla) |\byuzde )?(?:\b|%)` + count + `(?: ` + word + `(?: (?:uzeri|ustu|alti|fazla|az)[a-z]*)?)?(?: |$)`),
		regexp.MustCompile(`\b(?:birden|birkac|bir (?:kez|kere|defa))\b(?: ` + word + `)?`),
		regexp.MustCompile(`\b(?:kadin|erkek|genc|ogrenci|emekli|evli|bekar)[a-z]*`),
		regexp.MustCompile(`\b(?:yeni|eski|sadik|vip) (?:uye|musteri|kullanici)[a-z]*`),
		regexp.MustCompile(word + ` (?:ilce|semt|mahalle)[a-z]*(?: (?:yasayan|oturan)[a-z]*)?`),
		regexp.MustCompile(word + `'[dt][ae](?:ki[a-z]*| (?:yasayan|oturan)[a-z]*)`), // a place that we don't have
		regexp.MustCompile(`\b(?:(?:sepet|harca)[a-z]*(?: yap[a-z]*)?|` + buy + `[a-z]*)`),
		// People who did something: "açanlara", "gelen müşterilere".
		regexp.MustCompile(`(?:` + word + ` )?\b[a-z]{2,}[ae]n(?:l[ae]r[a-z]*| (?:musteri|kullanici|kisi|uye)[a-z]*)`),
	}
)

func (*Mock) ProposeSegment(ctx context.Context, r SegmentRequest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	answer := struct {
		IsCampaign  bool              `json:"is_campaign"`
		Conditions  []condition       `json:"conditions"`
		Unsupported []string          `json:"unsupported"`
		Channels    []channel.Channel `json:"channels"`
	}{Conditions: []condition{}, Unsupported: []string{}, Channels: []channel.Channel{}}

	b := read(r.Brief)
	if answer.IsCampaign = campaign.MatchString(b.text()); answer.IsCampaign {
		b.negations()
		b.offer()
		answer.Conditions = append(append(answer.Conditions, b.cities()...), b.activity()...)
		for _, pattern := range unread {
			b.take(pattern, true)
		}
		answer.Channels = b.channels()
		answer.Unsupported = b.unsupported()
	}
	return json.Marshal(answer)
}

func (m *Mock) WriteMessages(ctx context.Context, r MessagesRequest, onText func(field, text string)) ([]byte, error) {
	data, err := json.Marshal(draft(r))
	if err != nil {
		return nil, err
	}
	stream := NewFieldStream(onText)
	for piece := range slices.Chunk(data, pieceBytes) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stream.Write(piece)
		select {
		case <-ctx.Done():
		case <-time.After(m.Delay):
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// draft writes the text for the channels that are on.
func draft(r MessagesRequest) content.Draft {
	subject, lead, closing := "sana bir haberimiz var", "Sana bir haberimiz var.", "Göz atmayı unutma!"
	if slices.ContainsFunc(r.Audience, func(line string) bool { return strings.Contains(line, "sepete ürün ekledi ve") }) {
		subject, lead = "sepetin seni bekliyor", "Sepetindeki ürünler seni bekliyor."
	}
	b := read(r.Brief)
	b.negations()
	if offer := b.offer(); offer != "" {
		subject, closing = offer+" seni bekliyor", offer+" fırsatını kaçırma!"
	}
	var d content.Draft
	if slices.Contains(r.Channels, channel.SMS) {
		d.SMSBody = "Merhaba {{first_name}}! " + lead + " " + closing
	}
	if slices.Contains(r.Channels, channel.Email) {
		d.EmailSubject = "{{first_name}}, " + subject
		d.EmailBody = "Merhaba {{first_name}},\n\n" + lead + "\n" + closing + "\n\nSevgiler"
	}
	return d
}

type condition map[string]any

// brief is a brief while it is being read, word by word.
type brief struct {
	written []string
	words   []string // folded, or "|" once a word has been read
	shown   []bool   // whether it goes into "unsupported"
}

func read(text string) *brief {
	b := &brief{}
	add := func(written, folded string) {
		b.written, b.words, b.shown = append(b.written, written), append(b.words, folded), append(b.shown, false)
	}
	text = strings.NewReplacer("(", " , ", ")", " , ", " - ", " , ", "–", " , ", "\n", " . ", "|", " ").Replace(text)
	for _, written := range strings.Fields(text) {
		// A city or a number in a link says nothing about the audience.
		if strings.Contains(written, "/") && strings.Contains(strings.Trim(written, "."), ".") {
			continue
		}
		written = strings.Trim(written, "[]\"“”'‘’")
		word := strings.TrimRight(written, ".,:;!?…\"”'’")
		if ordinal.MatchString(written) {
			word = written
		}
		if folded := strings.ReplaceAll(segment.Fold(word), "’", "'"); folded != "" {
			add(word, folded)
		}
		switch mark := written[len(word):]; {
		case strings.HasPrefix(mark, ","), strings.HasPrefix(mark, ":"):
			add(mark[:1], mark[:1])
		case mark != "":
			add(".", ".")
		}
	}
	return b
}

func (b *brief) text() string { return strings.Join(b.words, " ") }

func (b *brief) has(pattern *regexp.Regexp) bool { return pattern.MatchString(b.text()) }

// spans returns the first and the last word of each match.
func (b *brief) spans(pattern *regexp.Regexp) (spans [][2]int) {
	text := b.text()
	for _, at := range pattern.FindAllStringIndex(text, -1) {
		spans = append(spans, [2]int{strings.Count(text[:at[0]], " "), strings.Count(strings.TrimRight(text[:at[1]], " "), " ")})
	}
	return spans
}

// remove takes out the words from first to last, so that nothing else reads them.
func (b *brief) remove(first, last int, show bool) {
	for i := first; i <= last; i++ {
		b.words[i], b.shown[i] = "|", b.shown[i] || show
	}
}

// take takes out every match and returns their words.
func (b *brief) take(pattern *regexp.Regexp, show bool) (text string) {
	for _, span := range b.spans(pattern) {
		text += strings.Join(b.words[span[0]:span[1]+1], " ") + " "
		b.remove(span[0], span[1], show)
	}
	return text
}

// negations takes out the clause before each negation that no pattern reads.
// Reading only a part of it could give the opposite of what the brief says.
func (b *brief) negations() {
	for i := range b.words {
		if !negation.MatchString(b.words[i]) || slices.ContainsFunc(readNegations, func(pattern *regexp.Regexp) bool {
			return slices.ContainsFunc(b.spans(pattern), func(span [2]int) bool { return span[1] == i })
		}) {
			continue
		}
		first := i
		for first > 0 && !b.endsClause(first-1) {
			first--
		}
		b.remove(first, i, true)
	}
}

func (b *brief) endsClause(i int) bool {
	if b.words[i] == "," {
		return i == 0 || !listed.MatchString(b.words[i-1])
	}
	return slices.Contains([]string{".", ":", "ama", "fakat", "ancak"}, b.words[i])
}

// offer is the discount as the brief gives it, or empty if there is none or it
// isn't clear which one.
func (b *brief) offer() string {
	for i, written := range b.written {
		if word := segment.Fold(written); strings.HasPrefix(word, "indirimsiz") || strings.HasPrefix(word, "indirim") && b.shown[i] {
			return ""
		}
	}
	found := discount.FindAllStringSubmatch(b.text(), -1)
	if len(found) != 1 || found[0][1] != "" || len(b.spans(percentage)) > 1 {
		return ""
	}
	number, limit := found[0][2]+found[0][4], found[0][3]+found[0][5]
	if n, _ := strconv.Atoi(number); n < 1 || n > 100 {
		return ""
	}
	b.take(discount, false)
	return "%" + number + limit + " indirim"
}

func (b *brief) cities() (list []condition) {
	add := func(op, text string) {
		var names []string
		for _, found := range cities.FindAllStringSubmatch(text, -1) {
			i := slices.IndexFunc(segment.Cities, func(c string) bool { return segment.Fold(c) == found[1] })
			if !slices.Contains(names, segment.Cities[i]) {
				names = append(names, segment.Cities[i])
			}
		}
		if len(names) > 0 {
			list = append(list, condition{"kind": "city", "op": op, "values": names})
		}
	}
	add("not_in", b.take(exclusion, false))
	add("in", b.take(cities, false))
	return list
}

// activity reads what people did in the first window that a rule can hold.
func (b *brief) activity() (list []condition) {
	// 30 days would be a guess if the brief names a period that we can't read.
	window, unknown, first, last := defaultDays, b.has(period), 0, -1
	for i, match := range days.FindAllStringSubmatch(b.text(), -1) {
		if n, _ := strconv.Atoi(match[1]); unknown && n >= 1 && n <= 365 {
			window, unknown, first, last = n, false, b.spans(days)[i][0], b.spans(days)[i][1]
		}
	}

	var used []*regexp.Regexp
	add := func(c condition, patterns ...*regexp.Regexp) {
		c["within_days"] = window
		list, used = append(list, c), append(used, patterns...)
	}
	if !b.has(notAdded) && (b.has(abandoned) || b.has(cart) && b.has(notBought)) {
		add(condition{"kind": "abandoned_cart"}, abandoned, cart, notBought)
	} else {
		if b.has(notAdded) {
			add(condition{"kind": "event", "event": "cart_add", "did": false}, notAdded)
		} else if b.has(cart) {
			add(condition{"kind": "event", "event": "cart_add", "did": true}, cart)
		}
		if b.has(notBought) {
			add(condition{"kind": "event", "event": "purchase", "did": false}, notBought)
		} else if b.has(bought) {
			add(condition{"kind": "event", "event": "purchase", "did": true}, bought)
		}
	}
	if len(list) > 0 {
		b.remove(first, last, false)
	}
	for _, pattern := range used {
		for _, at := range b.spans(pattern) {
			// The word in front can narrow it down too: "sık alışveriş yapan".
			front := max(at[0]-1, 0)
			b.shown[front] = b.shown[front] || !plain.MatchString(b.words[front])
			for i := at[0]; i <= at[1]; i++ {
				b.remove(i, i, unknown || !plain.MatchString(b.words[i]))
			}
		}
	}
	if unknown {
		return nil
	}
	return list
}

// channels returns the ones the brief names, or all if it names none.
func (b *brief) channels() []channel.Channel {
	named := [2]bool{b.has(sms), b.has(email)}
	if match := only.FindStringSubmatch(b.text()); match != nil {
		named = [2]bool{match[1] != "", match[1] == ""}
	}
	switch named {
	case [2]bool{true, false}:
		return []channel.Channel{channel.SMS}
	case [2]bool{false, true}:
		return []channel.Channel{channel.Email}
	}
	return channel.All
}

// unsupported returns the shown words as they are written, neighbours together.
func (b *brief) unsupported() []string {
	parts := []string{}
	for i := 0; i < len(b.shown); i++ {
		first := i
		for i < len(b.shown) && b.shown[i] {
			i++
		}
		part := strings.Trim(strings.NewReplacer(" ,", ",", " :", ":", " .", ".").Replace(strings.Join(b.written[first:i], " ")), " .,:")
		if runes := []rune(part); len(runes) > MaxUnsupportedLength {
			part = string(runes[:MaxUnsupportedLength-1]) + "…"
		}
		if part != "" && !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	if more := len(parts) - MaxUnsupported + 1; more > 1 {
		parts = append(parts[:MaxUnsupported-1], fmt.Sprintf("ve %d kısım daha", more))
	}
	return parts
}
