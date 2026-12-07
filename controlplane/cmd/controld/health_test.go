package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHealth is the acceptance test for the control-plane probe surface: a
// healthy, ready process answers 200 on both probes and 404 on an unknown path.
func TestHealth(t *testing.T) {
	router := newRouter(nil)

	t.Run("healthz answers 200", func(t *testing.T) {
		rec := serve(t, router, http.MethodGet, "/healthz")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /healthz status = %d, want %d", rec.Code, http.StatusOK)
		}
	})

	t.Run("readyz answers 200 against a live database", func(t *testing.T) {
		db, _ := openTempDB(t)
		readyRouter := newRouter(db.PingContext)

		rec := serve(t, readyRouter, http.MethodGet, "/readyz")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /readyz status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
		}
	})

	t.Run("unknown path answers 404", func(t *testing.T) {
		rec := serve(t, router, http.MethodGet, "/nope")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /nope status = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})
}

func serve(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}
