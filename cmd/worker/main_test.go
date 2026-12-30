package main

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/metrics"
	"campaigncomposer/internal/provider"
)

func TestRoutes(t *testing.T) {
	numbers := metrics.NewWorker()
	numbers.Attempt(channel.SMS, provider.Accepted, time.Second)
	for path, want := range map[string]struct {
		status int
		text   string
	}{
		"/healthz": {http.StatusOK, ""},
		"/metrics": {http.StatusOK, `send_attempts_total{channel="sms",outcome="accepted"} 1`},
		"/":        {http.StatusNotFound, ""},
	} {
		rec := httptest.NewRecorder()
		routes(numbers.Handler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want.status || !strings.Contains(rec.Body.String(), want.text) {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
	}
}

// Claim: the client for Claude isn't part of the worker program. The worker never
// asks a model, so one import too many is all that could bring it in.
func TestWorkerHasNoModelClient(t *testing.T) {
	// The imports of tests aren't in this list. Git isn't needed for it, and may
	// refuse a folder that belongs to somebody else, as in a container.
	out, err := exec.Command("go", "list", "-buildvcs=false", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	packages := strings.Fields(string(out))
	if !slices.Contains(packages, "campaigncomposer/internal/worker") {
		t.Fatalf("these aren't the packages of the worker: %q", packages)
	}
	unwanted := slices.DeleteFunc(packages, func(name string) bool {
		return !strings.HasPrefix(name, "github.com/anthropics/") && name != "campaigncomposer/internal/llm"
	})
	if len(unwanted) > 0 {
		t.Errorf("the worker contains %q", unwanted)
	}
}

func TestCheckProviderURL(t *testing.T) {
	for _, good := range []string{"http://mock-provider:8081", "https://sms.example.com", "https://sms.example.com/api/"} {
		if err := checkProviderURL(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		"", "mock-provider:8081", "//mock-provider:8081", "ftp://mock-provider", "http://", "http://:8081",
		"http:mock-provider", "http://user@mock-provider", "http://user:secret@mock-provider", "http://user:secret@mock provider",
	} {
		err := checkProviderURL(bad)
		if err == nil {
			t.Errorf("%q was accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), "PROVIDER_URL") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: the error is %q, want one that names the variable and not the password", bad, err)
		}
	}
}
