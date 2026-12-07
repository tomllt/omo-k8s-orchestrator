package api_test

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
)

const indexMarker = "<title>console-index-marker</title>"

func buildFixture(t *testing.T) fs.FS {
	t.Helper()
	return fstest.MapFS{
		"index.html":      {Data: []byte("<!doctype html><html><head>" + indexMarker + "</head><body><div id=root></div></body></html>")},
		"assets/app.js":   {Data: []byte("console.log('bundle')")},
		"assets/app.css":  {Data: []byte("body{color:#fff}")},
		"favicon.ico":     {Data: []byte("icon")},
		"nested/page.txt": {Data: []byte("nested")},
	}
}

func newHandler(t *testing.T) *api.StaticHandler {
	t.Helper()
	h, err := api.NewStaticHandler(buildFixture(t))
	if err != nil {
		t.Fatalf("NewStaticHandler: %v", err)
	}
	return h
}

func TestStaticHosting(t *testing.T) {
	h := newHandler(t)

	t.Run("root serves index.html", func(t *testing.T) {
		rec := do(t, h, "GET", "/")
		if rec.Code != 200 {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), indexMarker) {
			t.Fatalf("body does not contain index marker: %q", rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("content-type = %q, want text/html", ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("index cache-control = %q, want no-cache", cc)
		}
	})

	t.Run("unknown client route serves index.html", func(t *testing.T) {
		for _, p := range []string{
			"/projects",
			"/projects/p1/tasks/t1",
			"/templates/tmpl-1",
			"/approvals",
			"/settings",
		} {
			rec := do(t, h, "GET", p)
			if rec.Code != 200 {
				t.Fatalf("%s status = %d, want 200", p, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), indexMarker) {
				t.Fatalf("%s did not fall back to index: %q", p, rec.Body.String())
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
				t.Fatalf("%s cache-control = %q, want no-cache", p, cc)
			}
		}
	})

	t.Run("built assets are served from disk with immutable caching", func(t *testing.T) {
		rec := do(t, h, "GET", "/assets/app.js")
		if rec.Code != 200 {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != "console.log('bundle')" {
			t.Fatalf("body = %q", got)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Fatalf("content-type = %q, want javascript", ct)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Fatalf("asset cache-control = %q, want immutable", cc)
		}
	})

	t.Run("api and probe paths are not swallowed by the SPA fallback", func(t *testing.T) {
		// Direct handler: reserved paths are a real 404, never index.html.
		for _, p := range []string{"/healthz", "/readyz", "/api/v1/projects", "/api", "/internal/ready"} {
			rec := do(t, h, "GET", p)
			if rec.Code != 404 {
				t.Fatalf("%s status = %d, want 404", p, rec.Code)
			}
			if strings.Contains(rec.Body.String(), indexMarker) {
				t.Fatalf("%s was swallowed by index.html", p)
			}
		}

		// Mounted on a mux with the task 2 probe handlers and an API route:
		// each server-owned path reaches its own handler.
		mux := http.NewServeMux()
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		})
		mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ready"))
		})
		mux.HandleFunc("GET /api/v1/projects", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"projects":[]}`))
		})
		mux.Handle("/", h)

		health := do(t, mux, "GET", "/healthz")
		if health.Code != 200 || strings.TrimSpace(health.Body.String()) != "ok" {
			t.Fatalf("/healthz = %d %q", health.Code, health.Body.String())
		}
		ready := do(t, mux, "GET", "/readyz")
		if ready.Code != 200 || strings.TrimSpace(ready.Body.String()) != "ready" {
			t.Fatalf("/readyz = %d %q", ready.Code, ready.Body.String())
		}
		apiRec := do(t, mux, "GET", "/api/v1/projects")
		if apiRec.Code != 200 || !strings.Contains(apiRec.Body.String(), "projects") {
			t.Fatalf("/api/v1/projects = %d %q", apiRec.Code, apiRec.Body.String())
		}
		if strings.Contains(apiRec.Body.String(), indexMarker) {
			t.Fatalf("API response contains the console index")
		}
		unknownAPI := do(t, mux, "GET", "/api/v1/missing")
		if unknownAPI.Code != 404 || strings.Contains(unknownAPI.Body.String(), indexMarker) {
			t.Fatalf("unknown API route = %d %q, want 404 without index", unknownAPI.Code, unknownAPI.Body.String())
		}
		page := do(t, mux, "GET", "/projects")
		if page.Code != 200 || !strings.Contains(page.Body.String(), indexMarker) {
			t.Fatalf("client route on mux = %d, want index.html", page.Code)
		}
	})

	t.Run("path traversal cannot escape the build directory", func(t *testing.T) {
		for _, p := range []string{"/../secret", "/assets/../../secret", "/%2e%2e/secret"} {
			rec := do(t, h, "GET", p)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s = %d %q, want 404", p, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("non-GET methods are rejected", func(t *testing.T) {
		rec := do(t, h, "POST", "/projects")
		if rec.Code != 405 {
			t.Fatalf("status = %d, want 405", rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Fatalf("allow = %q", allow)
		}
	})

	t.Run("missing index.html fails construction", func(t *testing.T) {
		if _, err := api.NewStaticHandler(fstest.MapFS{}); err == nil {
			t.Fatal("expected an error for an empty build directory")
		}
	})

	t.Run("serves a built console from disk", func(t *testing.T) {
		dist := filepath.Join(t.TempDir(), "console", "dist")
		if err := os.MkdirAll(filepath.Join(dist, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		const asset = "assets/app-9b2d7e1a.js"
		const bundle = "console.log('disk bundle')"
		for name, content := range map[string]string{
			"index.html":    indexMarker + `<script type="module" src="/` + asset + `"></script>`,
			asset:           bundle,
			"../secret.txt": "outside the console build",
		} {
			if err := os.WriteFile(filepath.Join(dist, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		real, err := api.NewStaticHandler(os.DirFS(dist))
		if err != nil {
			t.Fatalf("api.NewStaticHandler(real dist): %v", err)
		}
		for _, route := range []string{"/", "/projects/p1/tasks/t1"} {
			rec := do(t, real, "GET", route)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), asset) || !strings.Contains(rec.Body.String(), indexMarker) {
				t.Errorf("%s = %d %q, want console index", route, rec.Code, rec.Body.String())
			}
		}
		rec := do(t, real, "GET", "/"+asset)
		if rec.Code != http.StatusOK || rec.Body.String() != bundle || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("hashed asset = %d %q, headers %v", rec.Code, rec.Body.String(), rec.Header())
		}
		rec = do(t, real, "GET", "/%2e%2e/secret.txt")
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "outside the console build") {
			t.Errorf("traversal = %d %q, want 404 without the file", rec.Code, rec.Body.String())
		}
	})
}
