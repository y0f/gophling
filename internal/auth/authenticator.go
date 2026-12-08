package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3filter"
)

// errUnauthorized hides the cause from the client; it is logged instead.
var errUnauthorized = errors.New("unauthorized")

// Authenticator verifies bearer tokens during OpenAPI request validation.
type Authenticator struct {
	verifier Verifier
}

func NewAuthenticator(v Verifier) *Authenticator {
	return &Authenticator{verifier: v}
}

// SeedContext places an empty principal holder in the context. It must run
// before the request validator, which drops any context Authenticate derives,
// so Authenticate fills the shared holder instead.
func (a *Authenticator) SeedContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(withHolder(r.Context())))
	})
}

// Authenticate is the validator's openapi3filter.AuthenticationFunc.
func (a *Authenticator) Authenticate(_ context.Context, input *openapi3filter.AuthenticationInput) error {
	req := input.RequestValidationInput.Request
	if input.SecuritySchemeName != "bearerAuth" {
		slog.WarnContext(req.Context(), "unexpected security scheme", slog.String("scheme", input.SecuritySchemeName))
		return errUnauthorized
	}
	token := BearerToken(req.Header.Get("Authorization"))
	if token == "" {
		return errUnauthorized
	}
	claims, err := a.verifier.Verify(req.Context(), token)
	if err != nil {
		slog.DebugContext(req.Context(), "bearer token verification failed", slog.Any("error", err))
		return errUnauthorized
	}
	h, ok := holderFrom(req.Context())
	if !ok {
		slog.ErrorContext(req.Context(), "principal holder not initialized; SeedContext must run before validation")
		return errUnauthorized
	}
	principal := claims.principal()
	h.principal = &principal
	return nil
}

// BearerToken returns the Bearer credential, or "" for any other header.
func BearerToken(header string) string {
	const prefix = "Bearer "
	if len(header) > len(prefix) && strings.EqualFold(header[:len(prefix)], prefix) {
		return strings.TrimSpace(header[len(prefix):])
	}
	return ""
}
