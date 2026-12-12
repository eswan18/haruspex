package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func minimal() map[string]string {
	return map[string]string{
		"DATABASE_URL":   "postgres://app_user:hunter2@db.example/neondb",
		"IDP_BASE_URL":   "http://identity.internal",
		"IDP_PUBLIC_URL": "https://identity.example",
		"IDP_AUDIENCE":   "ethanswan:haruspex",
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := load(env(minimal()))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Port != 3000 || c.WebDist != "./web/dist" || c.Env != "local" {
		t.Errorf("defaults: port=%d webdist=%q env=%q", c.Port, c.WebDist, c.Env)
	}
	if c.LogLevel != slog.LevelInfo || !c.SentryEnabled || c.SentryTracesSampleRate != 1 {
		t.Errorf("defaults: level=%v sentry=%v rate=%v", c.LogLevel, c.SentryEnabled, c.SentryTracesSampleRate)
	}
	if c.IDPClientID != "" || c.MCPResourceURL != "" || c.AppBaseURL != "" || c.Production() {
		t.Errorf("optional values should be empty: %+v", c)
	}
	if c.DatabaseURL.Reveal() != minimal()["DATABASE_URL"] {
		t.Error("Reveal should return the value")
	}
}

func TestLoadReportsEveryMissingRequiredVariableAtOnce(t *testing.T) {
	_, err := load(env(map[string]string{"PORT": "abc"}))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, name := range []string{"DATABASE_URL", "IDP_BASE_URL", "IDP_PUBLIC_URL", "IDP_AUDIENCE", "PORT"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s: %v", name, err)
		}
	}
	for _, optional := range []string{"JWT_SECRET", "IDP_CLIENT_ID", "MCP_RESOURCE_URL", "PUBSUB_TOPIC", "APP_BASE_URL"} {
		if strings.Contains(err.Error(), optional) {
			t.Errorf("%s is optional but was reported: %v", optional, err)
		}
	}
}

func TestLoadReadsEverything(t *testing.T) {
	m := minimal()
	for k, v := range map[string]string{
		"IDP_CLIENT_ID": "client", "IDP_CLIENT_SECRET": "s3cret", "IDP_AUDIENCE": "  ethanswan:haruspex ",
		"MCP_RESOURCE_URL": " https://haruspex.fyi/mcp\n", "APP_BASE_URL": "https://haruspex.fyi", "JWT_SECRET": "Zp3qk2v1mY0cQ8xW4rT6uA9bN5eL7hJ2sD1fG3kM0oP",
		"PUBSUB_TOPIC": "haruspex-events-prod", "GCP_PROJECT_ID": "ethans-services", "ENV": "prod",
		"NODE_ENV": "production", "SENTRY_DSN": "https://k@sentry.example/1", "SENTRY_ENABLED": "false",
		"LOG_LEVEL": "WARN", "PORT": "8080", "WEB_DIST": "/app/web",
	} {
		m[k] = v
	}
	c, err := load(env(m))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.IDPAudience != "ethanswan:haruspex" {
		t.Errorf("audience not trimmed: %q", c.IDPAudience)
	}
	if !c.Production() || c.SentryEnabled || c.SentryTracesSampleRate != 0.2 || c.LogLevel != slog.LevelWarn {
		t.Errorf("production=%v sentry=%v rate=%v level=%v", c.Production(), c.SentryEnabled, c.SentryTracesSampleRate, c.LogLevel)
	}
	if c.Port != 8080 || c.WebDist != "/app/web" || c.Env != "prod" || c.PubSubTopic != "haruspex-events-prod" ||
		c.GCPProjectID != "ethans-services" || c.IDPClientSecret.Reveal() != "s3cret" || c.JWTSecret.Reveal() != "Zp3qk2v1mY0cQ8xW4rT6uA9bN5eL7hJ2sD1fG3kM0oP" ||
		c.MCPResourceURL != "https://haruspex.fyi/mcp" || c.AppBaseURL != "https://haruspex.fyi" || c.IDPClientID != "client" {
		t.Errorf("values not read: %+v", c)
	}
}

