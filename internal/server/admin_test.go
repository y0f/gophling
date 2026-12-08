package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/y0f/gophling/v2/internal/config"
	"github.com/y0f/gophling/v2/internal/platform/problem"
)

func TestAdminTokenGuard(t *testing.T) {
	for _, tc := range []struct {
		name, configured, sent string
		want                   int
	}{
		{"no token configured refuses everything", "", "", http.StatusUnauthorized},
		{"missing token", "secret", "", http.StatusUnauthorized},
		{"wrong token", "secret", "Bearer nope", http.StatusUnauthorized},
		{"right token", "secret", "Bearer secret", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewAdminServer(config.AdminConfig{Host: "127.0.0.1", Port: 6060, Token: tc.configured})
			req := httptest.NewRequest(http.MethodGet, "/debug/vars", nil)
			if tc.sent != "" {
				req.Header.Set("Authorization", tc.sent)
			}
			rec := httptest.NewRecorder()
			srv.Handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want != http.StatusUnauthorized {
				return
			}
			if got := rec.Header().Get("WWW-Authenticate"); got == "" {
				t.Error("401 without a WWW-Authenticate challenge")
			}
			if ct := rec.Header().Get("Content-Type"); ct != problem.ContentType {
				t.Errorf("content-type = %q, want %s", ct, problem.ContentType)
			}
		})
	}
}

func TestReadyzDrainingIsProblem(t *testing.T) {
	h := NewHealth(nil)
	h.SetReady(false)
	rec := httptest.NewRecorder()
	h.Readyz(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != problem.ContentType {
		t.Errorf("content-type = %q, want %s", ct, problem.ContentType)
	}
}
