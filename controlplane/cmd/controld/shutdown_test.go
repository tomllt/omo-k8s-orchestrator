package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

// TestRunGracefulShutdown proves the shutdown contract main relies on:
// cancelling the context closes the listener, an in-flight request still
// finishes, and run reports a clean stop. main only adds signal plumbing on
// top of run, so the behaviour is exercised here without sending signals.
func TestRunGracefulShutdown(t *testing.T) {
	t.Setenv(shutdownTimeoutEnv, "5s")

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		select {
		case <-release:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("finished"))
		case <-r.Context().Done():
		}
	})

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runDone := make(chan error, 1)
	go func() { runDone <- run(ctx, addr, mux) }()

	type result struct {
		resp *http.Response
		err  error
	}
	respCh := make(chan result, 1)
	go func() {
		resp, err := getEventually("http://" + addr + "/slow")
		respCh <- result{resp: resp, err: err}
	}()

	waitForClose(t, entered, "in-flight request to reach the handler")

	cancel()
	// Shutdown closes the listener before it waits on active requests, so a
	// refused dial proves shutdown is under way while the request is still in
	// flight. Only then is the handler released.
	waitForListenerClose(t, addr)
	close(release)

	var got result
	select {
	case got = <-respCh:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight request did not finish within 5s")
	}
	if got.err != nil {
		t.Fatalf("in-flight request failed after cancellation: %v", got.err)
	}
	defer got.resp.Body.Close()
	body, err := io.ReadAll(got.resp.Body)
	if err != nil {
		t.Fatalf("read in-flight response: %v", err)
	}
	if got.resp.StatusCode != http.StatusOK || string(body) != "finished" {
		t.Fatalf("in-flight response = %d %q, want 200 %q", got.resp.StatusCode, body, "finished")
	}

	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("run after cancellation = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return within 5s of cancellation")
	}
}

// TestRunStopsAfterGraceExpires pins the bounded half of the contract: a
// request that outlives SHUTDOWN_TIMEOUT is cut, the port is released, and run
// reports why instead of hanging forever.
func TestRunStopsAfterGraceExpires(t *testing.T) {
	t.Setenv(shutdownTimeoutEnv, "100ms")

	entered := make(chan struct{})
	var once sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hang", func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		<-r.Context().Done()
	})

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runDone := make(chan error, 1)
	go func() { runDone <- run(ctx, addr, mux) }()

	go func() {
		// The client is expected to be cut when the grace period expires.
		if resp, err := getEventually("http://" + addr + "/hang"); err == nil {
			_ = resp.Body.Close()
		}
	}()

	waitForClose(t, entered, "hanging request to reach the handler")

	start := time.Now()
	cancel()
	select {
	case err := <-runDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("run after grace expiry = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("run took %v to stop after a 100ms grace period", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run ignored the grace timeout")
	}
	assertPortReleased(t, addr)
}

// TestShutdownGraceFromEnv covers the configuration surface for
// SHUTDOWN_TIMEOUT: valid durations win, everything else falls back to 10s.
func TestShutdownGraceFromEnv(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want time.Duration
	}{
		{name: "unset", env: "", want: 10 * time.Second},
		{name: "explicit", env: "250ms", want: 250 * time.Millisecond},
		{name: "not a duration", env: "soon", want: 10 * time.Second},
		{name: "non-positive", env: "-1s", want: 10 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(shutdownTimeoutEnv, tc.env)
			if got := shutdownGrace(); got != tc.want {
				t.Fatalf("shutdownGrace() with %s=%q = %v, want %v", shutdownTimeoutEnv, tc.env, got, tc.want)
			}
		})
	}
}

// freeAddr reserves an ephemeral loopback port and returns it as host:port.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("release reserved port %s: %v", addr, err)
	}
	return addr
}

// getEventually issues the request, retrying until the just-started listener
// accepts it or the deadline passes.
func getEventually(rawURL string) (*http.Response, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get(rawURL)
		if err == nil {
			return resp, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForListenerClose waits until the address refuses new connections, which
// can only happen once Shutdown has closed the listening socket.
func waitForListenerClose(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("listener %s still accepts connections 5s after cancellation", addr)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func assertPortReleased(t *testing.T, addr string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("port %s still accepts connections after run returned", addr)
	}
}

func waitForClose(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}
