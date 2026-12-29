// Package strictjson reads JSON objects that can't be trusted. encoding/json
// matches field names in any case and lets a repeated name replace the earlier
// value, so {"rule":...,"RULE":...} would be read as something else than it says.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// Object holds the members of a JSON object by their exact names.
type Object map[string]json.RawMessage

// Names returns the names in order.
func (o Object) Names() []string {
	names := make([]string, 0, len(o))
	for name := range o {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// ReadObject reads data, which has to be exactly one JSON object. It reports
// each repeated name. The object is nil if data is anything else.
func ReadObject(data []byte) (Object, []error) {
	// The decoder below would accept an object that is followed by something
	// else, or that ends too early.
	if !json.Valid(data) {
		return nil, []error{errors.New("not a single valid JSON document")}
	}
	notObject := []error{errors.New("must be a JSON object")}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, notObject
	}
	members := Object{}
	var errs []error
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || decoder.Decode(&value) != nil {
			return nil, notObject
		}
		if _, repeated := members[name]; repeated {
			errs = append(errs, fmt.Errorf("field %s appears more than once", Quote(name)))
		}
		members[name] = value
	}
	return members, errs
}

// Quote makes untrusted text safe and short enough to repeat in an error.
func Quote(s string) string {
	const limit = 40
	if runes := []rune(s); len(runes) > limit {
		s = string(runes[:limit]) + "..."
	}
	return strconv.Quote(s)
}
