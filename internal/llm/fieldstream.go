package llm

import (
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// streamed are the fields whose text is passed on.
var streamed = []string{"sms_body", "email_subject", "email_body"}

// maxName is more than the longest of them. No more of a name is kept.
const maxName = 32

// position is what a FieldStream expects next.
type position int

const (
	beforeObject position = iota
	beforeName
	inName
	afterName
	beforeValue
	inValue
	afterValue
	stopped
)

// FieldStream reads the JSON object of a message answer while it arrives, and
// passes on the text of its known fields. What it has passed on is always the
// start of the final text: a character or an escape that isn't complete waits
// for the rest. It reads only strings. At anything else, a repeated field or
// broken JSON it stops passing on text, and leaves the verdict to the check of
// the whole answer.
type FieldStream struct {
	onText   func(field, text string)
	position position
	seen     []string // the known fields so far
	name     []byte   // the name being read, or read last
	known    bool     // whether the value being read belongs to a known field

	text   []byte // decoded, and not passed on yet
	char   []byte // the start of a character of several bytes
	escape []byte // the start of an escape
	high   rune   // the first half of a surrogate pair, or 0
}

// NewFieldStream returns a FieldStream that calls onText during Write, at most
// once for each field.
func NewFieldStream(onText func(field, text string)) *FieldStream {
	return &FieldStream{onText: onText}
}

// Write takes the next part of the JSON, cut anywhere. It never fails.
func (s *FieldStream) Write(p []byte) (int, error) {
	for _, b := range p {
		if s.position == inName || s.position == inValue {
			s.inString(b)
		} else {
			s.between(b)
		}
	}
	s.pass()
	return len(p), nil
}

// between reads a byte outside of a string.
func (s *FieldStream) between(b byte) {
	switch {
	case b == ' ', b == '\t', b == '\n', b == '\r', s.position == stopped:
	case s.position == beforeObject && b == '{', s.position == afterValue && b == ',':
		s.position = beforeName
	case s.position == beforeName && b == '"':
		s.position, s.name = inName, s.name[:0]
	case s.position == afterName && b == ':':
		s.position = beforeValue
	case s.position == beforeValue && b == '"':
		s.startValue()
	default:
		s.position = stopped
	}
}

func (s *FieldStream) startValue() {
	name := string(s.name)
	s.known = slices.Contains(streamed, name)
	switch {
	case !s.known:
		s.position = inValue
	case slices.Contains(s.seen, name):
		s.position = stopped
	default:
		s.position, s.seen = inValue, append(s.seen, name)
	}
}

// inString reads a byte of a name or a value, and decodes as encoding/json does.
func (s *FieldStream) inString(b byte) {
	if len(s.escape) > 0 {
		s.inEscape(b)
		return
	}
	if b >= utf8.RuneSelf {
		s.endPair()
		s.char = append(s.char, b)
		for len(s.char) > 0 && utf8.FullRune(s.char) {
			r, size := utf8.DecodeRune(s.char)
			s.add(r)
			s.char = s.char[size:]
		}
		return
	}
	// The character before this byte never got its last bytes.
	for range s.char {
		s.add(utf8.RuneError)
	}
	s.char = s.char[:0]
	switch {
	case b == '\\':
		// A first half waits, because this can be the start of the second.
		s.escape = append(s.escape, b)
	case b == '"':
		s.endPair()
		s.pass()
		if s.position == inName {
			s.position = afterName
		} else {
			s.position = afterValue
		}
	case b < ' ':
		s.position = stopped
	default:
		s.endPair()
		s.add(rune(b))
	}
}

// escapes are the escapes of one letter.
var escapes = map[byte]rune{
	'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t',
}

func (s *FieldStream) inEscape(b byte) {
	s.escape = append(s.escape, b)
	if s.escape[1] != 'u' {
		s.endPair()
		r, ok := escapes[b]
		if !ok {
			s.position = stopped
		} else {
			s.add(r)
		}
		s.escape = s.escape[:0]
		return
	}
	if len(s.escape) < len(`\u0000`) {
		return
	}
	n, err := strconv.ParseUint(string(s.escape[2:]), 16, 16)
	s.escape = s.escape[:0]
	if err != nil {
		s.position = stopped
		return
	}
	r := rune(n)
	if s.high != 0 {
		if both := utf16.DecodeRune(s.high, r); both != utf8.RuneError {
			s.high = 0
			s.add(both)
			return
		}
		s.endPair()
	}
	if utf16.IsSurrogate(r) && r < 0xDC00 {
		s.high = r
		return
	}
	s.add(r) // a second half on its own becomes U+FFFD
}

// endPair gives up on a first half that has no second one.
func (s *FieldStream) endPair() {
	if s.high != 0 {
		s.high = 0
		s.add(utf8.RuneError)
	}
}

func (s *FieldStream) add(r rune) {
	switch {
	case s.position == inValue && s.known:
		s.text = utf8.AppendRune(s.text, r)
	case s.position == inName && len(s.name) < maxName:
		s.name = utf8.AppendRune(s.name, r)
	}
}

func (s *FieldStream) pass() {
	if len(s.text) > 0 {
		s.onText(string(s.name), string(s.text))
		s.text = s.text[:0]
	}
}
