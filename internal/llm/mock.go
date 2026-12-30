package llm

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
// phrases and always answers the same. A clause with any word that it doesn't
// know goes into "unsupported", so that a brief it doesn't fully understand
// always has to be confirmed. Its text promises nothing that isn't in the brief.
// Delay is the time between two pieces of streamed text.
type Mock struct {
	Delay time.Duration
}

// NewMock returns a Mock that streams its text in small steps, as a real model does.
func NewMock() Client { return &Mock{Delay: pieceDelay} }

func (*Mock) Name() string { return "mock" }

// The patterns see the brief as folded words with one space between them, so they
// only need lower case and no Turkish letters. A punctuation mark is a word of
// its own, and "|" stands for a word that has been used already. They can be
// strict: what they miss is an unknown word, and gets shown.
const (
	// ending is what can follow a noun: plural, possessive and case. Other
	// endings change the meaning, such as "-siz", without.
	ending = `(?:l[ae]r)?(?:[iu]?m(?:[iu]z)?|[iu]?n[iu]z|s?[iu])?(?:n?[iu]n|[ny]?[iu]|[ny]?[ae]|n?[dt][ae](?:n|ki)?|y?l[ae])?`
	// request is what can follow a verb that asks for something, never "-me".
	request = `(?:y?[iu]n(?:[iu]z)?|y?[ae]l[iu]m|[iu]?yor(?:uz|um)|[iu]?l?s[iu]n(?:l[ae]r)?|m[ae]k)?`
	asks    = `(?:gonder|yolla|ilet|duyur|bildir|hatirlat|hazirla|tanimla|tanit|yap|ver|ed)`
	last    = `(?:$| (?:[.,:]|ve ))` // the verb ends a Turkish clause
	tone    = `(?:samimi|sicak|kisa|nazik|eglenceli|resmi)`
	text    = `(?:mesaj|sms|(?:e-?)?posta|(?:e-?)?mail|hatirlatma|duyuru)`
	who     = `(?:l[ae]r(?:[ae]|[iu]n)?)?` // not the object: "Ankaralıları atla"
	did     = `(?:y?[ae]n` + who + `|mis)(?: |$)`
	didNot  = `m[ae](?:y[ae]n` + who + `|mis|d[ae]n)(?: |$)`
	buy     = `\b(?:satin al|satin alma yap|alisveris yap|siparis ver)`
	basket  = `\bsepet` + ending + `(?: [^ |.]+){0,7}` // with other words behind it
	until   = `('[a-z]{1,3} (?:varan|kadar))?`

	// For what somebody bought: "bu ürünü", "kampanyadan", and words that can follow.
	offered = `(?:urun|koleksiyon|kampanya|firsat|indirim|teklif)`
	which   = `\b(?:bu|tum|butun|` + offered + `[a-z]*) (?:bir )?urun[a-z]* `
	from    = `\b` + offered + `[a-z]*[dt][ae]n? `
	between = `(?:(?:bir|urun|de|da|hem|sadece|yalnizca|hic|son|\d+|gun[a-z]*|icinde|sepet[a-z]*) )*`
)

