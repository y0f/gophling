// Package auth verifies bearer tokens against JWKS, a static RSA key or an
// ephemeral development key, and resolves them to a Principal.
package auth

import "context"

type Principal struct {
	Subject string
	Roles   []string
	Scopes  []string
}

// rolePermissions is the built-in RBAC policy. Reads are public in
// api/openapi.yaml, so only write permissions exist until reads are protected.
var rolePermissions = map[string][]string{
	"admin":  {"widgets:write"},
	"editor": {"widgets:write"},
}

// HasPermission is true when a role or an explicit token scope grants it.
func (p Principal) HasPermission(permission string) bool {
	for _, s := range p.Scopes {
		if s == permission {
			return true
		}
	}
	for _, role := range p.Roles {
		for _, granted := range rolePermissions[role] {
			if granted == permission {
				return true
			}
		}
	}
	return false
}

type contextKey struct{}

// holder carries the principal out of validation; see SeedContext.
type holder struct {
	principal *Principal
}

func withHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, contextKey{}, &holder{})
}

func holderFrom(ctx context.Context) (*holder, bool) {
	h, ok := ctx.Value(contextKey{}).(*holder)
	return h, ok
}

// PrincipalFrom returns the principal, or false when the request is anonymous.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	h, ok := holderFrom(ctx)
	if !ok || h.principal == nil {
		return Principal{}, false
	}
	return *h.principal, true
}
