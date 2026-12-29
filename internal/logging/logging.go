// Package logging sets up the log of every program.
package logging

import (
	"io"
	"log"
	"log/slog"
)

// Setup sends log/slog to w and discards the standard log package. Go's HTTP
// transport writes unexpected bytes from a server there, and the answer of a
// provider may repeat a phone number or a message.
func Setup(w io.Writer) {
	// In this order: SetDefault points the standard log at slog.
	slog.SetDefault(slog.New(slog.NewTextHandler(w, nil)))
	log.SetOutput(io.Discard)
}

// Server returns the logger for the ErrorLog of an http.Server. Without it, the
// server would report a panic in a handler to the discarded log.
func Server() *log.Logger {
	return slog.NewLogLogger(slog.Default().Handler(), slog.LevelError)
}