var (
	campaign = regexp.MustCompile(`indirim|kampanya|koleksiyon|firsat|teklif|gonder|mesaj|\bsms\b|posta\b|mail|musteri|kullanici|` +
		`herkes|hepsi|hatirlat|duyur|sepet|satin al|alisveris|siparis`)

	cityNames = `\b(` + segment.Fold(strings.Join(segment.Cities, "|")) + `)`
	// Neither "Ankara'yı", as in "Ankara'yı çıkar", nor "Ankara'dan", as in "Ankara'dan başka".
	oneCity = cityNames + `(?:'?(?:[dt][ae](?:ki` + who + `)?|y?[ae]|n?[iu]n|l[iu]` + who + `))?(?: |$)`
	city    = regexp.MustCompile(oneCity)
	cities  = regexp.MustCompile(oneCity + `(?:(?:, |ve |ile |veya )?` + oneCity + `)*(?:(?:yasayan|oturan)` + who + `(?: |$))?`)
	// Only at the start of a clause, and only bare names in front of the last one:
	// "X'teki müşteriler ve Y hariç" excludes more than Y, "X'e, Y hariç" doesn't exclude X.
	exclusion = regexp.MustCompile(`(?:^|[.,:] )(?:` + cityNames + ` (?:, |ve |ile |veya )?)*` + oneCity + `(?:haric|disinda(?:ki` + who + `)?)(?: |$)`)
	people    = regexp.MustCompile(`(?:\b(?:musteri|kullanici|kisi)l[ae]r|\bherkes|\bhepsi|(?:ki|l[iu]|[ae]n)l[ae]r)[a-z]*(?: hepsi[a-z]*)?(?: |$)`)
	everyone  = regexp.MustCompile(`\b(?:tum|butun) `)
	// What can stand between a city and its people: "Ankara'da alışveriş yapan tüm müşteriler".
	link = regexp.MustCompile(`^(?:(?:\||tum|butun|ve|,|urun[a-z]* \|)(?: |$))*$`)

	days = regexp.MustCompile(`\bson ([1-9]\d?|[12]\d\d|3[0-5]\d|36[0-5]) gun(?:de|dur)?(?: icinde)?(?: |$)`)
	// What people did, with at most one condition for the cart and one for purchases.
	activities = []activity{
		{"cart", regexp.MustCompile(basket + ` ekle` + didNot), condition{"kind": "event", "event": "cart_add", "did": false}},
		{"cart", regexp.MustCompile(basket + ` (?:(?:terk ed|birak|unut|kal|bekle)` + did + `|(?:satin alma yap|alisveris yap|siparis ver|(?:satin|ve|,|[a-z]+[iu]p) al)` + didNot + `)`), condition{"kind": "abandoned_cart"}},
		{"cart", regexp.MustCompile(basket + ` (?:ekle|koy|at|ol)(?:` + did + `|y?[iu]p(?: |$))`), condition{"kind": "event", "event": "cart_add", "did": true}},
		{"purchase", regexp.MustCompile(buy + didNot), condition{"kind": "event", "event": "purchase", "did": false}},
		{"purchase", regexp.MustCompile(buy + did), condition{"kind": "event", "event": "purchase", "did": true}},
	}
	// The words that these use. The others in a phrase have to be harmless too.
	phraseWord = regexp.MustCompile(`^(?:sepet` + ending + `|terk|satin|alma|alisveris|siparis|` +
		`(?:ekle|koy|at|ol|ed|birak|unut|kal|bekle|al|yap|ver)(?:` + did + `|` + didNot + `|y?[iu]p(?: |$)))`)

	// A rule can't say what was bought, or in which campaign, so only a bare "ürün"
	// is harmless there. A match with the group is no limit: "sepetindeki ürünleri"
	// are whatever is in the cart.
	product = regexp.MustCompile(`\bsepet[a-z]* (?:bir )?` + which + `|` + which + between + `sepet[a-z]*[ae] |` +
		`(\bsepet[a-z]*ki )?(?:` + from + `|\b(?:urun[a-z]+|koleksiyon[a-z]*) )` + between + `(?:satin al|siparis ver|ekle|koy|at)|` +
		from + between + `alisveris yap|\b` + offered + `(?:si)? (?:musteri|kullanici)l[ae]rin[ae]`)

	// The mock's own 30 days are only right if nothing like this is in the brief.
	period = regexp.MustCompile(`\b(?:(?:gun|hafta|ay|yil|sene|saat)(?:[dt][ae]n?|d[iu]r|l[iu]k|l[ae]r[a-z]*|[iu]n|ki)?|` +
		`son|dun|henuz|beri|yana|boyunca|itibaren|(?:19|20)\d\d[^ ]*|(?:bu|her) (?:yaz|sezon)|yazdan|yazin [^.,:]+|` +
		`sezon(?:(?:d[ae]|luk)[a-z]*| (?:alisveris|satin|siparis))|kis(?:in|tan)?|pazar(?:dan)?|` +
		`(?:gecen|gectig|once|eski|sure|zaman|donem|mevsim|bayram|ramazan|ilkbahar|sonbahar|bahar|pazartesi|sali|carsamba|persembe|cuma|bugun|simdi|hic)[a-z]*|` +
		`(?:ocak|subat|mart|nisan|mayis|haziran|temmuz|agustos|eylul|ekim|kasim|aralik)(?:'?[dt][ae]n?)?)(?: |$)`)

	// Words that turn around what stands before them, and negated verbs.
	negation = regexp.MustCompile(`^(?:degil|haric|disinda(?:ki` + who + `)?|yok|` +
		`[a-z]{2,}m(?:[ae](?:(?:y[ae](?:n|c|lim)|mis|di)[a-z]*|sin|z)|[iu]yor[a-z]*)|(?:gonder|yolla|at|yaz|bahset|ver)m[ae])$`)
	// A comma after one of these continues a list.
	listed = regexp.MustCompile(`^(?:` + oneCity + `|[a-z]+[ae]n` + who + `$)`)

	sms   = regexp.MustCompile(`\bsms'?` + ending + `(?: |$)`)
	email = regexp.MustCompile(`(?:\be[ -]?(?:posta|mail)|\belektronik posta|\bmail)'?` + ending + `(?: |$)`)

	// The number of a discount stands right before "indirim", or after a colon.
	discount = regexp.MustCompile(`(?:%|\byuzde )([1-9]\d?|100)(?:'?l[iu]k)?` + until + ` indirim` + ending + `(?: |$)|` +
		`\bindirim` + ending + `(?: basladi)? : (?:%|yuzde )([1-9]\d?|100)` + until + `(?: |$)`)
	unsure = regexp.MustCompile(`%|yuzde|indirim|iptal|gecerli degil|gecersiz`)

	// Words that change nothing about who gets what. None of them may also be a
	// product, a kind of person, a time or a place, not even without Turkish letters.
	harmless = regexp.MustCompile(`^(?:[|.,:]|ve|ile|de|da|hem|icin|bir|bu|olarak|sadece|yalnizca|hic|tum|butun|herkes[ei]?|hepsi(?:n[ei])?|` +
		`merhaba|selam|lutfen|haber|var|basladi|oldugunu|iceren|istiyoru[mz]|m[iu]s[iu]n(?:[iu]z)?|(?:ol|git|gel)s[iu]n(?:l[ae]r)?|` +
		`(?:musteri|kullanici|urun|koleksiyon|mesaj|kampanya|duyuru|indirim|firsat|teklif|tesekkur)` + ending + `|` +
		`kisil[ae]r(?:[ae]|[iu]n?)?|` + asks + request + `|yaz(?:[ae]l[iu]m|[iu]yor(?:uz|um)|[iu]?l?s[iu]n))$`)
	// Words that are harmless only in these places, each in a group. "Yeni müşteriler"
	// are not everyone, "hatırlatma" can mean "don't remind", "et" is also meat, "yaz"
	// summer, "at" a horse, and "kışa", to the winter, looks like "kısa" here.
	// The tone comes first, because it stands in front of the others.
	inPlace = []*regexp.Regexp{
		regexp.MustCompile(`\b(` + tone + `(?:(?: ve| ,)? ` + tone + `)*)(?:$| (?:[.,:]|olsun|(?:bir )?` + text + `|bir (?:kampanya|indirim)|` +
			`(?:bir )?((?:dil|ton)` + ending + `)(?: (yaz(?:[iu]n(?:[iu]z)?)?)` + last + `| |$)))`),
		regexp.MustCompile(`\b(hatirlatma(?:si(?:n[iu])?)?) (?:mesaj|yap|gonder|(at` + request + `)` + last + `)|\b(?:teklif|tesekkur) (et)(?: |$)|\b(geri (?:gel|kazan)` + request + `)(?: |$)|` +
			`\b(` + asks + `[aeiu]?r) m[iu]s[iu]n|\b(hos ?geldin(?:iz)?) ` + text + `|\b(yilbasi) (?:kampanya|indirim|firsat|mesaj)`),
		regexp.MustCompile(text + `'?` + ending + ` (at` + request + `|yaz(?:[iu]n(?:[iu]z)?)?)` + last),
		regexp.MustCompile(`\b(yeni) (?:bir )?(?:kampanya|(?:urun|koleksiyon)` + ending + `(?: [^|]|$))|` +
			`\b(yeni sezon(?:[iu]m[iu]z)?)(?:[iu](?: |$)| (?:kampanya|urun|koleksiyon|indirim|firsat|basladi))`),
		regexp.MustCompile(`\b(ozel) (?:bir |(?:%|yuzde )\d+ )?(?:indirim|kampanya|teklif|firsat)|` +
			`(?:[ae]|\|) (ozel)(?:$| (?:[.,:%]|yuzde|bir |mesaj|duyuru|sms|e-?posta|mail))`),
	}
)

