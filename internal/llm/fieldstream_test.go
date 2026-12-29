package llm_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/strictjson"
)

var messageFields = []string{"sms_body", "email_subject", "email_body"}

// stream writes the pieces and returns the joined text of each field.
func stream(t *testing.T, pieces ...string) map[string]string {
	t.Helper()
	got := map[string]string{}
	s := llm.NewFieldStream(func(field, text string) {
		if text == "" {
			t.Errorf("%s: passed on an empty text", field)
		}
		got[field] += text
	})
	for _, piece := range pieces {
		if n, err := s.Write([]byte(piece)); n != len(piece) || err != nil {
			t.Fatalf("Write returned %d, %v for %d bytes", n, err, len(piece))
		}
	}
	return got
}

const splitDoc = ` { "sms_body" : "Satır\nsonu \"tırnak\" \u0131 \ud83d\ude00 {{first_name}} ş😀",
	"note":"\ud83d\ude00 not for the screen", "email_subj\u0065ct":"\\ \/ \b\f\r\t\u00e7\uD83C\uDF81", "email_body" : "" } `

func TestFieldStreamAnySplit(t *testing.T) {
	var want map[string]string
	if err := json.Unmarshal([]byte(splitDoc), &want); err != nil {
		t.Fatal(err)
	}
	check := func(got map[string]string, how string) {
		for _, field := range messageFields {
			if got[field] != want[field] {
				t.Fatalf("%s: %s is %q, want %q", how, field, got[field], want[field])
			}
		}
		if _, ok := got["note"]; ok {
			t.Fatalf("%s: passed on a field it doesn't know", how)
		}
	}
	check(stream(t, splitDoc), "in one piece")
	check(stream(t, strings.Split(splitDoc, "")...), "by character")
	single := make([]string, len(splitDoc))
	for i := range len(splitDoc) {
		single[i] = splitDoc[i : i+1]
		check(stream(t, splitDoc[:i], splitDoc[i:]), "cut in two")
	}
	check(stream(t, single...), "byte by byte")
}

// What is on the screen at any moment must be the start of the final text.
func TestFieldStreamNeverRunsAhead(t *testing.T) {
	var want map[string]string
	if err := json.Unmarshal([]byte(splitDoc), &want); err != nil {
		t.Fatal(err)
	}
	for end := range len(splitDoc) {
		for field, text := range stream(t, splitDoc[:end]) {
			if !strings.HasPrefix(want[field], text) || !utf8.ValidString(text) {
				t.Fatalf("after %d bytes %s is %q, the final text is %q", end, field, text, want[field])
			}
		}
	}
	for doc, want := range map[string]string{
		`{"sms_body":"aş`:                  "aş",
		"{\"sms_body\":\"a\xc5":            "a",
		"{\"sms_body\":\"a\xf0\x9f\x98":    "a",
		`{"sms_body":"a\`:                  "a",
		`{"sms_body":"a\u013`:              "a",
		`{"sms_body":"a\ud83d`:             "a",
		`{"sms_body":"a\ud83d\`:            "a",
		`{"sms_body":"a\ud83d\ude0`:        "a",
		`{"sms_body":"a\ud83dx`:            "a\ufffdx",
		`{"sms_body":"a\ud83d\ud83d`:       "a\ufffd",
		`{"sms_body":"a\ud83d\ud83d\ude00`: "a\ufffd😀",
		`{"sms_body":"a\ude00`:             "a\ufffd",
		`{"sms_body":"a\ud83d\n`:           "a\ufffd\n",
		`{"sms_body":"a\ud83d"`:            "a\ufffd",
	} {
		if got := stream(t, doc)["sms_body"]; got != want {
			t.Errorf("%q: got %q, want %q", doc, got, want)
		}
	}
}

// Broken JSON, or JSON of another shape, only stops the text. The check of the
// whole answer decides what happens to it.
func TestFieldStreamStops(t *testing.T) {
	for doc, want := range map[string]string{
		`Here it is: {"sms_body":"a"}`:                     "",
		`[{"sms_body":"a"}]`:                               "",
		`{"sms_body":"a"} {"email_body":"b"}`:              "a",
		`{"sms_body":"a" "email_body":"b"}`:                "a",
		`{,"sms_body":"a"}`:                                "",
		`{"sms_body" "a"}`:                                 "",
		`{"sms_body":"a\x","email_body":"b"}`:              "a",
		`{"sms_body":"a\u01g1b"}`:                          "a",
		"{\"sms_body\":\"a\nb\",\"email_body\":\"b\"}":     "a",
		`{"sms_body":null,"email_body":"b"}`:               "",
		`{"other":{"sms_body":"a"},"email_body":"b"}`:      "",
		`{"other":["a"],"sms_body":"a"}`:                   "",
		`{"SMS_BODY":"a"}`:                                 "",
		`{"sms_body` + strings.Repeat("x", 100) + `":"a"}`: "",
		`{"sms_body":"a","sms_body":"b","email_body":"c"}`: "a",
	} {
		var got string
		for _, text := range stream(t, doc) {
			got += text
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", doc, got, want)
		}
	}
}

func FuzzFieldStream(f *testing.F) {
	f.Add([]byte(splitDoc), 40)
	f.Add([]byte("{\"sms_body\":\"\xc5\\ud83d\xe2\x82\\u0131\"}"), 14)
	f.Add([]byte(`{"email_body":"a","other":1,"sms_body":"b"}`), 3)
	f.Fuzz(func(t *testing.T, doc []byte, cut int) {
		cut = max(0, min(cut, len(doc)))
		got := map[string]string{}
		s := llm.NewFieldStream(func(field, text string) { got[field] += text })
		s.Write(doc[:cut])
		s.Write(doc[cut:])

		object, errs := strictjson.ReadObject(doc)
		if object == nil || errs != nil {
			return
		}
		onlyText := true
		for _, raw := range object {
			onlyText = onlyText && raw[0] == '"'
		}
		for _, field := range messageFields {
			var want string
			if raw, ok := object[field]; ok && raw[0] == '"' {
				if err := json.Unmarshal(raw, &want); err != nil {
					t.Fatal(err)
				}
			}
			// Other values than text stop the stream, so less may arrive.
			if onlyText && got[field] != want || !strings.HasPrefix(want, got[field]) {
				t.Errorf("%q cut at %d: %s is %q, want %q", doc, cut, field, got[field], want)
			}
		}
	})
}
