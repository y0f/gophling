package server

import (
	"crypto/subtle"
	"expvar"
	"net"
	"net/http"
	"net/http/pprof"
	"strconv"
	"time"

	"github.com/y0f/gophling/v2/internal/auth"
	"github.com/y0f/gophling/v2/internal/config"
	"github.com/y0f/gophling/v2/internal/platform/problem"
)

// NewAdminServer builds the pprof and expvar listener, separate from the public
// server. Requires FORGE_ADMIN_TOKEN as a bearer token; with none set every
// request is refused. Bind it to localhost in production.
func NewAdminServer(cfg config.AdminConfig) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	mux.Handle("/debug/vars", expvar.Handler())

	return &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           tokenGuard(cfg.Token, mux),
		ReadHeaderTimeout: 5 * time.Second,
	}
}

func tokenGuard(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := auth.BearerToken(r.Header.Get("Authorization"))
		if token == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="admin"`)
			problem.Status(w, r, http.StatusUnauthorized, "a valid admin bearer token is required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