func TestLoadRequiresAudience(t *testing.T) {
	for name, value := range map[string]string{"unset": "", "only white space": " \t\n"} {
		m := minimal()
		m["IDP_AUDIENCE"] = value
		_, err := load(env(m))
		if err == nil || !strings.Contains(err.Error(), "IDP_AUDIENCE is required") {
			t.Errorf("%s: err = %v, want IDP_AUDIENCE is required", name, err)
		}
	}
}

func TestSampleRate(t *testing.T) {
	cases := []struct {
		raw        string
		production bool
		want       float64
	}{
		{"", false, 1}, {"", true, 0.2}, {"0.5", true, 0.5}, {"0", true, 0}, {"1", false, 1},
		{"1.5", true, 0.2}, {"-0.1", false, 1}, {"NaN", true, 0.2}, {"Infinity", true, 0.2}, {"abc", false, 1},
	}
	for _, c := range cases {
		if got := sampleRate(c.raw, c.production); got != c.want {
			t.Errorf("sampleRate(%q, %v) = %v, want %v", c.raw, c.production, got, c.want)
		}
	}
}

func TestLogLevel(t *testing.T) {
	cases := []struct {
		raw         string
		development bool
		want        slog.Level
	}{
		{"", false, slog.LevelInfo}, {"debug", false, slog.LevelDebug}, {"Info", false, slog.LevelInfo},
		{"warn", false, slog.LevelWarn}, {"ERROR", false, slog.LevelError},
		{"error", true, slog.LevelDebug},    // development logs everything
		{"verbose", false, slog.LevelDebug}, // the old logger's quirk for an unknown level
	}
	for _, c := range cases {
		if got := logLevel(c.raw, c.development); got != c.want {
			t.Errorf("logLevel(%q, %v) = %v, want %v", c.raw, c.development, got, c.want)
		}
	}
}

func TestSecretsNeverPrint(t *testing.T) {
	m := minimal()
	m["IDP_CLIENT_SECRET"] = "client-s3cret"
	m["JWT_SECRET"] = "jwt-s3cret"
	c, err := load(env(m))
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("config", "config", c, "db", c.DatabaseURL)
	text := slog.New(slog.NewTextHandler(&buf, nil))
	text.Info("config", "config", c, "jwt", c.JWTSecret)
	fmt.Fprintf(&buf, "%v %+v %#v %s %q", c, c, c, c.DatabaseURL, c.JWTSecret)
	j, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	buf.Write(j)

	for _, secret := range []string{"hunter2", "client-s3cret", "jwt-s3cret"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("secret %q appeared in output", secret)
		}
	}
	if !strings.Contains(buf.String(), "[redacted]") {
		t.Error("expected the redaction marker in output")
	}
}

func TestLoadHost(t *testing.T) {
	cases := []struct {
		name, raw, wantHost, wantAddress string
	}{
		{"unset listens on every interface", "", "", ":3000"},
		{"IPv4 loopback", "127.0.0.1", "127.0.0.1", "127.0.0.1:3000"},
		{"trimmed", " 127.0.0.1\n", "127.0.0.1", "127.0.0.1:3000"},
		{"only white space is unset", " \t", "", ":3000"},
		{"IPv6 literal is bracketed", "::1", "::1", "[::1]:3000"},
		{"a name", "localhost", "localhost", "localhost:3000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := minimal()
			m["HOST"] = c.raw
			cfg, err := load(env(m))
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.Host != c.wantHost {
				t.Errorf("Host = %q, want %q", cfg.Host, c.wantHost)
			}
			if got := cfg.ListenAddress(); got != c.wantAddress {
				t.Errorf("ListenAddress() = %q, want %q", got, c.wantAddress)
			}
		})
	}
}

func TestListenAddressUsesPort(t *testing.T) {
	m := minimal()
	m["HOST"] = "127.0.0.1"
	m["PORT"] = "3100"
	cfg, err := load(env(m))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.ListenAddress(); got != "127.0.0.1:3100" {
		t.Errorf("ListenAddress() = %q, want 127.0.0.1:3100", got)
	}
}

