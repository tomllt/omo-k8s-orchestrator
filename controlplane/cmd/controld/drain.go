package main

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
)

// DrainGate stops accepting new task submissions once BeginDrain is called,
// cancels active SSE subscription contexts so streams close cleanly with EOF,
// and tracks in-flight write transactions until they finish (Task 80).
type DrainGate struct {
	draining   atomic.Bool
	inFlight   sync.WaitGroup
	streamCtx  context.Context
	stopStream context.CancelFunc
}

// NewDrainGate creates a DrainGate bound to a cancellable stream context.
func NewDrainGate() *DrainGate {
	ctx, cancel := context.WithCancel(context.Background())
	return &DrainGate{
		streamCtx:  ctx,
		stopStream: cancel,
	}
}

// BeginDrain rejects new submissions, closes SSE streams, and waits for in-flight
// write transactions to finish.
func (g *DrainGate) BeginDrain() {
	g.draining.Store(true)
	g.stopStream()
	g.inFlight.Wait()
}

// StreamContext returns a context cancelled when draining begins.
func (g *DrainGate) StreamContext() context.Context {
	return g.streamCtx
}

// WrapSubmissions wraps a handler to reject new POST submissions with 503 once
// draining has begun while tracking in-flight submissions to completion.
func (g *DrainGate) WrapSubmissions(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && g.draining.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		g.inFlight.Add(1)
		defer g.inFlight.Done()
		next.ServeHTTP(w, r)
	})
}
