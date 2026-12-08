package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	nethttpmiddleware "github.com/oapi-codegen/nethttp-middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	spec "github.com/y0f/gophling/v2/api"
	"github.com/y0f/gophling/v2/internal/auth"
	api "github.com/y0f/gophling/v2/internal/gen/api"
	"github.com/y0f/gophling/v2/internal/observability"
	"github.com/y0f/gophling/v2/internal/platform/problem"
)

type RouterConfig struct {
	TrustedProxies     []netip.Prefix
	CORSAllowedOrigins []string
	RateLimitPerSecond float64
	RateLimitBurst     int
	MaxBodyBytes       int64
	Development        bool
}

type RouterDeps struct {
	Logger        *slog.Logger
	Telemetry     *observability.Telemetry
	Health        *Health
	Authenticator *auth.Authenticator
	// API implements api/openapi.yaml; nil serves every operation as 501.
	API    api.ServerInterface
	Config RouterConfig
}

// NewRouter assembles the public handler: middleware, the unauthenticated
// operational routes, and the spec-validated API routes.
func NewRouter(deps RouterDeps) (http.Handler, error) {
	swagger, err := api.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load openapi spec: %w", err)
	}
	// Match by path only, so the Host header cannot cause a mismatch.
	swagger.Servers = nil

	r := chi.NewRouter()
	// First, so the access log and the rate limiter see the client, not the proxy.
	r.Use(RealIP(deps.Config.TrustedProxies))
	r.Use(middleware.RequestID)
	// A fixed server name keeps the client-controlled Host out of the metric
	// labels, where each value would mint a series. Port 0 is not recorded.
	r.Use(otelhttp.NewMiddleware("gophling", otelhttp.WithServerName("gophling:0")))
	r.Use(SecureHeaders)
	r.Use(AccessLog(deps.Logger))
	r.Use(Recoverer(deps.Logger))
	// CORS headers first, so a 429 is readable cross-origin; preflights are
	// answered after the limiter, so they are limited too.
	r.Use(CORS(deps.Config.CORSAllowedOrigins, deps.Config.Development))
	r.Use(RateLimit(deps.Config.RateLimitPerSecond, deps.Config.RateLimitBurst))
	r.Use(AnswerPreflight)
	r.Use(MaxBytes(deps.Config.MaxBodyBytes))
	r.Use(deps.Authenticator.SeedContext)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		problem.Status(w, r, http.StatusNotFound, "no such route")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		problem.Status(w, r, http.StatusMethodNotAllowed, "method not allowed")
	})

	r.Get("/livez", deps.Health.Livez)
	r.Get("/readyz", deps.Health.Readyz)
	r.Handle("/metrics", promhttp.HandlerFor(deps.Telemetry.Registry, promhttp.HandlerOpts{}))
	r.Get("/openapi.yaml", SpecHandler(spec.OpenAPI))
	r.Get("/docs", DocsHandler)

	validator := nethttpmiddleware.OapiRequestValidatorWithOptions(swagger, &nethttpmiddleware.Options{
		Options: openapi3filter.Options{
			AuthenticationFunc: deps.Authenticator.Authenticate,
			// Default injection also replaces an explicit null, hiding a
			// non-nullable violation; handlers apply defaults instead.
			SkipSettingDefaults: true,
			// Keep the detail to one line, without the schema or the value.
			SchemaValidationOptions: []openapi3.SchemaValidationOption{openapi3.DisableSchemaErrorDetails()},
		},
		// Only this form receives the request, which carries the trace ID.
		ErrorHandlerWithOpts: validationErrorHandler,
	})

	if deps.API == nil {
		deps.API = api.Unimplemented{}
	}
	// The generated wrapper applies Middlewares last-to-first, so the
	// complete-document check runs before schema validation.
	api.HandlerWithOptions(deps.API, api.ChiServerOptions{
		BaseRouter:       r,
		Middlewares:      []api.MiddlewareFunc{validator, SingleJSONDocument},
		ErrorHandlerFunc: paramErrorHandler,
	})

	return r, nil
}

func validationErrorHandler(_ context.Context, err error, w http.ResponseWriter, r *http.Request, opts nethttpmiddleware.ErrorHandlerOpts) {
	// The security check buffers a non-JSON body before authenticating, so a
	// chunked one over MaxBytes arrives here as an authentication failure.
	if mbe := new(http.MaxBytesError); errors.As(err, &mbe) {
		problem.Status(w, r, http.StatusRequestEntityTooLarge, "request body exceeds the size limit")
		return
	}
	if opts.StatusCode == http.StatusUnauthorized {
		// RFC 9110 15.5.2 requires a challenge on every 401; RFC 6750 section 3
		// adds invalid_token when credentials were sent and rejected.
		challenge := `Bearer realm="gophling"`
		if r.Header.Get("Authorization") != "" {
			challenge += `, error="invalid_token"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
	}
	problem.Status(w, r, opts.StatusCode, err.Error())
}

func paramErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	problem.Status(w, r, http.StatusBadRequest, err.Error())
}
