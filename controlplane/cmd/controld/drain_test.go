package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Task 80: shutdown stops accepting new submissions, drains in-flight work, and closes SSE subscriptions.
func TestShutdownDrains(t *testing.T) {
	gate := NewDrainGate()

	inFlightStarted := make(chan struct{})
	releaseInFlight := make(chan struct{})
	inFlightDone := make(chan struct{})

	h := gate.WrapSubmissions(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inFlightStarted)
		<-releaseInFlight
		w.WriteHeader(http.StatusAccepted)
	}))

	// Start an in-flight POST submission before shutdown.
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/tasks", nil)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusAccepted {
			t.Errorf("in-flight submission status = %d, want 202", rr.Code)
		}
		close(inFlightDone)
	}()
	<-inFlightStarted

	// Trigger shutdown drain in background.
	drainDone := make(chan struct{})
	go func() {
		gate.BeginDrain()
		close(drainDone)
	}()

	// Wait briefly for BeginDrain to flip the draining flag and cancel StreamContext.
	select {
	case <-gate.StreamContext().Done():
	case <-time.After(time.Second):
		t.Fatal("shutdown must close active SSE subscriptions")
	}

	// New POST submission during drain MUST be rejected with 503.
	reqNew := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/tasks", nil)
	rrNew := httptest.NewRecorder()
	h.ServeHTTP(rrNew, reqNew)
	if rrNew.Code != http.StatusServiceUnavailable {
		t.Fatalf("shutdown must stop accepting new submissions: got %d, want 503", rrNew.Code)
	}

	// Release in-flight work -> drain completes cleanly.
	close(releaseInFlight)
	select {
	case <-drainDone:
	case <-time.After(time.Second):
		t.Fatal("drain did not finish after in-flight work completed")
	}
	<-inFlightDone
}
