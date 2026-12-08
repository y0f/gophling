package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"golang.org/x/time/rate"

	"github.com/y0f/gophling/v2/internal/platform/problem"
)

// AccessLog emits one structured line per request.
func AccessLog(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			defer func() {
				logger.InfoContext(r.Context(), "http request",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.Int("status", wrapped.Status()),
					slog.Int("bytes", wrapped.BytesWritten()),
					slog.Duration("duration", time.Since(start)),
					slog.String("request_id", middleware.GetReqID(r.Context())),
					slog.String("remote_ip", clientIP(r)),
				)
			}()
			next.ServeHTTP(wrapped, r)
		})
	}
}

// Recoverer turns a panic into a logged 500 problem response. If the response
// had already started, the connection is aborted instead, since a problem body
// appended to a partial response would corrupt it.
func Recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(rec)
				}
				logger.ErrorContext(r.Context(), "panic recovered",
					slog.Any("panic", rec),
					slog.String("stack", string(debug.Stack())),
				)
				if wrapped.Status() != 0 {
					panic(http.ErrAbortHandler)
				}
				problem.Status(w, r, http.StatusInternalServerError, "internal server error")
			}()
			next.ServeHTTP(wrapped, r)
		})
	}
}

// SecureHeaders sets conservative security headers on every response.
func SecureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

var corsAllowedHeaders = []string{
	"Authorization",
	"Content-Type",
	"Idempotency-Key",
}

// corsExposedHeaders are the non-safelisted response headers cross-origin
// callers may read.
var corsExposedHeaders = []string{
	"Location",
	"Idempotency-Replayed",
}

// CORS sets the CORS response headers for allowed origins and passes every
// request on; AnswerPreflight ends preflights later, after the rate limiter,
// so a 429 still carries the headers a browser needs to read it. An empty
// allow-list reflects any origin only when reflectAnyWhenEmpty is set
// (development); otherwise it sends no CORS headers, so the policy fails closed.
func CORS(allowed []string, reflectAnyWhenEmpty bool) func(http.Handler) http.Handler {
	allowAny := reflectAnyWhenEmpty && len(allowed) == 0
	set := make(map[string]struct{}, len(allowed))
	for _, o := range allowed {
		set[o] = struct{}{}
	}
	enabled := allowAny || len(set) > 0
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			// With CORS on, a response without an Origin differs from one with
			// it, so Vary is needed there too or a cache could hand the no-CORS
			// copy to a cross-origin caller.
			if enabled || origin != "" {
				w.Header().Add("Vary", "Origin")
			}
			if origin != "" {
				if _, ok := set[origin]; ok || allowAny {
					h := w.Header()
					h.Set("Access-Control-Allow-Origin", origin)
					if preflight {
						h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
						h.Set("Access-Control-Allow-Headers", strings.Join(corsAllowedHeaders, ", "))
						h.Set("Access-Control-Max-Age", "600")
					} else {
						h.Set("Access-Control-Expose-Headers", strings.Join(corsExposedHeaders, ", "))
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// AnswerPreflight ends a CORS preflight with 204; CORS has set its headers.
func AnswerPreflight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// SingleJSONDocument rejects a JSON body that holds more than one value or
// trailing bytes, which the validator and handlers would silently ignore.
func SingleJSONDocument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		isJSON := strings.HasPrefix(ct, "application/json") || strings.Contains(ct, "+json")
		if r.Body == nil || r.Body == http.NoBody || !isJSON {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if err != nil {
			if mbe := new(http.MaxBytesError); errors.As(err, &mbe) {
				problem.Status(w, r, http.StatusRequestEntityTooLarge, "request body exceeds the size limit")
				return
			}
			problem.Status(w, r, http.StatusBadRequest, "cannot read request body")
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(body))
			var first json.RawMessage
			if err := dec.Decode(&first); err != nil {
				problem.Status(w, r, http.StatusBadRequest, "invalid JSON body")
				return
			}
			if _, err := dec.Token(); !errors.Is(err, io.EOF) {
				problem.Status(w, r, http.StatusBadRequest, "invalid JSON body")
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

// MaxBytes rejects a declared oversize body with 413 and caps the read, which
// also catches chunked or mis-declared bodies.
func MaxBytes(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > limit {
				problem.Status(w, r, http.StatusRequestEntityTooLarge, "request body exceeds the size limit")
				return
			}
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RateLimit applies a per-client token bucket keyed on RemoteAddr, which RealIP
// has already resolved. Idle limiters are evicted so the map stays bounded.
func RateLimit(perSecond float64, burst int) func(http.Handler) http.Handler {
	limiters := newIPLimiters(rate.Limit(perSecond), burst)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !limiters.get(rateLimitKey(clientIP(r))).Allow() {
				problem.Status(w, r, http.StatusTooManyRequests, "rate limit exceeded")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientIP drops the source port so the limiter keys on the client, not the
// connection.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// rateLimitKey groups IPv6 clients by /64: one host usually controls a whole
// /64 and could otherwise take a fresh bucket per rotated address.
func rateLimitKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return ip
	}
	return prefix.String()
}

type ipLimiters struct {
	mu        sync.Mutex
	clients   map[string]*clientLimiter
	rate      rate.Limit
	burst     int
	lastSweep time.Time
}

type clientLimiter struct {
	limiter *rate.Limiter
	seen    time.Time
}

func newIPLimiters(r rate.Limit, burst int) *ipLimiters {
	return &ipLimiters{clients: make(map[string]*clientLimiter), rate: r, burst: burst, lastSweep: time.Now()}
}

func (l *ipLimiters) get(key string) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.lastSweep) > time.Minute {
		for k, c := range l.clients {
			if now.Sub(c.seen) > 3*time.Minute {
				delete(l.clients, k)
			}
		}
		l.lastSweep = now
	}
	c, ok := l.clients[key]
	if !ok {
		c = &clientLimiter{limiter: rate.NewLimiter(l.rate, l.burst)}
		l.clients[key] = c
	}
	c.seen = now
	return c.limiter
}
