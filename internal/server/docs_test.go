package server_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	spec "github.com/y0f/gophling/v2/api"
	"github.com/y0f/gophling/v2/internal/auth"
	"github.com/y0f/gophling/v2/internal/observability"
	"github.com/y0f/gophling/v2/internal/server"
)

// newRouter builds the public handler with no database and no API
// implementation, which is enough for the operational routes.
func newRouter(t *testing.T) http.Handler {
	t.Helper()
	telemetry, err := observability.Setup(context.Background(), observability.TelemetryConfig{ServiceName: "test"})
	if err != nil {
		t.Fatalf("telemetry: %v", err)
	}
	t.Cleanup(func() { _ = telemetry.Shutdown(context.Background()) })
	verifier, _, err := auth.NewVerifier(context.Background(), auth.Settings{}, true)
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	router, err := server.NewRouter(server.RouterDeps{
		Logger:        slog.New(slog.DiscardHandler),
		Telemetry:     telemetry,
		Health:        server.NewHealth(nil),
		Authenticator: auth.NewAuthenticator(verifier),
		Config:        server.RouterConfig{RateLimitPerSecond: 1000, RateLimitBurst: 1000, MaxBodyBytes: 1 << 20},
	})
	if err != nil {
		t.Fatalf("router: %v", err)
	}
	return router
}

func TestSpecIsServedVerbatim(t *testing.T) {
	rec := httptest.NewRecorder()
	newRouter(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/yaml" {
		t.Errorf("content-type = %q, want application/yaml", ct)
	}
	if !bytes.Equal(rec.Body.Bytes(), spec.OpenAPI) {
		t.Error("served spec differs from the embedded api/openapi.yaml")
	}
	if !bytes.HasPrefix(spec.OpenAPI, []byte("openapi: 3")) {
		t.Errorf("embedded spec does not start with an openapi version line: %q", spec.OpenAPI[:20])
	}
}

func TestDocsPagePointsAtSpec(t *testing.T) {
	rec := httptest.NewRecorder()
	newRouter(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q, want text/html", ct)
	}
	if !strings.Contains(rec.Body.String(), `data-url="/openapi.yaml"`) {
		t.Error("docs page does not reference /openapi.yaml")
	}
}

// The CDN script must be pinned, integrity-checked, and the only script the
// page's policy allows.
func TestDocsScriptIsPinnedAndCovered(t *testing.T) {
	rec := httptest.NewRecorder()
	newRouter(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	tag := regexp.MustCompile(`<script src="([^"]+)" integrity="(sha384-[A-Za-z0-9+/=]{64})" crossorigin="anonymous"></script>`).
		FindStringSubmatch(rec.Body.String())
	if tag == nil {
		t.Fatalf("no script tag with a sha384 integrity and crossorigin=anonymous: %s", rec.Body.String())
	}
	src := tag[1]
	if !regexp.MustCompile(`^https://cdn\.jsdelivr\.net/npm/@scalar/api-reference@\d+\.\d+\.\d+/`).MatchString(src) {
		t.Errorf("script %q is not pinned to an exact version", src)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	directives := map[string]string{}
	for _, d := range strings.Split(csp, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(d), " ")
		directives[name] = value
	}
	if directives["default-src"] != "'none'" {
		t.Errorf("default-src = %q, want 'none' (csp %q)", directives["default-src"], csp)
	}
	if directives["script-src"] != src {
		t.Errorf("script-src = %q, want only %q", directives["script-src"], src)
	}
	if directives["frame-ancestors"] != "'none'" {
		t.Errorf("frame-ancestors = %q, want 'none'", directives["frame-ancestors"])
	}
}
