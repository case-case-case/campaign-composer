package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/testdb"
)

func TestHealth(t *testing.T) {
	open := testdb.New(t)
	closed := testdb.New(t)
	closed.Close()
	unmigrated := testdb.NewEmpty(t)

	tests := []struct {
		name string
		deps httpapi.Deps
		path string
		want int
	}{
		{"process is up", httpapi.Deps{Pool: open}, "/healthz", http.StatusOK},
		{"process is up without a database", httpapi.Deps{Pool: closed}, "/healthz", http.StatusOK},
		{"ready with a migrated database", httpapi.Deps{Pool: open}, "/readyz", http.StatusOK},
		{"not ready with a reachable database that isn't migrated", httpapi.Deps{Pool: unmigrated}, "/readyz", http.StatusServiceUnavailable},
		{"not ready without a database", httpapi.Deps{Pool: closed}, "/readyz", http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			httpapi.New(tt.deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost"+tt.path, nil))
			if rec.Code != tt.want {
				t.Errorf("GET %s = %d, want %d", tt.path, rec.Code, tt.want)
			}
		})
	}
}
