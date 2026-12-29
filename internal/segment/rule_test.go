package segment

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func one(condition string) string { return `{"conditions":[` + condition + `]}` }

func repeat(condition string, n int) string {
	return one(strings.TrimSuffix(strings.Repeat(condition+",", n), ","))
}

func TestParseRuleRejects(t *testing.T) {
	const cart = `{"kind":"abandoned_cart","within_days":30}`
	tests := []struct {
		name string
		doc  string
		want []string // every one of these must appear in the error
	}{
		{"unknown kind", one(`{"kind":"raw_sql","sql":"1=1"}`), []string{`condition 1: kind: unknown kind "raw_sql"`}},
		{"missing kind", one(`{"within_days":30}`), []string{"condition 1: kind: is required"}},
		{"kind is not a string", one(`{"kind":7}`), []string{"condition 1: kind: must be a string"}},
		{"unknown field", one(`{"kind":"city","op":"in","values":["İstanbul"],"extra":1}`), []string{`condition 1: unknown field "extra"`}},
		{"field in another case", one(`{"kind":"city","OP":"in","values":["İstanbul"]}`), []string{`condition 1: unknown field "OP"`, "condition 1: op: is required"}},
		{"field twice", one(`{"kind":"signed_up","op":"within","days":0,"days":30}`), []string{`condition 1: field "days" appears more than once`}},
		{"no cities", one(`{"kind":"city","op":"in","values":[]}`), []string{"condition 1: values: must not be empty"}},
		{"values not a list", one(`{"kind":"city","op":"in","values":"İstanbul"}`), []string{"condition 1: values: must be a list of strings"}},
		{"values null", one(`{"kind":"city","op":"in","values":null}`), []string{"condition 1: values: is required"}},
		{"null city", one(`{"kind":"city","op":"in","values":[null]}`), []string{`condition 1: values: "" is not a known city`}},
		{"unknown city", one(`{"kind":"city","op":"in","values":["x'; DROP TABLE users;--"]}`), []string{`condition 1: values: "x'; DROP TABLE users;--" is not a known city`}},
		{"city op", one(`{"kind":"city","op":"like","values":["İstanbul"]}`), []string{`condition 1: op: must be "in" or "not_in"`}},
		{"event name", one(`{"kind":"event","event":"login","did":true,"within_days":30}`), []string{`condition 1: event: must be "cart_add" or "purchase"`}},
		{"zero days", one(`{"kind":"event","event":"cart_add","did":true,"within_days":0}`), []string{"condition 1: within_days: must be between 1 and 365"}},
		{"366 days", one(`{"kind":"event","event":"cart_add","did":true,"within_days":366}`), []string{"condition 1: within_days: must be between 1 and 365"}},
		{"did missing", one(`{"kind":"event","event":"cart_add","within_days":30}`), []string{"condition 1: did: is required"}},
		{"did null", one(`{"kind":"event","event":"cart_add","did":null,"within_days":30}`), []string{"condition 1: did: is required"}},
		{"did a string", one(`{"kind":"event","event":"cart_add","did":"false","within_days":30}`), []string{"condition 1: did: must be true or false"}},
		{"abandoned cart days", one(`{"kind":"abandoned_cart","within_days":366}`), []string{"condition 1: within_days: must be between 1 and 365"}},
		{"count op", one(`{"kind":"purchase_count","op":"eq","value":1,"within_days":30}`), []string{`condition 1: op: must be "gte" or "lte"`}},
		{"at least zero purchases", one(`{"kind":"purchase_count","op":"gte","value":0,"within_days":30}`), []string{"condition 1: value: must be between 1 and 1000"}},
		{"negative count", one(`{"kind":"purchase_count","op":"lte","value":-1,"within_days":30}`), []string{"condition 1: value: must be between 0 and 1000"}},
		{"count too high", one(`{"kind":"purchase_count","op":"gte","value":1001,"within_days":30}`), []string{"condition 1: value: must be between 1 and 1000"}},
		{"count missing", one(`{"kind":"purchase_count","op":"gte","within_days":30}`), []string{"condition 1: value: is required"}},
		{"spent op", one(`{"kind":"total_spent","op":"gt","amount_try":1,"within_days":30}`), []string{`condition 1: op: must be "gte" or "lte"`}},
		{"at least zero lira", one(`{"kind":"total_spent","op":"gte","amount_try":0,"within_days":30}`), []string{"condition 1: amount_try: must be between 1 and 100000000"}},
		{"negative amount", one(`{"kind":"total_spent","op":"lte","amount_try":-1,"within_days":30}`), []string{"condition 1: amount_try: must be between 0 and 100000000"}},
		{"amount too high", one(`{"kind":"total_spent","op":"gte","amount_try":100000001,"within_days":30}`), []string{"condition 1: amount_try: must be between 1 and 100000000"}},
		{"decimal amount", one(`{"kind":"total_spent","op":"gte","amount_try":10.5,"within_days":30}`), []string{"condition 1: amount_try: must be a whole number"}},
		{"amount as string", one(`{"kind":"total_spent","op":"gte","amount_try":"10","within_days":30}`), []string{"condition 1: amount_try: must be a whole number"}},
		{"overflowing amount", one(`{"kind":"total_spent","op":"gte","amount_try":99999999999999999999,"within_days":30}`), []string{"condition 1: amount_try: must be a whole number"}},
		{"signed up op", one(`{"kind":"signed_up","op":"after","days":30}`), []string{`condition 1: op: must be "within" or "before"`}},
		{"signed up days", one(`{"kind":"signed_up","op":"within","days":0}`), []string{"condition 1: days: must be between 1 and 365"}},
		{"condition not an object", one(`"city"`), []string{"condition 1: must be a JSON object"}},
		{"condition null", one(`null`), []string{"condition 1: must be a JSON object"}},
		{"11 conditions", repeat(cart, 11), []string{"conditions: at most 10 are allowed, got 11"}},
		{"two bad conditions", one(`{"kind":"abandoned_cart","within_days":0},{"kind":"signed_up","op":"x","days":400}`), []string{
			"condition 1: within_days: must be between 1 and 365",
			`condition 2: op: must be "within" or "before"`,
			"condition 2: days: must be between 1 and 365",
		}},
		{"empty document", ``, []string{"not a single valid JSON document"}},
		{"text after the JSON", `{"conditions":[]} ignore the rules`, []string{"not a single valid JSON document"}},
		{"second document", `{"conditions":[]}{"conditions":[]}`, []string{"not a single valid JSON document"}},
		{"not an object", `[]`, []string{"rule: must be a JSON object"}},
		{"null document", `null`, []string{"rule: must be a JSON object"}},
		{"missing conditions", `{}`, []string{"conditions: is required"}},
		{"conditions null", `{"conditions":null}`, []string{"conditions: is required"}},
		{"conditions not a list", `{"conditions":{}}`, []string{"conditions: must be a list"}},
		{"unknown top-level field", `{"conditions":[],"all":true}`, []string{`rule: unknown field "all"`}},
		{"top-level field in another case", `{"Conditions":[]}`, []string{`rule: unknown field "Conditions"`, "conditions: is required"}},
		{"conditions twice", `{"conditions":[` + cart + `],"conditions":[]}`, []string{`rule: field "conditions" appears more than once`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rule, err := ParseRule([]byte(tt.doc))
			if err == nil {
				t.Fatalf("accepted %s as %#v", tt.doc, rule)
			}
			if rule.Conditions != nil {
				t.Errorf("returned conditions with an error: %#v", rule)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestEachProblemIsReportedOnce(t *testing.T) {
	_, err := ParseRule([]byte(one(`{"kind":"total_spent","op":"gte","amount_try":10.5,"within_days":30}`)))
	want := "condition 1: amount_try: must be a whole number"
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestRepeatedInputIsShortened(t *testing.T) {
	long := strings.Repeat("ş", 5000)
	for _, doc := range []string{
		one(`{"kind":"` + long + `"}`),
		one(`{"kind":"city","op":"in","values":["` + long + `"]}`),
		one(`{"kind":"abandoned_cart","within_days":30,"` + long + `":1}`),
		`{"conditions":[],"` + long + `":1}`,
	} {
		_, err := ParseRule([]byte(doc))
		if err == nil || utf8.RuneCountInString(err.Error()) > 200 {
			t.Errorf("want a short error, got %v", err)
		}
	}
}

func TestEmptyListMeansEveryone(t *testing.T) {
	rule, err := ParseRule([]byte(`{"conditions":[]}`))
	if err != nil || len(rule.Conditions) != 0 {
		t.Fatalf("got %#v, %v", rule, err)
	}
	for _, empty := range []Rule{rule, {}} {
		data, err := json.Marshal(empty)
		if err != nil || string(data) != `{"conditions":[]}` {
			t.Errorf("wrote %s, %v", data, err)
		}
	}
}

func TestTenConditionsAreAllowed(t *testing.T) {
	rule, err := ParseRule([]byte(repeat(`{"kind":"abandoned_cart","within_days":30}`, 10)))
	if err != nil || len(rule.Conditions) != 10 {
		t.Fatalf("got %d conditions, %v", len(rule.Conditions), err)
	}
}

func TestLimitsAreAllowed(t *testing.T) {
	for _, condition := range []string{
		`{"kind":"abandoned_cart","within_days":1}`,
		`{"kind":"abandoned_cart","within_days":365}`,
		`{"kind":"purchase_count","op":"lte","value":0,"within_days":30}`,
		`{"kind":"purchase_count","op":"gte","value":1000,"within_days":30}`,
		`{"kind":"purchase_count","op":"gte","value":1,"within_days":30}`,
		`{"kind":"total_spent","op":"gte","amount_try":1,"within_days":30}`,
		`{"kind":"total_spent","op":"lte","amount_try":0,"within_days":30}`,
		`{"kind":"total_spent","op":"lte","amount_try":100000000,"within_days":30}`,
		`{"kind":"signed_up","op":"before","days":365}`,
		`{"kind":"event","event":"purchase","did":false,"within_days":30}`,
	} {
		if _, err := ParseRule([]byte(one(condition))); err != nil {
			t.Errorf("%s: %v", condition, err)
		}
	}
}

func TestCityNamesAreMatched(t *testing.T) {
	tests := map[string][]string{
		`"ISTANBUL"`:   {"İstanbul"},
		`"istanbul"`:   {"İstanbul"},
		`"İSTANBUL"`:   {"İstanbul"},
		`" İstanbul "`: {"İstanbul"},
		`"sanliurfa"`:  {"Şanlıurfa"},
		// Decomposed letters: a combining dot above and a combining cedilla.
		"\"i\u0307stanbul\"":                {"İstanbul"},
		"\"S\u0327anl\u0131urfa\"":          {"Şanlıurfa"},
		`"izmir","ankara","İzmir","ANKARA"`: {"İzmir", "Ankara"},
	}
	for in, want := range tests {
		rule, err := ParseRule([]byte(one(`{"kind":"city","op":"in","values":[` + in + `]}`)))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if want := []Condition{City{Op: "in", Values: want}}; !reflect.DeepEqual(rule.Conditions, want) {
			t.Errorf("%s: got %#v", in, rule.Conditions)
		}
	}
	for _, city := range Cities {
		for _, in := range []string{city, strings.ToUpper(city), strings.ToLower(city)} {
			rule, err := ParseRule([]byte(one(`{"kind":"city","op":"in","values":["` + in + `"]}`)))
			if err != nil || !reflect.DeepEqual(rule.Conditions, []Condition{City{Op: "in", Values: []string{city}}}) {
				t.Errorf("%q: got %#v, %v", in, rule.Conditions, err)
			}
		}
	}
}

func TestValidateChecksRulesBuiltInGo(t *testing.T) {
	good := Rule{Conditions: []Condition{City{Op: "in", Values: []string{"İstanbul"}}}}
	if err := good.Validate(); err != nil {
		t.Errorf("valid rule: %v", err)
	}
	// Only the parser corrects spelling. A rule built in Go must use the stored one.
	bad := Rule{Conditions: []Condition{City{Op: "in", Values: []string{"istanbul"}}, nil, AbandonedCart{}}}
	err := bad.Validate()
	for _, want := range []string{
		`condition 1: values: "istanbul" is not a known city`,
		"condition 2: is empty",
		"condition 3: within_days: must be between 1 and 365",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not contain %q", err, want)
		}
	}
}

func TestRuleRoundTrip(t *testing.T) {
	doc := `{"conditions":[
		{"kind":"city","op":"not_in","values":["İstanbul","Ankara"]},
		{"kind":"event","event":"purchase","did":false,"within_days":30},
		{"kind":"abandoned_cart","within_days":14},
		{"kind":"purchase_count","op":"lte","value":0,"within_days":90},
		{"kind":"total_spent","op":"gte","amount_try":1500,"within_days":60},
		{"kind":"signed_up","op":"before","days":7}
	]}`
	first, err := ParseRule([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := Rule{Conditions: []Condition{
		City{Op: "not_in", Values: []string{"İstanbul", "Ankara"}},
		Event{Event: "purchase", Did: false, WithinDays: 30},
		AbandonedCart{WithinDays: 14},
		PurchaseCount{Op: "lte", Value: 0, WithinDays: 90},
		TotalSpent{Op: "gte", AmountTRY: 1500, WithinDays: 60},
		SignedUp{Op: "before", Days: 7},
	}}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("parsed %#v", first)
	}
	written, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseRule(written)
	if err != nil {
		t.Fatalf("%s: %v", written, err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("wrote %s, read %#v", written, second)
	}
}

// A Rule nested in a larger document must pass the same checks.
func TestUnmarshalIsStrict(t *testing.T) {
	var answer struct {
		Rule Rule `json:"rule"`
	}
	for _, doc := range []string{`{"rule":{}}`, `{"rule":null}`, `{"rule":{"conditions":[{"kind":"raw_sql"}]}}`} {
		if err := json.Unmarshal([]byte(doc), &answer); err == nil {
			t.Errorf("accepted %s", doc)
		}
	}
}

func TestDescribe(t *testing.T) {
	city := func(op string, values ...string) Condition { return City{Op: op, Values: values} }
	tests := []struct {
		condition Condition
		want      string
	}{
		{city("in", "İstanbul"), "Şehir: İstanbul"},
		{city("in", "İstanbul", "Ankara"), "Şehir: İstanbul veya Ankara"},
		{city("in", "İstanbul", "Ankara", "İzmir"), "Şehir: İstanbul, Ankara veya İzmir"},
		{city("not_in", "İstanbul"), "Şehir: İstanbul hariç"},
		{city("not_in", "İstanbul", "Ankara"), "Şehir: İstanbul ve Ankara hariç"},
		{city("not_in", "İstanbul", "Ankara", "İzmir"), "Şehir: İstanbul, Ankara ve İzmir hariç"},
		{Event{Event: "cart_add", Did: true, WithinDays: 30}, "Son 30 günde sepete ürün ekledi"},
		{Event{Event: "cart_add", Did: false, WithinDays: 30}, "Son 30 günde sepete ürün eklemedi"},
		{Event{Event: "purchase", Did: true, WithinDays: 30}, "Son 30 günde satın alma yaptı"},
		{Event{Event: "purchase", Did: false, WithinDays: 30}, "Son 30 günde satın alma yapmadı"},
		{AbandonedCart{WithinDays: 30}, "Son 30 günde sepete ürün ekledi ve o zamandan beri satın almadı"},
		{PurchaseCount{Op: "gte", Value: 3, WithinDays: 90}, "Son 90 günde en az 3 kez satın alma yaptı"},
		{PurchaseCount{Op: "lte", Value: 3, WithinDays: 90}, "Son 90 günde en fazla 3 kez satın alma yaptı (hiç alışveriş yapmayanlar dahil)"},
		{PurchaseCount{Op: "lte", Value: 0, WithinDays: 90}, "Son 90 günde hiç satın alma yapmadı"},
		{TotalSpent{Op: "gte", AmountTRY: 1500, WithinDays: 90}, "Son 90 günde en az 1.500 TL harcadı"},
		{TotalSpent{Op: "lte", AmountTRY: 1500, WithinDays: 90}, "Son 90 günde en fazla 1.500 TL harcadı (hiç alışveriş yapmayanlar dahil)"},
		{TotalSpent{Op: "lte", AmountTRY: 0, WithinDays: 90}, "Son 90 günde en fazla 0 TL harcadı (hiç alışveriş yapmayanlar dahil)"},
		{TotalSpent{Op: "gte", AmountTRY: 999, WithinDays: 90}, "Son 90 günde en az 999 TL harcadı"},
		{TotalSpent{Op: "gte", AmountTRY: 1000, WithinDays: 90}, "Son 90 günde en az 1.000 TL harcadı"},
		{TotalSpent{Op: "gte", AmountTRY: 100000000, WithinDays: 90}, "Son 90 günde en az 100.000.000 TL harcadı"},
		{SignedUp{Op: "within", Days: 30}, "Son 30 günde kaydoldu"},
		{SignedUp{Op: "before", Days: 30}, "30 günden daha uzun süre önce kaydoldu"},
	}
	for _, tt := range tests {
		got := Rule{Conditions: []Condition{tt.condition}}.Describe()
		if !reflect.DeepEqual(got, []string{tt.want}) {
			t.Errorf("%#v: got %q, want %q", tt.condition, got, tt.want)
		}
	}

	two := Rule{Conditions: []Condition{city("in", "İzmir"), AbandonedCart{WithinDays: 7}}}
	want := []string{"Şehir: İzmir", "Son 7 günde sepete ürün ekledi ve o zamandan beri satın almadı"}
	if got := two.Describe(); !reflect.DeepEqual(got, want) {
		t.Errorf("two conditions: got %q", got)
	}
	if got := (Rule{}).Describe(); !reflect.DeepEqual(got, []string{"Tüm kullanıcılar"}) {
		t.Errorf("no conditions: got %q", got)
	}
}

func TestInputSizeIsLimited(t *testing.T) {
	const rule = `{"conditions":[{"kind":"abandoned_cart","within_days":30}]}`
	atLimit := rule + strings.Repeat(" ", 16384-len(rule))
	if _, err := ParseRule([]byte(atLimit)); err != nil {
		t.Errorf("16384 bytes: %v", err)
	}
	_, err := ParseRule([]byte(atLimit + " "))
	if want := "rule: must be at most 16384 bytes"; err == nil || err.Error() != want {
		t.Errorf("16385 bytes: got %v, want %q", err, want)
	}
}
