package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/content"
)

// apiError is an answer that says what went wrong. Both lists are always there.
type apiError struct {
	status               int
	Code                 string                  `json:"code"`
	Message              string                  `json:"message"`
	Problems             []content.Problem       `json:"problems"`
	MissingConfirmations []campaign.Confirmation `json:"missing_confirmations"`
}

func (e *apiError) Error() string { return e.Code }

// statusLeft is for the log only: the browser left before it got an answer.
const statusLeft = 499

// handler is a route that returns what went wrong instead of writing it. It must
// not have written anything if it returns an error.
type handler func(w http.ResponseWriter, r *http.Request) error

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	err := h(w, r)
	if err == nil {
		return
	}
	answer := explain(err)
	if answer == nil {
		if r.Context().Err() != nil {
			w.WriteHeader(statusLeft)
			return
		}
		slog.ErrorContext(r.Context(), "request failed", "route", routeOf(r), "error", err)
		answer = internalError()
	}
	writeError(w, answer)
}

func writeError(w http.ResponseWriter, answer *apiError) {
	if answer.Problems == nil {
		answer.Problems = []content.Problem{}
	}
	if answer.MissingConfirmations == nil {
		answer.MissingConfirmations = []campaign.Confirmation{}
	}
	// This can't fail: there are only strings and numbers in it.
	_ = writeJSON(w, answer.status, map[string]*apiError{"error": answer})
}

// explain finds the answer for an error that the caller can do something about,
// and nil for one of ours.
func explain(err error) *apiError {
	if known, ok := errors.AsType[*apiError](err); ok {
		return known
	}
	if invalid, ok := errors.AsType[*campaign.InvalidError](err); ok {
		return badInput(invalid.Problems...)
	}
	switch {
	case errors.Is(err, campaign.ErrNotFound):
		return notFound("Kampanya bulunamadı. Kampanya listesinden tekrar açın.")
	case errors.Is(err, campaign.ErrConflict):
		return &apiError{status: http.StatusConflict, Code: "conflict",
			Message: "Kampanya bu arada değişti ya da onaylandı. Son halini açıp tekrar deneyin."}
	}
	return nil
}

// internalError is all that a browser learns about a failure of ours.
func internalError() *apiError {
	return &apiError{status: http.StatusInternalServerError, Code: "internal",
		Message: "Beklenmeyen bir sorun oluştu. Tekrar deneyin."}
}

func badInput(problems ...content.Problem) *apiError {
	return &apiError{status: http.StatusBadRequest, Code: "bad_input",
		Message: "Gönderilen bilgilerde sorun var. Düzeltip tekrar deneyin.", Problems: problems}
}

func notFound(message string) *apiError {
	return &apiError{status: http.StatusNotFound, Code: "not_found", Message: message}
}

func noRoute(http.ResponseWriter, *http.Request) error {
	return notFound("Böyle bir adres yok.")
}

// writeJSON writes a complete answer, or returns an error and writes nothing.
func writeJSON(w http.ResponseWriter, status int, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode answer: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// This fails only if the browser has left.
	_, _ = w.Write(append(data, '\n'))
	return nil
}
