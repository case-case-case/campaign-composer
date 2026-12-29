package logging

import (
	"bytes"
	"log"
	"log/slog"
	"strings"
	"testing"
)

func TestSetup(t *testing.T) {
	var out bytes.Buffer
	Setup(&out)
	log.Print("from the standard log")
	if out.Len() != 0 {
		t.Errorf("the standard log wrote %q", out.String())
	}
	slog.Info("from slog", "n", 1)
	Server().Print("from a server")
	for _, want := range []string{"from slog", "n=1", "level=ERROR", "from a server"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the log %q doesn't contain %q", out.String(), want)
		}
	}
}
