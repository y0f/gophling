package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

// clearEnv unsets every FORGE_* variable for the test, so Load sees only what
// the test sets and not the developer's shell; t.Setenv restores them after.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "FORGE_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func validConfig() Config {
	c := Config{Env: EnvDevelopment}
	c.HTTP.Port = 8080
	c.HTTP.RateLimitPerSecond = 50
	c.HTTP.RateLimitBurst = 100
	c.HTTP.MaxBodyBytes = 1 << 20
	c.HTTP.ReadHeaderTimeout = 5 * time.Second
	c.HTTP.ShutdownTimeout = 20 * time.Second
	c.Auth.Issuer = "gophling"
	c.Auth.Audience = "gophling"
	c.Auth.DevTokenTTL = 24 * time.Hour
	c.Database.URL = "postgres://forge:forge@localhost:5432/forge"
	c.Database.MaxConns = 10
	c.Database.MinConns = 2
	c.Log.Level = "info"
	c.Log.Format = "json"
	c.Telemetry.SampleRatio = 1
	return c
}

func TestValidate(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"unknown env", func(c *Config) { c.Env = "staging" }},
		{"missing database url", func(c *Config) { c.Database.URL = "" }},
		{"min exceeds max conns", func(c *Config) { c.Database.MinConns = 99 }},
		{"production needs verifier", func(c *Config) { c.Env = EnvProduction }},
		{"sample ratio out of range", func(c *Config) { c.Telemetry.SampleRatio = 2 }},
		{"port out of range", func(c *Config) { c.HTTP.Port = 0 }},
		{"zero rate limit", func(c *Config) { c.HTTP.RateLimitPerSecond = 0 }},
		{"zero burst", func(c *Config) { c.HTTP.RateLimitBurst = 0 }},
		{"zero max body", func(c *Config) { c.HTTP.MaxBodyBytes = 0 }},
		{"unknown log level", func(c *Config) { c.Log.Level = "dbug" }},
		{"unknown log format", func(c *Config) { c.Log.Format = "jsonn" }},
		{"zero max conns", func(c *Config) { c.Database.MaxConns, c.Database.MinConns = 0, 0 }},
		{"negative min conns", func(c *Config) { c.Database.MinConns = -1 }},
		{"both jwks and public key", func(c *Config) {
			c.Auth.JWKSURL = "https://issuer.example/jwks.json"
			c.Auth.PublicKeyPath = "/keys/public.pem"
		}},
		{"production without issuer", func(c *Config) {
			c.Env, c.Auth.JWKSURL, c.Auth.Issuer = EnvProduction, "https://issuer.example/jwks.json", " "
		}},
		{"production without audience", func(c *Config) {
			c.Env, c.Auth.JWKSURL, c.Auth.Audience = EnvProduction, "https://issuer.example/jwks.json", ""
		}},
		{"development verifier without issuer", func(c *Config) {
			c.Auth.PublicKeyPath, c.Auth.Issuer = "/keys/public.pem", ""
		}},
		{"zero dev token ttl", func(c *Config) { c.Auth.DevTokenTTL = 0 }},
		{"negative dev token ttl", func(c *Config) { c.Auth.DevTokenTTL = -time.Hour }},
		{"admin port out of range", func(c *Config) { c.Admin.Enabled, c.Admin.Token, c.Admin.Port = true, "t", 70000 }},
		{"admin port zero", func(c *Config) { c.Admin.Enabled, c.Admin.Token, c.Admin.Port = true, "t", 0 }},
		{"zero header timeout", func(c *Config) { c.HTTP.ReadHeaderTimeout = 0 }},
		{"zero shutdown timeout", func(c *Config) { c.HTTP.ShutdownTimeout = 0 }},
		{"negative read timeout", func(c *Config) { c.HTTP.ReadTimeout = -time.Second }},
		{"negative write timeout", func(c *Config) { c.HTTP.WriteTimeout = -time.Second }},
		{"negative idle timeout", func(c *Config) { c.HTTP.IdleTimeout = -time.Second }},
		{"negative drain delay", func(c *Config) { c.HTTP.DrainDelay = -time.Second }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validConfig()
			tt.mutate(&c)
			if err := c.Validate(); err == nil {
				t.Errorf("expected validation error for %s", tt.name)
			}
		})
	}
}

