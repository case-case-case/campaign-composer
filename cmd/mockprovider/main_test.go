package main

import (
	"strings"
	"testing"
	"time"

	"campaigncomposer/internal/mockprovider"
)

func TestConfigFromEnv(t *testing.T) {
	empty, err := configFromEnv(func(string) string { return "" })
	if err != nil || empty != mockprovider.DefaultConfig() {
		t.Errorf("empty environment = %+v, %v, want the defaults", empty, err)
	}

	env := map[string]string{
		"MOCK_MIN_DELAY": "1ms", "MOCK_MAX_DELAY": "2s", "MOCK_SLOW_RATE": "0.1",
		"MOCK_ERROR_RATE": "0.2", "MOCK_THROTTLE_RATE": "0.3", "MOCK_DROP_RATE": "0.4", "MOCK_LIMIT": "7",
	}
	got, err := configFromEnv(func(k string) string { return env[k] })
	want := mockprovider.Config{
		MinDelay: time.Millisecond, MaxDelay: 2 * time.Second, SlowRate: 0.1,
		ErrorRate: 0.2, ThrottleRate: 0.3, DropRate: 0.4, Limit: 7, Seed: mockprovider.DefaultConfig().Seed,
	}
	if err != nil || got != want {
		t.Errorf("config = %+v, %v, want %+v", got, err, want)
	}
}

func TestConfigFromEnvAllowsRatesOfExactlyOne(t *testing.T) {
	// Added as floating point numbers, these come to a little over 1.
	env := map[string]string{
		"MOCK_SLOW_RATE": "0.05", "MOCK_ERROR_RATE": "0.55",
		"MOCK_THROTTLE_RATE": "0.30", "MOCK_DROP_RATE": "0.10",
	}
	if _, err := configFromEnv(func(k string) string { return env[k] }); err != nil {
		t.Error(err)
	}
}

func TestConfigFromEnvRejects(t *testing.T) {
	tests := []struct{ name, key, value string }{
		{"unreadable delay", "MOCK_MIN_DELAY", "20"},
		{"negative delay", "MOCK_MIN_DELAY", "-1ms"},
		{"maximum below the minimum", "MOCK_MAX_DELAY", "1ms"},
		{"unreadable rate", "MOCK_SLOW_RATE", "often"},
		{"negative rate", "MOCK_ERROR_RATE", "-0.1"},
		{"rate over 1", "MOCK_THROTTLE_RATE", "1.5"},
		{"rate that isn't a number", "MOCK_DROP_RATE", "NaN"},
		{"rates that add up to over 1", "MOCK_DROP_RATE", "0.99"},
		{"unreadable limit", "MOCK_LIMIT", "many"},
		{"limit of nothing", "MOCK_LIMIT", "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := configFromEnv(func(k string) string {
				if k == tt.key {
					return tt.value
				}
				return ""
			})
			if err == nil || !strings.Contains(err.Error(), "MOCK_") {
				t.Errorf("%s=%s: error = %v", tt.key, tt.value, err)
			}
		})
	}
}