func TestLoadContentSecurityPolicyOrigins(t *testing.T) {
	m := minimal()
	m["CSP_IMG_SRC"] = " https://pub-1.r2.dev  https://*.img.example:8443 "
	m["CSP_CONNECT_SRC"] = "https://o1.ingest.us.sentry.io"
	cfg, err := load(env(m))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := strings.Join(cfg.CSPImgSrc, "|"); got != "https://pub-1.r2.dev|https://*.img.example:8443" {
		t.Errorf("CSPImgSrc = %q", got)
	}
	if got := strings.Join(cfg.CSPConnectSrc, "|"); got != "https://o1.ingest.us.sentry.io" {
		t.Errorf("CSPConnectSrc = %q", got)
	}

	// Anything that could end the directive or start another is refused.
	for _, bad := range []string{
		"https://a.example;script-src",
		"https://a.example/path",
		"'unsafe-inline'",
		"*",
		"https:",
		"data:",
		"https://a.example,https://b.example",
		"javascript://x",
	} {
		for _, name := range []string{"CSP_IMG_SRC", "CSP_CONNECT_SRC"} {
			m := minimal()
			m[name] = bad
			if _, err := load(env(m)); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: err = %v, want a refusal naming it", name, bad, err)
			}
		}
	}
}

func TestLoadRefusesAnIncompleteProductionConfig(t *testing.T) {
	// What the fleet's secrets look like: secrets.token_urlsafe(32).
	generated := "Zp3qk2v1mY0cQ8xW4rT6uA9bN5eL7hJ2sD1fG3kM0oP"
	if len(generated) < MinJWTSecretBytes {
		t.Fatalf("a generated secret (%d bytes) would not pass", len(generated))
	}

	production := func(mods map[string]string) (Config, error) {
		m := minimal()
		m["NODE_ENV"] = "production"
		m["APP_BASE_URL"] = "https://haruspex.fyi"
		m["JWT_SECRET"] = generated
		for k, v := range mods {
			m[k] = v
		}
		return load(env(m))
	}

	t.Run("starts when both are set and the secret is long enough", func(t *testing.T) {
		if _, err := production(nil); err != nil {
			t.Fatalf("load: %v", err)
		}
		if _, err := production(map[string]string{"JWT_SECRET": strings.Repeat("s", MinJWTSecretBytes)}); err != nil {
			t.Fatalf("a secret of exactly the minimum: %v", err)
		}
	})

	t.Run("refuses, with every problem at once and never the secret", func(t *testing.T) {
		_, err := production(map[string]string{"APP_BASE_URL": "", "JWT_SECRET": "", "IDP_AUDIENCE": ""})
		if err == nil {
			t.Fatal("load accepted a production config with neither value")
		}
		for _, want := range []string{"IDP_AUDIENCE is required", "APP_BASE_URL is required in production", "JWT_SECRET is required in production"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not include %q", err, want)
			}
		}

		short := "hunter2-but-short"
		_, err = production(map[string]string{"APP_BASE_URL": " ", "JWT_SECRET": short})
		if err == nil {
			t.Fatal("load accepted a short secret and a blank origin")
		}
		got := err.Error()
		if !strings.Contains(got, "APP_BASE_URL is required in production") || !strings.Contains(got, "JWT_SECRET must be at least 32 bytes in production") {
			t.Errorf("error = %q", got)
		}
		if strings.Contains(got, short) || strings.Contains(got, "17") {
			t.Errorf("the secret or its length was reported: %q", got)
		}
	})

	t.Run("neither is required outside production", func(t *testing.T) {
		for _, nodeEnv := range []string{"", "development", "test"} {
			c, err := production(map[string]string{"NODE_ENV": nodeEnv, "APP_BASE_URL": "", "JWT_SECRET": ""})
			if err != nil {
				t.Errorf("NODE_ENV=%q: load refused: %v", nodeEnv, err)
			}
			if got := c.ProductionProblems(); len(got) != 0 {
				t.Errorf("NODE_ENV=%q: problems = %q", nodeEnv, got)
			}
		}
	})
}