// An unset FORGE_ENV must fail closed: it means production, which refuses to
// start without a real token verifier.
func TestLoadDefaultsToProduction(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", "")
	t.Setenv("FORGE_AUTH_JWKS_URL", "")
	t.Setenv("FORGE_AUTH_PUBLIC_KEY_PATH", "")
	if _, err := Load(); err == nil {
		t.Fatal("unset FORGE_ENV loaded without a verifier; want the production check to fail")
	}

	t.Setenv("FORGE_AUTH_JWKS_URL", "https://issuer.example/.well-known/jwks.json")
	t.Setenv("FORGE_AUTH_ISSUER", "https://issuer.example/")
	t.Setenv("FORGE_AUTH_AUDIENCE", "api")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.IsProduction() {
		t.Errorf("env = %q, want %q", cfg.Env, EnvProduction)
	}
}

func TestLoadAcceptsLogSettingsCaseInsensitively(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_LOG_LEVEL", "Debug")
	t.Setenv("FORGE_LOG_FORMAT", "TEXT")
	if _, err := Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
}

// Surrounding whitespace is tolerated the same way for level and format, and
// Load hands the logger the trimmed value.
func TestLoadTrimsLogSettings(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_LOG_LEVEL", " debug ")
	t.Setenv("FORGE_LOG_FORMAT", "text ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Log.Level != "debug" || cfg.Log.Format != "text" {
		t.Errorf("log = %q/%q, want debug/text", cfg.Log.Level, cfg.Log.Format)
	}
}

func TestLoadParsesTrustedProxies(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_HTTP_TRUSTED_PROXIES", "10.0.0.0/8,fd00::/8")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.HTTP.TrustedProxies) != 2 {
		t.Fatalf("trusted proxies = %v, want two prefixes", cfg.HTTP.TrustedProxies)
	}
	if got := cfg.HTTP.TrustedProxies[0].String(); got != "10.0.0.0/8" {
		t.Errorf("first prefix = %s, want 10.0.0.0/8", got)
	}
	if got := cfg.HTTP.TrustedProxies[1].String(); got != "fd00::/8" {
		t.Errorf("second prefix = %s, want fd00::/8", got)
	}
}

func TestLoadRejectsTrustedProxyWithoutPrefixLength(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_HTTP_TRUSTED_PROXIES", "10.0.0.1")
	if _, err := Load(); err == nil {
		t.Fatal("expected a parse error for a bare address without a prefix length")
	}
}

func TestLoadDefaultsToNoTrustedProxies(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_HTTP_TRUSTED_PROXIES", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.HTTP.TrustedProxies) != 0 {
		t.Errorf("trusted proxies = %v, want none", cfg.HTTP.TrustedProxies)
	}
}

func TestValidateAcceptsEdgeValues(t *testing.T) {
	c := validConfig()
	c.Env = EnvProduction
	c.Auth.PublicKeyPath = "/keys/public.pem"
	c.HTTP.ReadTimeout, c.HTTP.WriteTimeout, c.HTTP.IdleTimeout, c.HTTP.DrainDelay = 0, 0, 0, 0
	c.Database.MinConns = 0
	c.Admin.Port = 0 // ignored while the admin listener is disabled
	if err := c.Validate(); err != nil {
		t.Fatalf("valid edge config rejected: %v", err)
	}
}

