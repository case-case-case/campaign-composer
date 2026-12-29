package strictjson_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"campaigncomposer/internal/strictjson"
)

func TestReadObject(t *testing.T) {
	object, errs := strictjson.ReadObject([]byte(` {"b":[1, 2],"a":null,"A":"x"} `))
	if errs != nil {
		t.Fatal(errs)
	}
	// Names in another case are other names.
	if names := object.Names(); !slices.Equal(names, []string{"A", "a", "b"}) {
		t.Errorf("names are %q", names)
	}
	if string(object["b"]) != "[1, 2]" || string(object["a"]) != "null" || string(object["A"]) != `"x"` {
		t.Errorf("got %s", object)
	}
	if object, errs := strictjson.ReadObject([]byte(`{}`)); object == nil || errs != nil {
		t.Errorf("empty object: got %v, %v", object, errs)
	}
}

func TestReadObjectRejects(t *testing.T) {
	const invalid, notObject = "not a single valid JSON document", "must be a JSON object"
	for doc, want := range map[string]string{
		``:                   invalid,
		`{"a":1`:             invalid,
		`{"a":1} x`:          invalid,
		`{"a":1}{"b":2}`:     invalid,
		`{"a":1,}`:           invalid,
		`null`:               notObject,
		`[{"a":1}]`:          notObject,
		`"{}"`:               notObject,
		`{"a":1,"a":1}`:      `field "a" appears more than once`,
		`{"a":1,"\u0061":2}`: `field "a" appears more than once`,
	} {
		object, errs := strictjson.ReadObject([]byte(doc))
		if err := errors.Join(errs...); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", doc, err, want)
		}
		if (want == invalid || want == notObject) && object != nil {
			t.Errorf("%s: returned %v", doc, object)
		}
	}
}

func TestQuote(t *testing.T) {
	if got := strictjson.Quote("a\n\"b\""); got != `"a\n\"b\""` {
		t.Errorf("got %s", got)
	}
	if got := strictjson.Quote(strings.Repeat("ş", 5000)); utf8.RuneCountInString(got) > 50 {
		t.Errorf("got %d characters", utf8.RuneCountInString(got))
	}
}
