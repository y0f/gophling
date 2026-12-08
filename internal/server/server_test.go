package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/y0f/gophling/v2/internal/config"
)

func TestShutdownHTTPServerCancelsRequestsAfterDeadline(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	srv := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
			close(canceled)
		}),
	}
	address := serveShutdownTest(t, srv)
	requestDone := make(chan error, 1)
	go func() {
		response, err := http.Get(address)
		if err == nil {
			_ = response.Body.Close()
		}
		requestDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not reach the server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := shutdownHTTPServer(ctx, srv); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("request context survived shutdown deadline; a database query could keep the pool open")
	}
	select {
	case err := <-requestDone:
		if err == nil {
			t.Fatal("unfinished request unexpectedly completed successfully")
		}
	case <-time.After(time.Second):
		t.Fatal("client connection remained open after shutdown deadline")
	}
}

func TestShutdownHTTPServerAllowsRequestsToFinish(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			select {
			case <-release:
				_, _ = io.WriteString(w, "finished")
			case <-r.Context().Done():
			}
		}),
	}
	address := serveShutdownTest(t, srv)
	requestDone := make(chan string, 1)
	go func() {
		response, err := http.Get(address)
		if err != nil {
			requestDone <- err.Error()
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		requestDone <- string(body)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not reach the server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- shutdownHTTPServer(ctx, srv) }()
	close(release)
	if err := <-shutdownDone; err != nil {
		t.Fatalf("graceful shutdown: %v", err)
	}
	if body := <-requestDone; body != "finished" {
		t.Fatalf("response = %q, want completed request", body)
	}
}

func serveShutdownTest(t *testing.T, srv *http.Server) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(listener) }()
	t.Cleanup(func() {
		_ = srv.Close()
		if err := <-serveDone; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	})
	return "http://" + listener.Addr().String()
}

// recordHandler passes each log record to a channel so a test can react to it.
type recordHandler struct{ records chan<- slog.Record }

func (h recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h recordHandler) Handle(_ context.Context, r slog.Record) error {
	h.records <- r
	return nil
}
func (h recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h recordHandler) WithGroup(string) slog.Handler      { return h }

func runConfig(port int) config.HTTPConfig {
	return config.HTTPConfig{
		Host:              "127.0.0.1",
		Port:              port,
		ReadHeaderTimeout: time.Second,
		ShutdownTimeout:   5 * time.Second,
	}
}

// "listening" is logged only once the port is bound, so a client can connect
// as soon as it appears.
func TestRunLogsListeningAfterBinding(t *testing.T) {
	records := make(chan slog.Record, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	done := make(chan error, 1)
	go func() { done <- Run(ctx, runConfig(0), handler, NewHealth(nil), slog.New(recordHandler{records})) }()

	var addr string
	select {
	case r := <-records:
		if r.Message != "http server listening" {
			t.Fatalf("first log = %q, want the listening message", r.Message)
		}
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "addr" {
				addr = a.Value.String()
			}
			return true
		})
	case err := <-done:
		t.Fatalf("run returned before listening: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no listening log")
	}
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("dial %q right after the listening log: %v", addr, err)
	}
	_ = conn.Close()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after cancellation")
	}
}

// A port that is already taken fails Run and is never reported as listening.
func TestRunFailsWhenPortIsTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	port := taken.Addr().(*net.TCPAddr).Port

	records := make(chan slog.Record, 16)
	err = Run(context.Background(), runConfig(port), http.NotFoundHandler(), NewHealth(nil), slog.New(recordHandler{records}))
	if err == nil {
		t.Fatal("run succeeded on a port that is already in use")
	}
	close(records)
	for r := range records {
		if r.Message == "http server listening" {
			t.Fatal("listening was logged although binding failed")
		}
	}
}