func TestLogLevelErrorListsEveryAcceptedValue(t *testing.T) {
	c := validConfig()
	c.Log.Level = "loud"
	err := c.Validate()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, level := range []string{"debug", "info", "warn", "warning", "error"} {
		if !strings.Contains(err.Error(), level) {
			t.Errorf("error %q does not mention %q", err, level)
		}
		c.Log.Level = level
		if err := c.Validate(); err != nil {
			t.Errorf("level %q rejected: %v", level, err)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Telemetry.ServiceName != "gophling" || cfg.Auth.Issuer != "gophling" || cfg.Auth.Audience != "gophling" {
		t.Errorf("service/issuer/audience = %q/%q/%q, want gophling", cfg.Telemetry.ServiceName, cfg.Auth.Issuer, cfg.Auth.Audience)
	}
}

func TestLoadTrimsCORSOrigins(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_HTTP_CORS_ALLOWED_ORIGINS", " https://a.example , https://b.example,")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	got := strings.Join(cfg.HTTP.CORSAllowedOrigins, "|")
	if got != "https://a.example|https://b.example" {
		t.Errorf("origins = %q, want the two trimmed origins", got)
	}
}

func TestLoadTrimsTrustedProxies(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_HTTP_TRUSTED_PROXIES", " 10.0.0.0/8 , fd00::/8 ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.HTTP.TrustedProxies) != 2 || cfg.HTTP.TrustedProxies[1].String() != "fd00::/8" {
		t.Errorf("trusted proxies = %v, want 10.0.0.0/8 and fd00::/8", cfg.HTTP.TrustedProxies)
	}
}

func TestLoadRejectsBothVerifiers(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_AUTH_JWKS_URL", "https://issuer.example/jwks.json")
	t.Setenv("FORGE_AUTH_PUBLIC_KEY_PATH", "/keys/public.pem")
	if _, err := Load(); err == nil {
		t.Fatal("both verifiers set loaded; want an error")
	}
}

// env substitutes envDefault for an empty value as well as an unset one, so
// production must refuse both rather than boot on a placeholder.
func TestLoadProductionRequiresIssuerAndAudience(t *testing.T) {
	for _, name := range []string{"FORGE_AUTH_ISSUER", "FORGE_AUTH_AUDIENCE"} {
		for _, value := range []string{"unset", "", " "} {
			t.Run(name+"="+value, func(t *testing.T) {
				clearEnv(t)
				t.Setenv("FORGE_ENV", EnvProduction)
				t.Setenv("FORGE_AUTH_JWKS_URL", "https://issuer.example/jwks.json")
				t.Setenv("FORGE_AUTH_ISSUER", "https://issuer.example/")
				t.Setenv("FORGE_AUTH_AUDIENCE", "api")
				if value == "unset" {
					if err := os.Unsetenv(name); err != nil {
						t.Fatal(err)
					}
				} else {
					t.Setenv(name, value)
				}
				if _, err := Load(); err == nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("err = %v, want one naming %s", err, name)
				}
			})
		}
	}
}

func TestLoadDevelopmentDefaultsIssuerAndAudience(t *testing.T) {
	for _, value := range []string{"unset", "", " "} {
		t.Run(value, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("FORGE_ENV", EnvDevelopment)
			if value != "unset" {
				t.Setenv("FORGE_AUTH_ISSUER", value)
				t.Setenv("FORGE_AUTH_AUDIENCE", value)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.Auth.Issuer != "gophling" || cfg.Auth.Audience != "gophling" {
				t.Errorf("issuer/audience = %q/%q, want gophling", cfg.Auth.Issuer, cfg.Auth.Audience)
			}
		})
	}
}

// A real verifier's tokens carry the identity provider's iss and aud, so the
// development fallback would reject every one of them.
func TestLoadDevelopmentVerifierNeedsIssuerAndAudience(t *testing.T) {
	for _, verifier := range []string{"FORGE_AUTH_JWKS_URL", "FORGE_AUTH_PUBLIC_KEY_PATH"} {
		t.Run(verifier, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("FORGE_ENV", EnvDevelopment)
			t.Setenv(verifier, "https://issuer.example/jwks.json")
			_, err := Load()
			for _, name := range []string{"FORGE_AUTH_ISSUER", "FORGE_AUTH_AUDIENCE"} {
				if err == nil || !strings.Contains(err.Error(), name) {
					t.Errorf("err = %v, want one naming %s", err, name)
				}
			}
			t.Setenv("FORGE_AUTH_ISSUER", "https://issuer.example/")
			t.Setenv("FORGE_AUTH_AUDIENCE", "api")
			cfg, err := Load()
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.Auth.Issuer != "https://issuer.example/" || cfg.Auth.Audience != "api" {
				t.Errorf("issuer/audience = %q/%q, want the configured values", cfg.Auth.Issuer, cfg.Auth.Audience)
			}
		})
	}
}