func (*Mock) ProposeSegment(ctx context.Context, r SegmentRequest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(understand(r.Brief))
}

func (m *Mock) WriteMessages(ctx context.Context, r MessagesRequest, onText func(field, text string)) ([]byte, error) {
	data, err := json.Marshal(draft(r))
	if err != nil {
		return nil, err
	}
	stream := NewFieldStream(onText)
	for piece := range slices.Chunk(data, pieceBytes) {
		stream.Write(piece)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(m.Delay):
		}
	}
	return data, ctx.Err()
}

// draft writes the text for the channels that are on.
func draft(r MessagesRequest) content.Draft {
	subject, lead, closing := "sana bir haberimiz var", "Sana bir haberimiz var.", "Göz atmayı unutma!"
	if slices.ContainsFunc(r.Audience, func(line string) bool { return strings.Contains(line, "sepete ürün ekledi ve") }) {
		subject, lead = "sepetin seni bekliyor", "Sepetindeki ürünler seni bekliyor."
	}
	if offer := understand(r.Brief).offer; offer != "" {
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

type activity struct {
	about   string
	phrase  *regexp.Regexp
	becomes condition
}

type proposal struct {
	IsCampaign  bool              `json:"is_campaign"`
	Conditions  []condition       `json:"conditions"`
	Unsupported []string          `json:"unsupported"`
	Channels    []channel.Channel `json:"channels"`
	offer       string            // the discount in the words of the brief, if it is sure
}

// understand reads a brief. Each step takes out the words that it uses, and a
// word that is left at the end has to be harmless.
func understand(text string) proposal {
	p := proposal{Conditions: []condition{}, Unsupported: []string{}, Channels: []channel.Channel{}}
	b := read(text)
	if p.IsCampaign = campaign.MatchString(b.text()); !p.IsCampaign {
		return p
	}
	// Before anything is taken out: a period counts wherever it stands.
	namesPeriod := period.MatchString(b.text())
	b.products()
	b.negations()
	p.addCities("not_in", b.take(exclusion))
	who, where := b.spans(people), b.spans(cities)
	activity := b.activity(namesPeriod)
	for _, pattern := range inPlace {
		b.useGroups(pattern)
	}
	b.oneAudience(who, where)
	p.addCities("in", b.take(cities))
	p.Conditions = append(p.Conditions, activity...)
	bySMS, byEmail := b.take(sms) != "", b.take(email) != ""
	p.Channels = slices.DeleteFunc(slices.Clone(channel.All), func(ch channel.Channel) bool {
		return bySMS != byEmail && bySMS != (ch == channel.SMS)
	})

	found, at := discount.FindStringSubmatch(b.text()), b.spans(discount)
	// What is quoted or pasted isn't the marketer's own offer.
	sure := len(at) > 0 && !slices.Contains(b.quoted[at[0][0]:at[0][1]+1], true)
	for i, word := range b.words {
		if !harmless.MatchString(word) && !(sure && i >= at[0][0] && i <= at[0][1]) {
			b.unknown[b.clause[i]] = true
		}
	}
	p.Unsupported = b.unsupported()
	// With another discount or percentage in there, this one isn't sure either.
	if sure && !unsure.MatchString(segment.Fold(strings.Join(p.Unsupported, " "))) {
		p.offer = "%" + found[1] + found[3] + found[2] + found[4] + " indirim"
	} else if sure {
		b.unknown[b.clause[at[0][0]]], b.unknown[b.clause[at[0][1]]] = true, true
		p.Unsupported = b.unsupported()
	}
	return p
}

// addCities leaves the spelling of the names and repeats to the rule parser.
func (p *proposal) addCities(op, text string) {
	var names []string
	for _, found := range city.FindAllStringSubmatch(text, -1) {
		names = append(names, found[1])
	}
	if len(names) > 0 {
		p.Conditions = append(p.Conditions, condition{"kind": "city", "op": op, "values": names})
	}
}

// brief is a brief while it is being read, word by word.
type brief struct {
	written []string
	words   []string // folded, or "|" once a word has been used
	clause  []int    // the number of the clause that a word is in
	quoted  []bool   // whether a word is in quotation marks
	unknown map[int]bool
}

var (
	brokenEmail = regexp.MustCompile(`(?i)\b(e) *- *(posta|mail)`)
	// Without a closing mark it goes to the end. An apostrophe inside a word is no mark.
	quotation = regexp.MustCompile(`"[^"]*"?|[“„«][^”“»]*[”“»]?|(?:^|[\s:])['‘](?:[^'’]|['’]\pL)*(?:['’]|$)`)
)

func read(text string) *brief {
	b := &brief{unknown: map[int]bool{}}
	clause, quoted := 0, false
	add := func(written, folded string) {
		b.written, b.words, b.clause = append(b.written, written), append(b.words, folded), append(b.clause, clause)
		b.quoted = append(b.quoted, quoted)
	}
	text = brokenEmail.ReplaceAllString(text, "$1-$2")
	text = strings.NewReplacer("(", " , ", ")", " , ", " - ", " , ", "–", " , ", "\n", " . ", "|", " ").Replace(text)
	for _, written := range strings.Fields(quotation.ReplaceAllString(text, " | $0 | ")) {
		if written == "|" {
			quoted = !quoted
			continue
		}
		written = strings.Trim(written, "[]\"“”'‘’")
		word := strings.TrimRight(written, ".,:;!?…\"”'’")
		mark, folded := written[len(word):], strings.ReplaceAll(segment.Fold(word), "’", "'")
		switch {
		case strings.ContainsAny(folded, "/@."):
			folded = "?" // a city in a link says nothing about the audience
		case folded == "ama", folded == "fakat", folded == "ancak":
			word, mark, folded = "", ",", ""
		}
		if folded != "" {
			add(word, folded)
		}
		last := len(b.words) - 1
		switch {
		case mark == "":
		case mark[0] == ',' && last >= 0 && listed.MatchString(b.words[last]):
			add(written[len(word):], ",")
		default:
			if mark = mark[:1]; mark != "," && mark != ":" {
				mark = "."
			}
			add("", mark)
			clause++
		}
	}
	return b
}

func (b *brief) text() string { return strings.Join(b.words, " ") }

// spans returns the first and the last word of each match.
func (b *brief) spans(pattern *regexp.Regexp) (spans [][2]int) {
	text := b.text()
	for _, at := range pattern.FindAllStringIndex(text, -1) {
		spans = append(spans, [2]int{strings.Count(text[:at[0]], " "), strings.Count(strings.TrimRight(text[:at[1]], " "), " ")})
	}
	return spans
}

// use takes out the words of a span, or only those that match a pattern.
func (b *brief) use(span [2]int, only *regexp.Regexp) (text string) {
	for i := span[0]; i <= span[1]; i++ {
		if only == nil || only.MatchString(b.words[i]) {
			text += b.words[i] + " "
			b.words[i] = "|"
		}
	}
	return text
}

// useGroups takes out the words that are in a group of a match.
func (b *brief) useGroups(pattern *regexp.Regexp) {
	text := b.text()
	for _, at := range pattern.FindAllStringSubmatchIndex(text, -1) {
		for i := 2; i < len(at); i += 2 {
			if at[i] >= 0 {
				b.use([2]int{strings.Count(text[:at[i]], " "), strings.Count(text[:at[i+1]], " ")}, nil)
			}
		}
	}
}

// take takes out every match and returns its words.
func (b *brief) take(pattern *regexp.Regexp) (text string) {
	for _, span := range b.spans(pattern) {
		text += b.use(span, nil)
	}
	return text
}

// negations takes out the clause before each negation that no pattern reads.
// Using only a part of it could give the opposite of what the brief says.
func (b *brief) negations() {
	for i, word := range b.words {
		reads := func(pattern *regexp.Regexp) bool {
			return slices.ContainsFunc(b.spans(pattern), func(span [2]int) bool { return span[1] == i })
		}
		if !negation.MatchString(word) || reads(exclusion) ||
			slices.ContainsFunc(activities, func(a activity) bool { return reads(a.phrase) }) {
			continue
		}
		b.unknown[b.clause[i]] = true
		for j := i; j >= 0 && b.clause[j] == b.clause[i]; j-- {
			b.words[j] = "|"
		}
	}
}

// products lists the clauses that say which product somebody bought.
func (b *brief) products() {
	text := b.text()
	for _, at := range product.FindAllStringSubmatchIndex(text, -1) {
		if at[2] < 0 {
			b.unknown[b.clause[strings.Count(text[:at[0]], " ")]] = true
		}
	}
}

// oneAudience lists the clauses with the people and the cities, unless they are
// one audience. "Ankara'ya SMS, İzmir'e mail" asks for two, and in "herkese
// Ankara'da indirim" the city is only a place.
func (b *brief) oneAudience(who, where [][2]int) {
	one := len(who) < 2 && len(where) < 2
	if one && len(where) == 1 && len(who) == 0 {
		one = !everyone.MatchString(b.text())
	} else if one && len(where) == 1 {
		city, first := where[0], who[0][0] // the same word in "Ankaralılara"
		one = city[0] <= first && b.clause[city[0]] == b.clause[first] &&
			link.MatchString(strings.Join(b.words[min(city[1]+1, first):first], " "))
	}
	if !one {
		for _, span := range slices.Concat(who, where) {
			b.unknown[b.clause[span[0]]] = true
		}
	}
}

// activity reads what people did in the first window that a rule can hold.
func (b *brief) activity(namesPeriod bool) (list []condition) {
	window, days := defaultDays, b.spans(days)
	if len(days) > 0 {
		window, _ = strconv.Atoi(b.words[days[0][0]+1])
	} else if namesPeriod {
		return nil
	}
	done := map[string]bool{}
	for _, a := range activities {
		spans := b.spans(a.phrase)
		if len(spans) == 0 || done[a.about] {
			continue
		}
		done[a.about] = true
		c := maps.Clone(a.becomes)
		c["within_days"] = window
		list = append(list, c)
		for _, span := range spans {
			b.use(span, phraseWord)
		}
	}
	if len(list) > 0 && len(days) > 0 {
		b.use(days[0], nil)
	}
	return list
}

// unsupported returns the clauses with an unknown word as they are written. The
// list has room for all words of the longest brief.
func (b *brief) unsupported() []string {
	clauses := make([]string, len(b.words))
	for i, written := range b.written {
		if b.unknown[b.clause[i]] {
			clauses[b.clause[i]] += " " + written
		}
	}
	parts := []string{}
	for _, clause := range clauses {
		parts = append(parts, split(clause)...)
	}
	if len(parts) > MaxUnsupported {
		return split(strings.Join(parts, ", "))
	}
	return parts
}

// split cuts text between words into parts that fit into the list.
func split(text string) (parts []string) {
	for _, word := range strings.Fields(strings.ReplaceAll(text, " ,", ",")) {
		if last := len(parts) - 1; last >= 0 && utf8.RuneCountInString(parts[last]+" "+word) <= MaxUnsupportedLength {
			parts[last] += " " + word
			continue
		}
		for piece := range slices.Chunk([]rune(word), MaxUnsupportedLength) {
			parts = append(parts, string(piece))
		}
	}
	return parts
}
