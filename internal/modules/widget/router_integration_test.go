//go:build integration

package widget_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/y0f/gophling/v2/internal/auth"
	"github.com/y0f/gophling/v2/internal/idempotency"
	"github.com/y0f/gophling/v2/internal/modules/widget"
	"github.com/y0f/gophling/v2/internal/observability"
	"github.com/y0f/gophling/v2/internal/server"
	"github.com/y0f/gophling/v2/internal/testutil"
)

const (
	writer = "tester:" + widget.PermissionWrite
	reader = "tester"
)

// tokenVerifier accepts a bearer token "subject" or "subject:scope", so tests
// choose the caller's subject and permission without minting a JWT.
type tokenVerifier struct{}

func (tokenVerifier) Verify(_ context.Context, token string) (*auth.Claims, error) {
	subject, scope, _ := strings.Cut(token, ":")
	return &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: subject}, Scope: scope}, nil
}

// newRouterServer serves the widget API through the real router, so requests
// pass the OpenAPI validator and the authenticator as they do in production.
func newRouterServer(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	pool := testutil.NewDB(t)
	tel, err := observability.Setup(context.Background(), observability.TelemetryConfig{ServiceName: "widget-test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
	h := widget.NewHandler(widget.NewService(widget.NewRepository(pool)))
	h.EnableIdempotency(idempotency.NewStore(pool, time.Hour))
	router, err := server.NewRouter(server.RouterDeps{
		Logger: slog.New(slog.DiscardHandler), Telemetry: tel, Health: server.NewHealth(pool),
		Authenticator: auth.NewAuthenticator(tokenVerifier{}), API: h,
		Config: server.RouterConfig{RateLimitPerSecond: 1000, RateLimitBurst: 1000, MaxBodyBytes: 1 << 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv, pool
}

func send(t *testing.T, srv *httptest.Server, method, path, token, body string, hdr map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func expect(t *testing.T, resp *http.Response, body string, code int) {
	t.Helper()
	if resp.StatusCode != code {
		t.Fatalf("%s %s = %d %s, want %d", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, body, code)
	}
}

// TestRouterLifecycle walks one widget through the HTTP API: writes need a
// token with widgets:write and a valid body, and a deleted widget is gone.
func TestRouterLifecycle(t *testing.T) {
	t.Parallel()
	srv, _ := newRouterServer(t)
	const path = "/v1/widgets"

	resp, body := send(t, srv, http.MethodPost, path, "", `{"name":"first"}`, nil)
	expect(t, resp, body, http.StatusUnauthorized)
	resp, body = send(t, srv, http.MethodPost, path, reader, `{"name":"first"}`, nil)
	expect(t, resp, body, http.StatusForbidden)
	resp, body = send(t, srv, http.MethodPost, path, writer, `{}`, nil)
	expect(t, resp, body, http.StatusBadRequest)
	resp, body = send(t, srv, http.MethodPost, path, writer, `{"name":"`+strings.Repeat("a", 201)+`"}`, nil)
	expect(t, resp, body, http.StatusBadRequest)

	resp, body = send(t, srv, http.MethodPost, path, writer, `{"name":"first"}`, nil)
	expect(t, resp, body, http.StatusCreated)
	location := resp.Header.Get("Location")
	if !strings.HasPrefix(location, path+"/") {
		t.Fatalf("Location = %q", location)
	}
	resp, body = send(t, srv, http.MethodGet, location, "", "", nil)
	expect(t, resp, body, http.StatusOK)
	if !strings.Contains(body, `"name":"first"`) {
		t.Errorf("get = %s", body)
	}

	resp, body = send(t, srv, http.MethodPut, location, reader, `{"name":"updated"}`, nil)
	expect(t, resp, body, http.StatusForbidden)
	resp, body = send(t, srv, http.MethodPut, location, writer, `{"name":"updated"}`, nil)
	expect(t, resp, body, http.StatusOK)
	if !strings.Contains(body, `"name":"updated"`) {
		t.Errorf("update = %s", body)
	}

	resp, body = send(t, srv, http.MethodGet, path+"?limit=10&offset=0", "", "", nil)
	expect(t, resp, body, http.StatusOK)
	var page struct {
		Items      []json.RawMessage `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Pagination.Total != 1 {
		t.Errorf("list = %s, want one item", body)
	}

	resp, body = send(t, srv, http.MethodDelete, location, reader, "", nil)
	expect(t, resp, body, http.StatusForbidden)
	resp, body = send(t, srv, http.MethodDelete, location, writer, "", nil)
	expect(t, resp, body, http.StatusNoContent)
	resp, body = send(t, srv, http.MethodGet, location, "", "", nil)
	expect(t, resp, body, http.StatusNotFound)
}

// A retried create with the same Idempotency-Key replays the first response
// instead of creating a second widget.
func TestRouterReplaysIdempotentCreate(t *testing.T) {
	t.Parallel()
	srv, pool := newRouterServer(t)
	key := map[string]string{"Idempotency-Key": "retry"}

	first, firstBody := send(t, srv, http.MethodPost, "/v1/widgets", writer, `{"name":"retry"}`, key)
	expect(t, first, firstBody, http.StatusCreated)
	again, againBody := send(t, srv, http.MethodPost, "/v1/widgets", writer, `{"name":"retry"}`, key)
	expect(t, again, againBody, http.StatusCreated)
	if againBody != firstBody || again.Header.Get("Idempotency-Replayed") != "true" || again.Header.Get("Location") != first.Header.Get("Location") {
		t.Errorf("replay = %s %v, want the first response", againBody, again.Header)
	}
	resp, body := send(t, srv, http.MethodPost, "/v1/widgets", writer, `{"name":"different"}`, key)
	expect(t, resp, body, http.StatusConflict)

	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM "widgets"`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d widgets created, want 1", n)
	}
}

// Idempotency keys are scoped to the token's subject. A token without one must
// not share a namespace with every other such token, where one caller would be
// served another's stored create.
func TestIdempotencyKeyRequiresASubject(t *testing.T) {
	t.Parallel()
	srv, pool := newRouterServer(t)

	resp, body := send(t, srv, http.MethodPost, "/v1/widgets", ":"+widget.PermissionWrite, `{"name":"x"}`, map[string]string{"Idempotency-Key": "1"})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "subject (sub) claim") {
		t.Fatalf("subject-less idempotent create = %d %s, want 400 asking for a subject (sub) claim", resp.StatusCode, body)
	}
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM widgets").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d widgets created, want 0", n)
	}
}

// A body must be exactly one JSON document: a second value or trailing bytes
// mean a truncated or concatenated payload, not a valid request.
func TestRejectsTrailingDataAfterTheJSONBody(t *testing.T) {
	t.Parallel()
	srv, _ := newRouterServer(t)
	token := writer

	resp, body := send(t, srv, http.MethodPost, "/v1/widgets", token, `{"name":"a"}`, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup create = %d %s", resp.StatusCode, body)
	}
	var created struct{ ID string }
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}

	cases := []struct{ name, method, path, body string }{
		{"replace with every field and trailing garbage", http.MethodPut, "/v1/widgets/" + created.ID, `{"name":"a","description":"","status":"active"}xyz`},
		{"replace with trailing garbage", http.MethodPut, "/v1/widgets/" + created.ID, `{"name":"a"}xyz`},
		{"create with two objects", http.MethodPost, "/v1/widgets", `{"name":"a"} {"name":"b"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := send(t, srv, tc.method, tc.path, token, tc.body, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s %s = %d %s, want 400", tc.method, tc.path, resp.StatusCode, body)
			}
		})
	}
}

// Every skipped row is still read, so the offset is capped by the contract.
func TestListRejectsAnOffsetBeyondTheMaximum(t *testing.T) {
	t.Parallel()
	srv, _ := newRouterServer(t)
	token := writer

	if resp, body := send(t, srv, http.MethodGet, "/v1/widgets?offset=10000", token, "", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("offset=10000 = %d %s, want 200", resp.StatusCode, body)
	}
	if resp, body := send(t, srv, http.MethodGet, "/v1/widgets?offset=2147483647", token, "", nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("offset=2147483647 = %d %s, want 400", resp.StatusCode, body)
	}
}

// The list order (created_at DESC, id DESC) must be served by an index, so a
// page does not sort the whole table.
func TestListPageIsReadFromTheIndex(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO widgets (name) SELECT 'w' || g FROM generate_series(1, 20000) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "ANALYZE widgets"); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, "EXPLAIN SELECT * FROM widgets ORDER BY created_at DESC, id DESC LIMIT 20 OFFSET 0")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	if !strings.Contains(joined, "widgets_created_at_idx") || strings.Contains(joined, "Sort") {
		t.Errorf("list page is not an ordered index scan:\n%s", joined)
	}
}
