package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"campaigncomposer/internal/content"
	"campaigncomposer/internal/strictjson"
)

// maxBody is how many bytes a request may have.
const maxBody = 256 << 10

// body holds the fields of a request and collects what is wrong with them. Read
// each field with optional or required, and then call err.
type body struct {
	left     strictjson.Object // fields that haven't been read
	problems []content.Problem
}

// readBody reads a JSON object by its exact names. Requiring the JSON type also
// keeps out a form on another website, which can't set it.
func readBody(w http.ResponseWriter, r *http.Request) (*body, error) {
	unreadable := func(message string) (*body, error) {
		e := badInput()
		e.Message = message
		return nil, e
	}
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		return unreadable("İstek JSON olmalı (Content-Type: application/json).")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if _, tooLong := errors.AsType[*http.MaxBytesError](err); tooLong {
		return unreadable("İstek çok uzun, en fazla 256 KB olabilir.")
	}
	if err != nil {
		return unreadable("İstek sonuna kadar okunamadı.")
	}
	object, errs := strictjson.ReadObject(data)
	switch {
	case object == nil:
		return unreadable("İstek geçerli bir JSON nesnesi değil.")
	case len(errs) > 0:
		return unreadable("İstekte aynı alan birden fazla kez var.")
	}
	return &body{left: object}, nil
}

// optional returns the value of a field, or nil if the field isn't there.
func optional[T any](b *body, name string) *T {
	raw, ok := b.left[name]
	if !ok {
		return nil
	}
	delete(b.left, name)
	var value T
	// null would leave the value as it is, without an error.
	if string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
		b.refuse(name, "invalid", "Bu alanın değeri geçersiz.")
		return nil
	}
	return &value
}

// required returns the value of a field that has to be there.
func required[T any](b *body, name string) T {
	var zero T
	if _, ok := b.left[name]; !ok {
		b.refuse(name, "missing", "Bu alan eksik.")
		return zero
	}
	if value := optional[T](b, name); value != nil {
		return *value
	}
	return zero
}

func (b *body) refuse(field, code, message string) {
	b.problems = append(b.problems, content.Problem{Field: field, Code: code, Message: message})
}

// err says what is wrong, including fields that nobody has read.
func (b *body) err() error {
	if names := b.left.Names(); len(names) > 0 {
		b.refuse("", "unknown", strictjson.Quote(names[0])+" diye bir alan yok.")
	}
	if len(b.problems) > 0 {
		return badInput(b.problems...)
	}
	return nil
}
