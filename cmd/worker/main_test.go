package main

import (
	"strings"
	"testing"
)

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
