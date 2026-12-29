package segment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

const (
	maxConditions = 10
	// maxRuleBytes bounds the work and the size of the errors. A real rule is a few KB.
	maxRuleBytes = 16 * 1024
)

// Condition is one test a user has to pass.
type Condition interface {
	// Kind is the name of the condition in JSON.
	Kind() string
	// Validate reports every field with a value that isn't allowed.
	Validate() error
	// Describe says in Turkish what a valid condition selects.
	Describe() string
	// where returns a fixed piece of SQL that is true for the users selected, and
	// adds its values to a.
	where(a *args, now time.Time) string
}

// Rule selects the users who match all of its conditions. No conditions means everyone.
type Rule struct {
	Conditions []Condition
}

// ParseRule reads a rule from JSON that can't be trusted. It accepts only the
// exact field names and types, corrects the spelling of city names, and reports
// every problem it finds.
func ParseRule(data []byte) (Rule, error) {
	if len(data) > maxRuleBytes {
		return Rule{}, fmt.Errorf("rule: must be at most %d bytes", maxRuleBytes)
	}
	if !json.Valid(data) {
		return Rule{}, errors.New("rule: not a single valid JSON document")
	}
	top, errs := readObject(data)
	if top == nil {
		return Rule{}, fmt.Errorf("rule: %w", errors.Join(errs...))
	}
	for i := range errs {
		errs[i] = fmt.Errorf("rule: %w", errs[i])
	}
	for _, name := range top.names() {
		if name != "conditions" {
			errs = append(errs, fmt.Errorf("rule: unknown field %s", quote(name)))
		}
	}

	// A missing or null list must not be read as an empty one, which means everyone.
	var list []json.RawMessage
	if raw, ok := top["conditions"]; !ok || isNull(raw) {
		errs = append(errs, errors.New("conditions: is required"))
	} else if json.Unmarshal(raw, &list) != nil {
		errs = append(errs, errors.New("conditions: must be a list"))
	}
	errs = append(errs, checkCount(len(list)))

	rule := Rule{Conditions: make([]Condition, len(list))}
	for i, raw := range list {
		condition, problems := parseCondition(raw)
		errs = append(errs, numbered(i, problems)...)
		rule.Conditions[i] = condition
	}
	if err := errors.Join(errs...); err != nil {
		return Rule{}, err
	}
	return rule, nil
}

// Validate checks a rule, including one that was built in Go.
func (r Rule) Validate() error {
	errs := []error{checkCount(len(r.Conditions))}
	for i, condition := range r.Conditions {
		if condition == nil {
			errs = append(errs, numbered(i, []error{errors.New("is empty")})...)
			continue
		}
		errs = append(errs, numbered(i, split(condition.Validate()))...)
	}
	return errors.Join(errs...)
}

// Describe lists in Turkish what the rule selects, one line per condition.
func (r Rule) Describe() []string {
	if len(r.Conditions) == 0 {
		return []string{"Tüm kullanıcılar"}
	}
	lines := make([]string, len(r.Conditions))
	for i, condition := range r.Conditions {
		lines[i] = condition.Describe()
	}
	return lines
}

// MarshalJSON writes the form that ParseRule reads.
func (r Rule) MarshalJSON() ([]byte, error) {
	list := make([]map[string]any, len(r.Conditions))
	for i, condition := range r.Conditions {
		data, err := json.Marshal(condition)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &list[i]); err != nil {
			return nil, err
		}
		if list[i] == nil {
			return nil, fmt.Errorf("condition %d: is empty", i+1)
		}
		list[i]["kind"] = condition.Kind()
	}
	return json.Marshal(map[string]any{"conditions": list})
}

// UnmarshalJSON applies ParseRule, so that decoding a larger document can't skip the checks.
func (r *Rule) UnmarshalJSON(data []byte) error {
	rule, err := ParseRule(data)
	if err != nil {
		return err
	}
	*r = rule
	return nil
}

// parseCondition reads one element of the list. The condition is only usable
// when there are no problems.
func parseCondition(data []byte) (Condition, []error) {
	object, problems := readObject(data)
	if object == nil {
		return nil, problems
	}
	f := &fields{left: object, failed: map[string]bool{}}
	kind := f.str("kind")
	if f.failed["kind"] {
		return nil, append(problems, f.errs...)
	}
	read, ok := readers[kind]
	if !ok {
		return nil, append(problems, fieldError{"kind", "unknown kind " + quote(kind)})
	}
	condition := read(f)
	problems = append(problems, f.errs...)
	for _, name := range f.left.names() {
		problems = append(problems, fmt.Errorf("unknown field %s", quote(name)))
	}
	for _, err := range split(condition.Validate()) {
		// A field that couldn't be read is already reported.
		var invalid fieldError
		if errors.As(err, &invalid) && f.failed[invalid.field] {
			continue
		}
		problems = append(problems, err)
	}
	return condition, problems
}

// object holds the members of a JSON object by their exact names.
type object map[string]json.RawMessage

func (o object) names() []string {
	names := make([]string, 0, len(o))
	for name := range o {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// readObject reads a valid JSON value as an object. encoding/json would match
// field names in any case and let a repeated name replace the earlier value, so
// names are kept exactly and repeats are reported. The object is nil when the
// value is something else.
func readObject(data []byte) (object, []error) {
	notObject := []error{errors.New("must be a JSON object")}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, notObject
	}
	members := object{}
	var errs []error
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || decoder.Decode(&value) != nil {
			return nil, notObject
		}
		if _, repeated := members[name]; repeated {
			errs = append(errs, fmt.Errorf("field %s appears more than once", quote(name)))
		}
		members[name] = value
	}
	return members, errs
}

// fields reads the members of one condition, removing each as it goes.
type fields struct {
	left   object
	failed map[string]bool
	errs   []error
}

func (f *fields) read(name string, into any, expected string) {
	raw, ok := f.left[name]
	delete(f.left, name)
	switch {
	case !ok || isNull(raw):
		f.fail(name, "is required")
	case json.Unmarshal(raw, into) != nil:
		f.fail(name, "must be "+expected)
	}
}

func (f *fields) fail(name, problem string) {
	f.failed[name] = true
	f.errs = append(f.errs, fieldError{name, problem})
}

func (f *fields) str(name string) (value string) {
	f.read(name, &value, "a string")
	return value
}

func (f *fields) boolean(name string) (value bool) {
	f.read(name, &value, "true or false")
	return value
}

func (f *fields) integer(name string) (value int) {
	f.read(name, &value, "a whole number")
	return value
}

func (f *fields) strings(name string) (value []string) {
	f.read(name, &value, "a list of strings")
	return value
}

// fieldError is a problem with one field of a condition.
type fieldError struct{ field, problem string }

func (e fieldError) Error() string { return e.field + ": " + e.problem }

func checkCount(n int) error {
	if n > maxConditions {
		return fmt.Errorf("conditions: at most %d are allowed, got %d", maxConditions, n)
	}
	return nil
}

// numbered prefixes problems with the position of their condition, counting from 1.
func numbered(index int, problems []error) []error {
	out := make([]error, len(problems))
	for i, err := range problems {
		out[i] = fmt.Errorf("condition %d: %w", index+1, err)
	}
	return out
}

// split undoes errors.Join.
func split(err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	if err != nil {
		return []error{err}
	}
	return nil
}

func isNull(raw json.RawMessage) bool { return string(raw) == "null" }

// quote makes untrusted text safe and short enough to repeat in an error.
func quote(s string) string {
	const limit = 40
	if runes := []rune(s); len(runes) > limit {
		s = string(runes[:limit]) + "..."
	}
	return strconv.Quote(s)
}
