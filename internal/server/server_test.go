// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Musiker15/tuplekit/internal/config"
)

func testServer(t *testing.T, publicURL string) http.Handler {
	t.Helper()
	cfg := config.Default()
	cfg.PublicURL = publicURL
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"index.html":      {Data: []byte(`<!doctype html><html><head><base href="/" /></head><body></body></html>`)},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	}
	return New(&cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), files, nil).Handler()
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestRootDeployment(t *testing.T) {
	h := testServer(t, "http://localhost:8080")
	if rec := get(t, h, "/healthz"); rec.Code != 200 {
		t.Fatalf("healthz %d", rec.Code)
	}
	rec := get(t, h, "/connections/42")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `<base href="/" />`) {
		t.Fatalf("spa fallback: %d %s", rec.Code, rec.Body.String())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("csp missing: %q", csp)
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("no HSTS over plain http")
	}
	if rec := get(t, h, "/assets/app-1.js"); !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("assets must be cached")
	}
	if rec := get(t, h, "/missing.js"); rec.Code != 404 {
		t.Fatalf("missing file must 404, got %d", rec.Code)
	}
}

func TestSubPathDeployment(t *testing.T) {
	h := testServer(t, "https://example.com/db")
	if rec := get(t, h, "/db/healthz"); rec.Code != 200 {
		t.Fatalf("healthz under base path: %d", rec.Code)
	}
	rec := get(t, h, "/db/users")
	if !strings.Contains(rec.Body.String(), `<base href="/db/" />`) {
		t.Fatalf("base href not rewritten: %s", rec.Body.String())
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("HSTS expected over https")
	}
	if rec := get(t, h, "/db"); rec.Code != http.StatusMovedPermanently {
		t.Fatalf("redirect to trailing slash expected, got %d", rec.Code)
	}
	if rec := get(t, h, "/other"); rec.Code != 404 {
		t.Fatalf("paths outside base must 404, got %d", rec.Code)
	}
}