// A non-positive TTL would mint a token that is already expired.
func TestLoadDevelopmentRejectsNonPositiveDevTokenTTL(t *testing.T) {
	for _, ttl := range []string{"0s", "-1h"} {
		t.Run(ttl, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("FORGE_ENV", EnvDevelopment)
			t.Setenv("FORGE_AUTH_DEV_TOKEN_TTL", ttl)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "FORGE_AUTH_DEV_TOKEN_TTL") {
				t.Fatalf("err = %v, want one naming FORGE_AUTH_DEV_TOKEN_TTL", err)
			}
		})
	}
}

func TestLoadDevTokenSettings(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if strings.Join(cfg.Auth.DevRoles, ",") != "admin" || len(cfg.Auth.DevScopes) != 0 {
		t.Errorf("default dev roles/scopes = %v/%v, want [admin]/[]", cfg.Auth.DevRoles, cfg.Auth.DevScopes)
	}

	t.Setenv("FORGE_AUTH_DEV_ROLES", " viewer , ")
	t.Setenv("FORGE_AUTH_DEV_SCOPES", "widgets:write, notes:write")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := strings.Join(cfg.Auth.DevRoles, "|"); got != "viewer" {
		t.Errorf("dev roles = %q, want viewer", got)
	}
	if got := strings.Join(cfg.Auth.DevScopes, "|"); got != "widgets:write|notes:write" {
		t.Errorf("dev scopes = %q, want widgets:write|notes:write", got)
	}
}

func TestLoadProductionRejectsDevTokenSettings(t *testing.T) {
	for _, name := range []string{"FORGE_AUTH_DEV_ROLES", "FORGE_AUTH_DEV_SCOPES"} {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("FORGE_ENV", EnvProduction)
			t.Setenv("FORGE_AUTH_JWKS_URL", "https://issuer.example/jwks.json")
			t.Setenv("FORGE_AUTH_ISSUER", "https://issuer.example/")
			t.Setenv("FORGE_AUTH_AUDIENCE", "api")
			if _, err := Load(); err != nil {
				t.Fatalf("load without dev settings: %v", err)
			}
			t.Setenv(name, "admin")
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("err = %v, want one naming %s", err, name)
			}
		})
	}
}

func TestValidateCORSOrigins(t *testing.T) {
	for _, origin := range []string{"https://app.example", "http://localhost:3000", "https://[::1]:8443", "chrome-extension://abcdef", "http://x:443", "https://x:80"} {
		c := validConfig()
		c.HTTP.CORSAllowedOrigins = []string{origin}
		if err := c.Validate(); err != nil {
			t.Errorf("origin %q rejected: %v", origin, err)
		}
	}
	for _, origin := range []string{
		"*", "https://app.example/", "https://app.example/path", "https://app.example?x=1",
		"https://app.example?", "https://app.example#top", "https://app.example#", "app.example",
		"//app.example", "https://user@app.example", "https://App.example", "https://", "mailto:a@app.example",
		"https://a.example:443", "http://x:80", "http://x:", "https://[::1]:", "https://[::1]:443",
	} {
		c := validConfig()
		c.HTTP.CORSAllowedOrigins = []string{origin}
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "FORGE_HTTP_CORS_ALLOWED_ORIGINS") {
			t.Errorf("origin %q: err = %v, want one naming FORGE_HTTP_CORS_ALLOWED_ORIGINS", origin, err)
		}
	}
}

func TestLoadRejectsWildcardCORSOrigin(t *testing.T) {
	clearEnv(t)
	t.Setenv("FORGE_ENV", EnvDevelopment)
	t.Setenv("FORGE_HTTP_CORS_ALLOWED_ORIGINS", "https://a.example, *")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("err = %v, want the wildcard rejected", err)
	}
}

// Load ignores FORGE_* variables in the developer's shell once cleared.
func TestClearEnvIsolatesLoad(t *testing.T) {
	t.Setenv("FORGE_HTTP_PORT", "not-a-port")
	clearEnv(t)
	if _, set := os.LookupEnv("FORGE_HTTP_PORT"); set {
		t.Fatal("FORGE_HTTP_PORT still set after clearEnv")
	}
	t.Setenv("FORGE_ENV", EnvDevelopment)
	if _, err := Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
}
