// Package config loads runtime configuration from the environment and
// validates it at boot.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

type Config struct {
	// Env defaults to production so a deployment that forgets FORGE_ENV fails
	// closed: a real verifier is required and CORS is not reflected.
	Env       string          `env:"FORGE_ENV" envDefault:"production"`
	HTTP      HTTPConfig      `envPrefix:"FORGE_HTTP_"`
	Admin     AdminConfig     `envPrefix:"FORGE_ADMIN_"`
	Database  DatabaseConfig  `envPrefix:"FORGE_DB_"`
	Telemetry TelemetryConfig `envPrefix:"FORGE_OTEL_"`
	Auth      AuthConfig      `envPrefix:"FORGE_AUTH_"`
	Log       LogConfig       `envPrefix:"FORGE_LOG_"`
}

type HTTPConfig struct {
	Host               string        `env:"HOST" envDefault:"0.0.0.0"`
	Port               int           `env:"PORT" envDefault:"8080"`
	ReadHeaderTimeout  time.Duration `env:"READ_HEADER_TIMEOUT" envDefault:"5s"`
	ReadTimeout        time.Duration `env:"READ_TIMEOUT" envDefault:"15s"`
	WriteTimeout       time.Duration `env:"WRITE_TIMEOUT" envDefault:"15s"`
	IdleTimeout        time.Duration `env:"IDLE_TIMEOUT" envDefault:"60s"`
	ShutdownTimeout    time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"20s"`
	DrainDelay         time.Duration `env:"DRAIN_DELAY" envDefault:"2s"`
	CORSAllowedOrigins []string      `env:"CORS_ALLOWED_ORIGINS" envSeparator:","`
	RateLimitPerSecond float64       `env:"RATE_LIMIT_PER_SECOND" envDefault:"50"`
	RateLimitBurst     int           `env:"RATE_LIMIT_BURST" envDefault:"100"`
	MaxBodyBytes       int64         `env:"MAX_BODY_BYTES" envDefault:"1048576"`
	// TrustedProxies are the CIDR ranges whose X-Forwarded-For is believed.
	// Empty trusts nobody and the TCP peer is the client.
	TrustedProxies Prefixes `env:"TRUSTED_PROXIES"`
}

// Prefixes parses a comma-separated CIDR list, ignoring blanks around entries.
type Prefixes []netip.Prefix

func (p *Prefixes) UnmarshalText(text []byte) error {
	var out Prefixes
	for _, part := range strings.Split(string(text), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return err
		}
		out = append(out, prefix)
	}
	*p = out
	return nil
}

// AdminConfig controls the pprof and expvar listener, which is never mounted
// on the public server.
type AdminConfig struct {
	Enabled bool   `env:"ENABLED" envDefault:"false"`
	Host    string `env:"HOST" envDefault:"127.0.0.1"`
	Port    int    `env:"PORT" envDefault:"6060"`
	Token   string `env:"TOKEN"`
}

type DatabaseConfig struct {
	URL               string        `env:"URL" envDefault:"postgres://forge:forge@localhost:5432/forge?sslmode=disable"`
	MaxConns          int32         `env:"MAX_CONNS" envDefault:"10"`
	MinConns          int32         `env:"MIN_CONNS" envDefault:"2"`
	MaxConnLifetime   time.Duration `env:"MAX_CONN_LIFETIME" envDefault:"1h"`
	MaxConnIdleTime   time.Duration `env:"MAX_CONN_IDLE_TIME" envDefault:"30m"`
	HealthCheckPeriod time.Duration `env:"HEALTH_CHECK_PERIOD" envDefault:"1m"`
	ConnectTimeout    time.Duration `env:"CONNECT_TIMEOUT" envDefault:"10s"`
}

type TelemetryConfig struct {
	ServiceName  string  `env:"SERVICE_NAME" envDefault:"gophling"`
	OTLPEndpoint string  `env:"OTLP_ENDPOINT"`
	SampleRatio  float64 `env:"SAMPLE_RATIO" envDefault:"1.0"`
}

// AuthConfig selects how bearer tokens are verified: at most one of JWKSURL
// and PublicKeyPath, and one is required in production. Development without
// either uses an ephemeral key.
type AuthConfig struct {
	JWKSURL       string        `env:"JWKS_URL"`
	PublicKeyPath string        `env:"PUBLIC_KEY_PATH"`
	Issuer        string        `env:"ISSUER" envDefault:"gophling"`
	Audience      string        `env:"AUDIENCE" envDefault:"gophling"`
	DevTokenTTL   time.Duration `env:"DEV_TOKEN_TTL" envDefault:"24h"`
}

type LogConfig struct {
	Level  string `env:"LEVEL" envDefault:"info"`
	Format string `env:"FORMAT" envDefault:"json"`
}

// Load reads the environment into a Config and validates it.
func Load() (Config, error) {
	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse environment: %w", err)
	}
	// Trimmed here so validation and the consumers see the same value.
	cfg.Log.Level = strings.TrimSpace(cfg.Log.Level)
	cfg.Log.Format = strings.TrimSpace(cfg.Log.Format)
	cfg.HTTP.CORSAllowedOrigins = trimList(cfg.HTTP.CORSAllowedOrigins)
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// Version is the build version, set at link time with -ldflags -X.
func Version() string { return version }

var version = "dev"

func trimList(items []string) []string {
	var out []string
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (c Config) Validate() error {
	var errs []error
	if c.Env != EnvDevelopment && c.Env != EnvProduction {
		errs = append(errs, fmt.Errorf("FORGE_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, c.Env))
	}
	switch strings.ToLower(strings.TrimSpace(c.Log.Level)) {
	case "debug", "info", "warn", "warning", "error":
	default:
		errs = append(errs, fmt.Errorf("FORGE_LOG_LEVEL must be debug, info, warn, warning or error, got %q", c.Log.Level))
	}
	switch strings.ToLower(strings.TrimSpace(c.Log.Format)) {
	case "json", "text":
	default:
		errs = append(errs, fmt.Errorf("FORGE_LOG_FORMAT must be json or text, got %q", c.Log.Format))
	}
	if c.HTTP.Port < 1 || c.HTTP.Port > 65535 {
		errs = append(errs, fmt.Errorf("FORGE_HTTP_PORT out of range: %d", c.HTTP.Port))
	}
	errs = append(errs, c.HTTP.validateTimeouts()...)
	if c.Database.URL == "" {
		errs = append(errs, errors.New("FORGE_DB_URL is required"))
	}
	if c.Database.MaxConns < 1 {
		errs = append(errs, fmt.Errorf("FORGE_DB_MAX_CONNS must be >= 1, got %d", c.Database.MaxConns))
	}
	if c.Database.MinConns < 0 {
		errs = append(errs, fmt.Errorf("FORGE_DB_MIN_CONNS must be >= 0, got %d", c.Database.MinConns))
	}
	if c.Database.MinConns > c.Database.MaxConns {
		errs = append(errs, fmt.Errorf("FORGE_DB_MIN_CONNS (%d) exceeds FORGE_DB_MAX_CONNS (%d)", c.Database.MinConns, c.Database.MaxConns))
	}
	if c.Auth.JWKSURL != "" && c.Auth.PublicKeyPath != "" {
		errs = append(errs, errors.New("set only one of FORGE_AUTH_JWKS_URL and FORGE_AUTH_PUBLIC_KEY_PATH"))
	}
	if c.IsProduction() {
		if c.Auth.JWKSURL == "" && c.Auth.PublicKeyPath == "" {
			errs = append(errs, errors.New("production requires FORGE_AUTH_JWKS_URL or FORGE_AUTH_PUBLIC_KEY_PATH"))
		}
		// An empty value would switch the iss or aud check off.
		if strings.TrimSpace(c.Auth.Issuer) == "" {
			errs = append(errs, errors.New("production requires FORGE_AUTH_ISSUER"))
		}
		if strings.TrimSpace(c.Auth.Audience) == "" {
			errs = append(errs, errors.New("production requires FORGE_AUTH_AUDIENCE"))
		}
	}
	if c.Admin.Enabled {
		if c.Admin.Token == "" {
			errs = append(errs, errors.New("FORGE_ADMIN_TOKEN is required when FORGE_ADMIN_ENABLED is true"))
		}
		if c.Admin.Port < 1 || c.Admin.Port > 65535 {
			errs = append(errs, fmt.Errorf("FORGE_ADMIN_PORT out of range: %d", c.Admin.Port))
		}
	}
	if c.Telemetry.SampleRatio < 0 || c.Telemetry.SampleRatio > 1 {
		errs = append(errs, fmt.Errorf("FORGE_OTEL_SAMPLE_RATIO must be in [0,1], got %v", c.Telemetry.SampleRatio))
	}
	if c.HTTP.RateLimitPerSecond <= 0 {
		errs = append(errs, fmt.Errorf("FORGE_HTTP_RATE_LIMIT_PER_SECOND must be > 0, got %v", c.HTTP.RateLimitPerSecond))
	}
	if c.HTTP.RateLimitBurst < 1 {
		errs = append(errs, fmt.Errorf("FORGE_HTTP_RATE_LIMIT_BURST must be >= 1, got %d", c.HTTP.RateLimitBurst))
	}
	if c.HTTP.MaxBodyBytes < 1 {
		errs = append(errs, fmt.Errorf("FORGE_HTTP_MAX_BODY_BYTES must be >= 1, got %d", c.HTTP.MaxBodyBytes))
	}
	return errors.Join(errs...)
}

// validateTimeouts rejects negative durations. Read, write and idle may be
// zero, which net/http treats as no limit; the header and shutdown timeouts
// may not, since zero leaves slow clients unbounded or skips draining.
func (h HTTPConfig) validateTimeouts() []error {
	var errs []error
	for _, d := range []struct {
		name      string
		value     time.Duration
		allowZero bool
	}{
		{"FORGE_HTTP_READ_HEADER_TIMEOUT", h.ReadHeaderTimeout, false},
		{"FORGE_HTTP_SHUTDOWN_TIMEOUT", h.ShutdownTimeout, false},
		{"FORGE_HTTP_READ_TIMEOUT", h.ReadTimeout, true},
		{"FORGE_HTTP_WRITE_TIMEOUT", h.WriteTimeout, true},
		{"FORGE_HTTP_IDLE_TIMEOUT", h.IdleTimeout, true},
		{"FORGE_HTTP_DRAIN_DELAY", h.DrainDelay, true},
	} {
		switch {
		case d.value < 0:
			errs = append(errs, fmt.Errorf("%s must not be negative, got %s", d.name, d.value))
		case d.value == 0 && !d.allowZero:
			errs = append(errs, fmt.Errorf("%s must be > 0", d.name))
		}
	}
	return errs
}
