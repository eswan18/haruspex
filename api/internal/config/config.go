// Package config reads the process environment once, at start, and refuses
// to start on a bad one.
//
// The variable names, which are required, and the defaults are those of the
// Next.js app (docs/rewrite/inventory/platform.md section 6), so the
// Kubernetes configmaps and secrets carry over unchanged. Three names are new:
// PORT, HOST and WEB_DIST. One variable changed from optional to required:
// IDP_AUDIENCE, because without it any other app's token would pass as a
// session. There is no .env loading: outside Kubernetes the
// developer exports the variables.
package config

import (
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Secret is a configuration value that must never be printed. Formatting it
// with any verb, logging it with slog, or marshalling it as JSON yields
// "[redacted]"; only Reveal returns the value.
type Secret string

const redacted = "[redacted]"

// Reveal returns the secret itself. Call it only where the value is used.
func (s Secret) Reveal() string { return string(s) }

// String hides the value from fmt's %s and %v.
func (s Secret) String() string { return redacted }

// GoString hides the value from fmt's %#v.
func (s Secret) GoString() string { return redacted }

// LogValue hides the value from slog.
func (s Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalText hides the value from encoding/json and friends.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Config is the validated environment.
type Config struct {
	// DatabaseURL (DATABASE_URL, required) is the app_user connection
	// string. It must never be the owner's.
	DatabaseURL Secret

	// IDPBaseURL (IDP_BASE_URL, required) is identity's address for
	// server-to-server calls: token exchange, refresh, userinfo, JWKS.
	IDPBaseURL string
	// IDPPublicURL (IDP_PUBLIC_URL, required) is identity's address as
	// browsers see it: the authorize redirect and the expected issuer.
	// Swapping it with IDPBaseURL breaks sign-in one way or the other.
	IDPPublicURL string
	// IDPClientID and IDPClientSecret (IDP_CLIENT_ID, IDP_CLIENT_SECRET)
	// default to empty, as before; sign-in fails without them but the
	// process starts.
	IDPClientID     string
	IDPClientSecret Secret
	// IDPAudience (IDP_AUDIENCE, required, trimmed) is the audience session
	// tokens must carry. It is required because an unchecked audience would
	// let any other app's token from the same identity act as a session
	// (the old app allowed it unset; auth refuses to run without it).
	IDPAudience string

	// MCPResourceURL (MCP_RESOURCE_URL, trimmed) is the audience for /mcp
	// bearer tokens. Empty makes /mcp answer 503.
	MCPResourceURL string
	// AppBaseURL (APP_BASE_URL) is this app's public origin, used for
	// every absolute URL because TLS ends before the pod. Empty means
	// callers fall back to the request's origin. Required in production
	// (ProductionProblems); optional otherwise.
	AppBaseURL string
	// JWTSecret (JWT_SECRET) keys impersonation cookies and unsubscribe
	// links; those features fail without it. In production it is required
	// and must be at least MinJWTSecretBytes (ProductionProblems).
	JWTSecret Secret

	// PubSubTopic and GCPProjectID (PUBSUB_TOPIC, GCP_PROJECT_ID) are
	// needed at the first publish, not at start.
	PubSubTopic  string
	GCPProjectID string

	// Env (ENV, default "local") names the environment for the banner.
	Env string
	// NodeEnv (NODE_ENV) is kept under its old name because the configmap
	// sets it: "production" turns on Secure cookies and the production
	// Sentry sample rate, "development" logs every level.
	NodeEnv string

	// SentryDSN (SENTRY_DSN): empty disables Sentry.
	SentryDSN string
	// SentryEnabled is false only when SENTRY_ENABLED is exactly "false".
	SentryEnabled bool
	// SentryTracesSampleRate (SENTRY_TRACES_SAMPLE_RATE) is in [0, 1];
	// anything else falls back to 0.2 in production and 1 elsewhere.
	SentryTracesSampleRate float64

	// CSPImgSrc and CSPConnectSrc (CSP_IMG_SRC, CSP_CONNECT_SRC; origins
	// separated by spaces; default none) are the outside origins the
	// frontend's content security policy lets a page load images from and
	// send requests to, beyond this site itself. Avatars live on identity's
	// public bucket and browser errors go to Sentry; nothing else leaves.
	CSPImgSrc     []string
	CSPConnectSrc []string

	// LogLevel (LOG_LEVEL: debug, info, warn, error; any case; default
	// info). Development logs everything regardless.
	LogLevel slog.Level

	// Port (PORT, default 3000) is the port to listen on.
	Port int
	// Host (HOST, trimmed, default empty) is the address to listen on.
	// Empty means every interface, which is what the pod needs. The e2e
	// harness sets 127.0.0.1 so the server answers on IPv4 loopback only
	// and nothing it starts is reachable from the network or on [::1].
	// It is not validated here: an unusable address fails at listen, with
	// the address in the error.
	Host string
	// WebDist (WEB_DIST, default ./web/dist) is the built frontend. The
	// directory may be missing: the server then serves only the API.
	WebDist string
}

// Production reports whether NODE_ENV is "production".
func (c Config) Production() bool { return c.NodeEnv == "production" }

// MinJWTSecretBytes is the shortest JWT_SECRET production should run with. It
// keys the HMAC on impersonation cookies (which make a site admin of whoever
// holds a valid one) and on unsubscribe links, so it should be at least as
// long as the SHA-256 digest it keys. The fleet makes its secrets with
// Python's secrets.token_urlsafe(32): 43 characters.
const MinJWTSecretBytes = 32

// ProductionProblems lists what a production process (NODE_ENV=production)
// may not start without: APP_BASE_URL, without which sign-in would build its
// redirect URI from the request's Host header, and a JWT_SECRET of at least
// MinJWTSecretBytes. Empty when not in production. Load appends them to its
// own problems, so every one is listed at once and the server refuses to
// start (DECISIONS.md, 80).
func (c Config) ProductionProblems() []string {
	if !c.Production() {
		return nil
	}
	var problems []string
	if strings.TrimSpace(c.AppBaseURL) == "" {
		problems = append(problems, "APP_BASE_URL is required in production")
	}
	switch n := len(c.JWTSecret.Reveal()); {
	case n == 0:
		problems = append(problems, "JWT_SECRET is required in production")
	case n < MinJWTSecretBytes:
		// The length itself is not said: it is a fact about a secret.
		problems = append(problems, fmt.Sprintf("JWT_SECRET must be at least %d bytes in production", MinJWTSecretBytes))
	}
	return problems
}

// Load reads the environment. Every missing required variable is reported in
// one error, so a misconfigured deploy is fixed in one pass. The error never
// contains a value.
func Load() (Config, error) { return load(os.Getenv) }

func load(getenv func(string) string) (Config, error) {
	var problems []string
	required := func(name string) string {
		v := getenv(name)
		if v == "" {
			problems = append(problems, name+" is required")
		}
		return v
	}

	// A value of only white space counts as missing: it would be trimmed to
	// nothing anyway.
	requiredTrimmed := func(name string) string {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			problems = append(problems, name+" is required")
		}
		return v
	}

	c := Config{
		DatabaseURL:     Secret(required("DATABASE_URL")),
		IDPBaseURL:      required("IDP_BASE_URL"),
		IDPPublicURL:    required("IDP_PUBLIC_URL"),
		IDPClientID:     getenv("IDP_CLIENT_ID"),
		IDPClientSecret: Secret(getenv("IDP_CLIENT_SECRET")),
		IDPAudience:     requiredTrimmed("IDP_AUDIENCE"),
		MCPResourceURL:  strings.TrimSpace(getenv("MCP_RESOURCE_URL")),
		AppBaseURL:      getenv("APP_BASE_URL"),
		JWTSecret:       Secret(getenv("JWT_SECRET")),
		PubSubTopic:     getenv("PUBSUB_TOPIC"),
		GCPProjectID:    getenv("GCP_PROJECT_ID"),
		Env:             orDefault(getenv("ENV"), "local"),
		NodeEnv:         getenv("NODE_ENV"),
		SentryDSN:       getenv("SENTRY_DSN"),
		SentryEnabled:   getenv("SENTRY_ENABLED") != "false",
		WebDist:         orDefault(getenv("WEB_DIST"), "./web/dist"),
		Port:            3000,
		Host:            strings.TrimSpace(getenv("HOST")),
	}

	c.SentryTracesSampleRate = sampleRate(getenv("SENTRY_TRACES_SAMPLE_RATE"), c.Production())
	c.LogLevel = logLevel(getenv("LOG_LEVEL"), c.NodeEnv == "development")

	for name, dst := range map[string]*[]string{
		"CSP_IMG_SRC":     &c.CSPImgSrc,
		"CSP_CONNECT_SRC": &c.CSPConnectSrc,
	} {
		for _, origin := range strings.Fields(getenv(name)) {
			if !cspOrigin.MatchString(origin) {
				problems = append(problems, name+" must be origins like https://host, separated by spaces")
				break
			}
			*dst = append(*dst, origin)
		}
	}

	if raw := getenv("PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			problems = append(problems, "PORT must be a number from 1 to 65535")
		} else {
			c.Port = port
		}
	}

	problems = append(problems, c.ProductionProblems()...)

	if len(problems) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %s", strings.Join(problems, "; "))
	}
	return c, nil
}

// cspOrigin is one origin a policy may name: a scheme and a host, with an
// optional leading wildcard label and port. Nothing that could end the
// directive or start another (a quote, a semicolon, a comma) can match.
var cspOrigin = regexp.MustCompile(`^https?://(\*\.)?[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*(:[0-9]{1,5})?$`)

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// sampleRate mirrors lib/sentry-utils.ts: parse as a float; anything
// non-finite or outside [0, 1] falls back to the default.
func sampleRate(raw string, production bool) float64 {
	fallback := 1.0
	if production {
		fallback = 0.2
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return fallback
	}
	return v
}

// logLevel mirrors lib/logger.ts. Development logs everything. Otherwise
// LOG_LEVEL picks the minimum, defaulting to info. An unrecognised value
// logged everything in the old logger (its index lookup returned -1, below
// every level), and that quirk is kept.
func logLevel(raw string, development bool) slog.Level {
	if development {
		return slog.LevelDebug
	}
	switch strings.ToLower(raw) {
	case "":
		return slog.LevelInfo
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelDebug
	}
}

// ListenAddress is the host:port the server listens on: HOST (empty for
// every interface) and PORT, joined so an IPv6 literal is bracketed.
func (c Config) ListenAddress() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}
