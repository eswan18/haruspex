package auth

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

const subPat = "11111111-1111-4111-8111-111111111111"

type validatorWorld struct {
	idp   *fakeIDP
	clock *clock
	v     *Validator
}

func newValidatorWorld(t *testing.T, mods ...func(*ValidatorConfig)) validatorWorld {
	t.Helper()
	c := newClock()
	idp := newFakeIDP(t, c)
	cfg := ValidatorConfig{
		IDPBaseURL: idp.srv.URL, Issuer: testIssuer, SessionAudience: testAudience,
		BearerResource: testResource, HTTPClient: idp.srv.Client(), Now: c.Now,
	}
	for _, m := range mods {
		m(&cfg)
	}
	return validatorWorld{idp: idp, clock: c, v: NewValidator(cfg)}
}

func wantInvalid(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken", err)
	}
	if errors.Is(err, ErrKeysUnreachable) {
		t.Fatalf("err = %v is also ErrKeysUnreachable", err)
	}
}

func TestValidateSession(t *testing.T) {
	ctx := context.Background()

	t.Run("accepts a token minted for the web client", func(t *testing.T) {
		w := newValidatorWorld(t)
		w.idp.profiles[subPat] = profile{Email: "pat@example.com", Username: "patty"}
		claims, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, claim("aud", testAudience)))
		if err != nil {
			t.Fatal(err)
		}
		if claims.Subject != subPat || deref(claims.Email) != "pat@example.com" || deref(claims.Username) != "patty" {
			t.Fatalf("claims = %+v", claims)
		}
		if want := w.clock.Now().Add(time.Hour); !claims.ExpiresAt.Equal(want) {
			t.Fatalf("ExpiresAt = %v, want %v", claims.ExpiresAt, want)
		}
	})

	t.Run("accepts it inside an aud array", func(t *testing.T) {
		w := newValidatorWorld(t)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, claim("aud", []string{"other", testAudience}))); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("absent username and email are nil, not empty", func(t *testing.T) {
		w := newValidatorWorld(t)
		claims, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
		if err != nil {
			t.Fatal(err)
		}
		if claims.Email != nil || claims.Username != nil {
			t.Fatalf("claims = %+v", claims)
		}
	})

	refused := []struct {
		name string
		mods []tokenMod
	}{
		{"rejects another app's token", []tokenMod{claim("aud", []string{"ethanswan:sensibility"})}},
		{"rejects a token for identity itself", []tokenMod{claim("aud", testIssuer)}},
		{"rejects a token with no aud", []tokenMod{noClaim("aud")}},
		{"rejects an audience that only contains ours as a substring", []tokenMod{claim("aud", testAudience+"-other")}},
		{"rejects an aud that is not a string or array", []tokenMod{claim("aud", 7)}},
		{"rejects a token whose aud is the MCP resource", []tokenMod{claim("aud", testResource)}},
		{"rejects a token whose aud array contains the MCP resource", []tokenMod{claim("aud", []string{testAudience, testResource})}},
		{"rejects a token from another issuer", []tokenMod{claim("iss", "https://evil.example")}},
		{"rejects an issuer that differs only by a trailing slash", []tokenMod{claim("iss", testIssuer+"/")}},
		{"rejects a token with no issuer", []tokenMod{noClaim("iss")}},
		{"rejects an issuer that is not a string", []tokenMod{claim("iss", []string{testIssuer})}},
		{"rejects an expired token", []tokenMod{claim("exp", newClock().Now().Unix()-1)}},
		{"rejects a token expiring this very second (no clock tolerance)", []tokenMod{claim("exp", newClock().Now().Unix())}},
		{"rejects a token with no exp", []tokenMod{noClaim("exp")}},
		{"rejects an exp that is a string", []tokenMod{claim("exp", "9999999999")}},
		{"rejects a token that is not yet valid", []tokenMod{claim("nbf", newClock().Now().Unix()+1)}},
		{"rejects an nbf that is not a number", []tokenMod{claim("nbf", "soon")}},
		{"rejects an iat that is not a number", []tokenMod{claim("iat", "then")}},
		{"rejects a token with no sub", []tokenMod{noClaim("sub")}},
		{"rejects an empty sub", []tokenMod{claim("sub", "")}},
		{"rejects a sub that is not a string", []tokenMod{claim("sub", 42)}},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			w := newValidatorWorld(t)
			_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, tc.mods...))
			wantInvalid(t, err)
		})
	}

	t.Run("the issuer is IDP_PUBLIC_URL, never the address the keys came from", func(t *testing.T) {
		w := newValidatorWorld(t)
		_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, claim("iss", w.idp.srv.URL)))
		wantInvalid(t, err)
	})

	t.Run("accepts exp one second ahead and nbf now", func(t *testing.T) {
		w := newValidatorWorld(t)
		now := w.clock.Now().Unix()
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, claim("exp", now+1), claim("nbf", now))); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a token stops validating the second it expires", func(t *testing.T) {
		w := newValidatorWorld(t)
		token := w.idp.sessionToken(subPat)
		w.clock.Advance(time.Hour - time.Second)
		if _, err := w.v.ValidateSession(ctx, token); err != nil {
			t.Fatal(err)
		}
		w.clock.Advance(time.Second)
		_, err := w.v.ValidateSession(ctx, token)
		wantInvalid(t, err)
	})

	t.Run("does not check typ: the e2e stub's typ JWT and a missing typ both pass", func(t *testing.T) {
		w := newValidatorWorld(t)
		for _, mod := range []tokenMod{header("typ", "JWT"), noHeader("typ")} {
			if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, mod)); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("logs the refusal without the token", func(t *testing.T) {
		logs := captureLogs(t)
		w := newValidatorWorld(t)
		token := w.idp.sessionToken(subPat, claim("aud", "ethanswan:sensibility"))
		_, err := w.v.ValidateSession(ctx, token)
		wantInvalid(t, err)
		out := logs.String()
		if !strings.Contains(out, "Refused a token minted for another audience") || !strings.Contains(out, subPat) {
			t.Fatalf("log = %s", out)
		}
		assertNoTokenIn(t, out, token)
		assertNoTokenIn(t, err.Error(), token)
	})

	t.Run("logs the MCP rejection without the token", func(t *testing.T) {
		logs := captureLogs(t)
		w := newValidatorWorld(t)
		token := w.idp.sessionToken(subPat, claim("aud", []string{testAudience, testResource}))
		_, err := w.v.ValidateSession(ctx, token)
		wantInvalid(t, err)
		if !strings.Contains(logs.String(), "Refused an MCP access token as a web session token") {
			t.Fatalf("log = %s", logs.String())
		}
		assertNoTokenIn(t, logs.String(), token)
	})

	t.Run("does not match the MCP resource as a substring", func(t *testing.T) {
		w := newValidatorWorld(t)
		aud := []string{testAudience, testResource + "/extra"}
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, claim("aud", aud))); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("accepts an MCP-aud token unchanged when MCP_RESOURCE_URL is unset", func(t *testing.T) {
		// It still has to carry the web audience: only the extra exclusion
		// is switched off.
		w := newValidatorWorld(t, func(c *ValidatorConfig) { c.BearerResource = "  " })
		aud := []string{testAudience, testResource}
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat, claim("aud", aud))); err != nil {
			t.Fatal(err)
		}
	})

	// DEVIATION from "leaves the audience unchecked when IDP_AUDIENCE is
	// unset" (lib/idp/client.test.ts:295): unset now refuses everything.
	t.Run("refuses every token when IDP_AUDIENCE is unset", func(t *testing.T) {
		for _, unset := range []string{"", "   "} {
			w := newValidatorWorld(t, func(c *ValidatorConfig) { c.SessionAudience = unset })
			_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
			if !errors.Is(err, ErrAudienceNotConfigured) {
				t.Fatalf("err = %v, want ErrAudienceNotConfigured", err)
			}
			if w.idp.hits() != 0 {
				t.Fatal("the key set was fetched for a token that could never be accepted")
			}
		}
	})
}

func assertNoTokenIn(t *testing.T, text, token string) {
	t.Helper()
	if strings.Contains(text, token) {
		t.Fatal("the token appears in: " + text)
	}
	// Nor its signature or payload alone.
	for _, part := range strings.Split(token, ".") {
		if len(part) > 20 && strings.Contains(text, part) {
			t.Fatal("part of the token appears in: " + text)
		}
	}
}

func TestValidateAlgorithms(t *testing.T) {
	ctx := context.Background()

	// Each of these is tried against both entry points.
	both := func(t *testing.T, w validatorWorld, token string) {
		t.Helper()
		_, err := w.v.ValidateSession(ctx, token)
		wantInvalid(t, err)
		_, err = w.v.ValidateBearer(ctx, token)
		wantInvalid(t, err)
	}

	t.Run("rejects alg none", func(t *testing.T) {
		w := newValidatorWorld(t)
		h, c := w.idp.sessionParts(subPat, header("alg", "none"))
		for _, token := range []string{
			b64JSON(t, h) + "." + b64JSON(t, c) + ".",
			b64JSON(t, h) + "." + b64JSON(t, c),
			b64JSON(t, h) + "." + b64JSON(t, c) + ".AAAA",
		} {
			both(t, w, token)
		}
		for _, alg := range []string{"None", "NONE", "nOnE"} {
			h["alg"] = alg
			both(t, w, b64JSON(t, h)+"."+b64JSON(t, c)+".")
		}
		if w.idp.hits() != 0 {
			t.Fatal("an unsigned token got as far as fetching keys")
		}
	})

	t.Run("rejects an HS256-signed token", func(t *testing.T) {
		w := newValidatorWorld(t)
		h, c := w.idp.sessionParts(subPat, header("alg", "HS256"))
		both(t, w, signHS256(t, []byte("some shared secret"), h, c))
	})

	t.Run("rejects HS256 keyed with the public key (algorithm confusion)", func(t *testing.T) {
		w := newValidatorWorld(t)
		pub := &w.idp.key.PublicKey
		der, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
		x := pub.X.FillBytes(make([]byte, 32))
		y := pub.Y.FillBytes(make([]byte, 32))
		secrets := [][]byte{
			pemBytes, der, x, append(append([]byte{4}, x...), y...),
			[]byte(base64.RawURLEncoding.EncodeToString(x)),
		}
		for _, mods := range [][]tokenMod{
			{header("alg", "HS256")},
			{header("alg", "HS256"), claim("aud", []string{testResource}), claim("scope", "haruspex:write")},
		} {
			h, c := w.idp.sessionParts(subPat, mods...)
			for _, secret := range secrets {
				both(t, w, signHS256(t, secret, h, c))
			}
		}
		if w.idp.hits() != 0 {
			t.Fatal("an HS256 token got as far as fetching keys")
		}
	})

	t.Run("rejects a real ES256 signature relabelled as another algorithm", func(t *testing.T) {
		w := newValidatorWorld(t)
		for _, alg := range []string{"ES384", "ES512", "RS256", "PS256", "EdDSA", "HS512", ""} {
			h, c := w.idp.sessionParts(subPat, header("alg", alg))
			both(t, w, signES256(t, w.idp.key, h, c))
		}
	})

	t.Run("rejects a token signed by another key under our kid", func(t *testing.T) {
		w := newValidatorWorld(t)
		h, c := w.idp.sessionParts(subPat)
		both(t, w, signES256(t, newKey(t), h, c))
	})

	t.Run("rejects a token whose payload was changed after signing", func(t *testing.T) {
		w := newValidatorWorld(t)
		parts := strings.Split(w.idp.sessionToken(subPat), ".")
		_, c := w.idp.sessionParts("22222222-2222-4222-8222-222222222222")
		both(t, w, parts[0]+"."+b64JSON(t, c)+"."+parts[2])
	})

	t.Run("rejects a key smuggled in the token's own header", func(t *testing.T) {
		w := newValidatorWorld(t)
		attacker := newKey(t)
		h, c := w.idp.sessionParts(subPat, header("jwk", publicJWK(attacker, w.idp.kid)))
		both(t, w, signES256(t, attacker, h, c))
	})

	t.Run("rejects something that is not a JWT", func(t *testing.T) {
		w := newValidatorWorld(t)
		for _, token := range []string{"", "not-a-jwt", "a.b", "a.b.c", "....", "{}", strings.Repeat("A", 5000)} {
			both(t, w, token)
		}
	})

	t.Run("rejects the JSON serialisation of a valid token", func(t *testing.T) {
		w := newValidatorWorld(t)
		parts := strings.Split(w.idp.sessionToken(subPat), ".")
		both(t, w, `{"protected":"`+parts[0]+`","payload":"`+parts[1]+`","signature":"`+parts[2]+`"}`)
	})

	t.Run("rejects a payload that is not a JSON object", func(t *testing.T) {
		w := newValidatorWorld(t)
		h, _ := w.idp.sessionParts(subPat)
		for _, payload := range []string{`"a string"`, `[1,2]`, `null`, `not json`} {
			input := b64JSON(t, h) + "." + base64.RawURLEncoding.EncodeToString([]byte(payload))
			// Properly signed, so only the payload's shape is at fault.
			signed := signRaw(t, w.idp, input)
			both(t, w, signed)
		}
	})
}

func signRaw(t *testing.T, f *fakeIDP, input string) string {
	t.Helper()
	// Reuse signES256's signing by round-tripping through its pieces is not
	// possible for a non-object payload, so sign the input directly.
	return input + "." + rawSignature(t, f, input)
}

func TestValidateBearer(t *testing.T) {
	ctx := context.Background()

	t.Run("accepts identity's access token for this resource", func(t *testing.T) {
		w := newValidatorWorld(t)
		claims, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read haruspex:write", claim("aud", testResource)))
		if err != nil {
			t.Fatal(err)
		}
		if claims.Subject != subPat || claims.ClientID != "mcp-client-1" {
			t.Fatalf("claims = %+v", claims)
		}
		if len(claims.Scopes) != 2 || !claims.HasScope("haruspex:read") || !claims.HasScope("haruspex:write") {
			t.Fatalf("scopes = %v", claims.Scopes)
		}
		if !claims.ExpiresAt.Equal(w.clock.Now().Add(time.Hour)) {
			t.Fatalf("ExpiresAt = %v", claims.ExpiresAt)
		}
	})

	t.Run("accepts typ application/at+jwt in any case", func(t *testing.T) {
		w := newValidatorWorld(t)
		for _, typ := range []string{"application/at+jwt", "APPLICATION/AT+JWT", "AT+JWT", "At+Jwt"} {
			if _, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read", header("typ", typ))); err != nil {
				t.Fatalf("typ %q: %v", typ, err)
			}
		}
	})

	t.Run("accepts aud as an array containing the resource", func(t *testing.T) {
		w := newValidatorWorld(t)
		aud := []string{"https://other.example/mcp", testResource}
		if _, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read", claim("aud", aud))); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("parses scope on any white space and ignores a scope that is not a string", func(t *testing.T) {
		w := newValidatorWorld(t)
		claims, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "  haruspex:read\t\n other  "))
		if err != nil || len(claims.Scopes) != 2 || claims.Scopes[0] != "haruspex:read" || claims.Scopes[1] != "other" {
			t.Fatalf("scopes = %v, err = %v", claims.Scopes, err)
		}
		for _, mod := range []tokenMod{claim("scope", []string{"haruspex:read"}), noClaim("scope")} {
			claims, err = w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "", mod))
			if err != nil || len(claims.Scopes) != 0 {
				t.Fatalf("scopes = %v, err = %v", claims.Scopes, err)
			}
		}
	})

	refused := []struct {
		name string
		mods []tokenMod
	}{
		{"rejects a token for another resource", []tokenMod{claim("aud", "https://other.example/mcp")}},
		{"rejects a resource that only has ours as a prefix", []tokenMod{claim("aud", testResource+"/")}},
		{"rejects a token with no aud", []tokenMod{noClaim("aud")}},
		{"rejects a token from another issuer", []tokenMod{claim("iss", "https://evil.example")}},
		{"rejects a token with no typ (an ID token)", []tokenMod{noHeader("typ")}},
		{"rejects typ JWT", []tokenMod{header("typ", "JWT")}},
		{"rejects a typ that is not a string", []tokenMod{header("typ", 1)}},
		{"rejects an expired token", []tokenMod{claim("exp", newClock().Now().Unix()-10)}},
		{"rejects a token that is not yet valid", []tokenMod{claim("nbf", newClock().Now().Unix()+10)}},
		{"rejects a token with no client_id", []tokenMod{noClaim("client_id")}},
		{"rejects an empty client_id", []tokenMod{claim("client_id", "")}},
		{"rejects a token with no exp", []tokenMod{noClaim("exp")}},
		{"rejects a token with no iat", []tokenMod{noClaim("iat")}},
		{"rejects a token with no sub", []tokenMod{noClaim("sub")}},
		{"rejects an empty sub", []tokenMod{claim("sub", "")}},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			w := newValidatorWorld(t)
			_, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read", tc.mods...))
			wantInvalid(t, err)
		})
	}

	t.Run("refuses with ErrNotConfigured when MCP_RESOURCE_URL or IDP_PUBLIC_URL is unset", func(t *testing.T) {
		for _, mod := range []func(*ValidatorConfig){
			func(c *ValidatorConfig) { c.BearerResource = "" },
			func(c *ValidatorConfig) { c.BearerResource = "  " },
			func(c *ValidatorConfig) { c.Issuer = "" },
		} {
			w := newValidatorWorld(t, mod)
			if w.v.BearerConfigured() {
				t.Fatal("BearerConfigured() = true")
			}
			_, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read"))
			if !errors.Is(err, ErrNotConfigured) {
				t.Fatalf("err = %v", err)
			}
		}
	})

	t.Run("trims the configured resource and issuer, as the MCP gate did", func(t *testing.T) {
		w := newValidatorWorld(t, func(c *ValidatorConfig) {
			c.BearerResource = " " + testResource + " "
		})
		if _, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read")); err != nil {
			t.Fatal(err)
		}
	})
}

// The two kinds of token must not be interchangeable in either direction.
func TestSessionAndBearerTokensAreNotInterchangeable(t *testing.T) {
	ctx := context.Background()
	w := newValidatorWorld(t)
	session := w.idp.sessionToken(subPat)
	bearer := w.idp.bearerToken(subPat, "haruspex:read haruspex:write")

	if _, err := w.v.ValidateSession(ctx, session); err != nil {
		t.Fatalf("session token as session: %v", err)
	}
	if _, err := w.v.ValidateBearer(ctx, bearer); err != nil {
		t.Fatalf("bearer token as bearer: %v", err)
	}

	t.Run("a session token offered as a bearer token is refused", func(t *testing.T) {
		// identity's web tokens also say typ at+jwt, so the audience is
		// what keeps them out.
		_, err := w.v.ValidateBearer(ctx, session)
		wantInvalid(t, err)
	})
	t.Run("a bearer token offered as a session is refused", func(t *testing.T) {
		_, err := w.v.ValidateSession(ctx, bearer)
		wantInvalid(t, err)
	})
	t.Run("a token carrying both audiences is refused as a session", func(t *testing.T) {
		both := w.idp.sessionToken(subPat, claim("aud", []string{testAudience, testResource}))
		_, err := w.v.ValidateSession(ctx, both)
		wantInvalid(t, err)
	})
}

func TestKeySet(t *testing.T) {
	ctx := context.Background()

	t.Run("fetches the keys once and reuses them for ten minutes", func(t *testing.T) {
		w := newValidatorWorld(t)
		token := w.idp.sessionToken(subPat)
		for i := 0; i < 5; i++ {
			if _, err := w.v.ValidateSession(ctx, token); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read")); err != nil {
			t.Fatal(err)
		}
		if got := w.idp.hits(); got != 1 {
			t.Fatalf("JWKS fetched %d times, want 1 (session and bearer share the cache)", got)
		}
		w.clock.Advance(jwksMaxAge - time.Second)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		if got := w.idp.hits(); got != 1 {
			t.Fatalf("JWKS fetched %d times before the cache aged out", got)
		}
		w.clock.Advance(time.Second)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		if got := w.idp.hits(); got != 2 {
			t.Fatalf("JWKS fetched %d times, want 2 after ten minutes", got)
		}
	})

	t.Run("fetches from IDP_BASE_URL's origin at /.well-known/jwks.json", func(t *testing.T) {
		for base, want := range map[string]string{
			"http://identity.identity-prod.svc.cluster.local":  "http://identity.identity-prod.svc.cluster.local/.well-known/jwks.json",
			"http://identity.identity-prod.svc.cluster.local/": "http://identity.identity-prod.svc.cluster.local/.well-known/jwks.json",
			"https://identity.test/some/path?x=1":              "https://identity.test/.well-known/jwks.json",
			"http://localhost:3101":                            "http://localhost:3101/.well-known/jwks.json",
		} {
			if got := jwksURL(base); got != want {
				t.Errorf("jwksURL(%q) = %q, want %q", base, got, want)
			}
		}
	})

	t.Run("concurrent first use makes one fetch", func(t *testing.T) {
		w := newValidatorWorld(t)
		w.idp.jwksOverride = func(rw http.ResponseWriter, r *http.Request) {
			time.Sleep(50 * time.Millisecond)
			w.idp.mu.Lock()
			keys := w.idp.published
			w.idp.mu.Unlock()
			writeJSONKeys(rw, keys)
		}
		token := w.idp.sessionToken(subPat)
		var wg sync.WaitGroup
		errs := make(chan error, 20)
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := w.v.ValidateSession(ctx, token)
				errs <- err
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := w.idp.hits(); got != 1 {
			t.Fatalf("JWKS fetched %d times, want 1", got)
		}
	})

	t.Run("an unknown kid within the cooldown is refused without another fetch", func(t *testing.T) {
		w := newValidatorWorld(t)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		w.idp.rotate("key-2", true) // published, but we looked a moment ago
		for i := 0; i < 3; i++ {
			_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
			wantInvalid(t, err)
		}
		if got := w.idp.hits(); got != 1 {
			t.Fatalf("JWKS fetched %d times during the cooldown, want 1", got)
		}
	})

	t.Run("an unknown kid after a key rotation is accepted once the cooldown has passed", func(t *testing.T) {
		w := newValidatorWorld(t)
		old := w.idp.sessionToken(subPat)
		if _, err := w.v.ValidateSession(ctx, old); err != nil {
			t.Fatal(err)
		}
		w.idp.rotate("key-2", true)
		w.clock.Advance(jwksCooldown)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatalf("token signed with the rotated key: %v", err)
		}
		if got := w.idp.hits(); got != 2 {
			t.Fatalf("JWKS fetched %d times, want 2", got)
		}
		// The old key is gone from the set, so its tokens no longer verify.
		_, err := w.v.ValidateSession(ctx, old)
		wantInvalid(t, err)
	})

	t.Run("an unknown kid with no rotation is a verdict on the token, not an outage", func(t *testing.T) {
		w := newValidatorWorld(t)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		w.clock.Advance(jwksCooldown)
		for _, validate := range []func(string) error{
			func(tok string) error { _, err := w.v.ValidateSession(ctx, tok); return err },
			func(tok string) error { _, err := w.v.ValidateBearer(ctx, tok); return err },
		} {
			wantInvalid(t, validate(w.idp.sessionToken(subPat, header("kid", "never-published"))))
		}
		// One refetch for the first unknown kid; the second came inside the
		// new cooldown.
		if got := w.idp.hits(); got != 2 {
			t.Fatalf("JWKS fetched %d times, want 2", got)
		}
	})

	t.Run("a rotated key that is not yet published is refused, then accepted when it is", func(t *testing.T) {
		w := newValidatorWorld(t)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		w.idp.rotate("key-2", false)
		w.clock.Advance(jwksCooldown)
		token := w.idp.sessionToken(subPat)
		_, err := w.v.ValidateSession(ctx, token)
		wantInvalid(t, err)
		w.idp.publishCurrent()
		w.clock.Advance(jwksCooldown)
		if _, err := w.v.ValidateSession(ctx, token); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a token with no kid uses the only key, and is refused when two could match", func(t *testing.T) {
		w := newValidatorWorld(t)
		token := w.idp.sessionToken(subPat, noHeader("kid"))
		if _, err := w.v.ValidateSession(ctx, token); err != nil {
			t.Fatal(err)
		}
		w.idp.mu.Lock()
		w.idp.published = append(w.idp.published, publicJWK(newKey(t), "key-other"))
		w.idp.mu.Unlock()
		w.clock.Advance(jwksMaxAge)
		_, err := w.v.ValidateSession(ctx, token)
		wantInvalid(t, err)
	})

	t.Run("ignores keys that could not have signed an ES256 token", func(t *testing.T) {
		w := newValidatorWorld(t)
		good := publicJWK(w.idp.key, w.idp.kid)
		encKey := good
		encKey.Use = "enc"
		wrongAlg := good
		wrongAlg.Alg = "ES384"
		w.idp.mu.Lock()
		w.idp.published = []jwk{
			{Kty: "RSA", Kid: w.idp.kid, N: "AQAB", E: "AQAB"},
			{Kty: "oct", Kid: w.idp.kid},
			{Kty: "unknown-type", Kid: w.idp.kid},
			encKey, wrongAlg,
		}
		w.idp.mu.Unlock()
		_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
		wantInvalid(t, err)

		w.idp.mu.Lock()
		w.idp.published = append(w.idp.published, good)
		w.idp.mu.Unlock()
		w.clock.Advance(jwksCooldown)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
	})
}

func writeJSONKeys(w http.ResponseWriter, keys []jwk) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"keys":` + mustJSON(keys) + `}`))
}

// outages are the ways the key source can fail to produce a key set. Ported
// from lib/mcp/auth.test.ts "when identity's keys cannot be fetched".
var outages = []struct {
	name  string
	serve http.HandlerFunc // nil: the server is closed instead
}{
	{"a 500 from identity", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }},
	{"a 404", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }},
	{"a 429 from the rate limiter", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(429)
		_, _ = w.Write([]byte("Rate limit exceeded. Please try again later."))
	}},
	{"a gateway's HTML page", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>502</html>")) }},
	{"a body that is not a key set", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"nope":[]}`)) }},
	{"a key set whose keys is not an array", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"keys":"x"}`)) }},
	{"a key set with a member that is not an object", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"keys":[7]}`)) }},
	{"an empty body", func(w http.ResponseWriter, _ *http.Request) {}},
	{"a timeout", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}},
	{"a refused connection", nil},
}

func TestKeySourceUnreachable(t *testing.T) {
	ctx := context.Background()
	for _, outage := range outages {
		t.Run(outage.name, func(t *testing.T) {
			w := newValidatorWorld(t)
			w.v.keys.timeout = 100 * time.Millisecond
			session := w.idp.sessionToken(subPat)
			bearer := w.idp.bearerToken(subPat, "haruspex:read")
			if outage.serve == nil {
				w.idp.srv.Close()
			} else {
				w.idp.jwksOverride = outage.serve
			}

			_, err := w.v.ValidateSession(ctx, session)
			if !errors.Is(err, ErrKeysUnreachable) || errors.Is(err, ErrInvalidToken) {
				t.Fatalf("session: err = %v, want ErrKeysUnreachable only", err)
			}
			_, err = w.v.ValidateBearer(ctx, bearer)
			if !errors.Is(err, ErrKeysUnreachable) || errors.Is(err, ErrInvalidToken) {
				t.Fatalf("bearer: err = %v, want ErrKeysUnreachable only", err)
			}
			assertNoTokenIn(t, err.Error(), bearer)
		})
	}

	t.Run("recovers as soon as identity does", func(t *testing.T) {
		w := newValidatorWorld(t)
		token := w.idp.sessionToken(subPat)
		w.idp.jwksOverride = func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(503) }
		if _, err := w.v.ValidateSession(ctx, token); !errors.Is(err, ErrKeysUnreachable) {
			t.Fatalf("err = %v", err)
		}
		w.idp.mu.Lock()
		w.idp.jwksOverride = nil
		w.idp.mu.Unlock()
		if _, err := w.v.ValidateSession(ctx, token); err != nil {
			t.Fatal(err)
		}
	})

	// Until decision 79 this was "stale keys are not used when the refetch
	// fails", and the last request below was ErrKeysUnreachable. The stale
	// set's later life is tested in jwks_test.go.
	t.Run("stale keys are used when the refetch fails", func(t *testing.T) {
		w := newValidatorWorld(t)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		w.idp.mu.Lock()
		w.idp.jwksOverride = func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(500) }
		w.idp.mu.Unlock()
		w.clock.Advance(jwksMaxAge - time.Minute)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatalf("within the cache lifetime an outage must not matter: %v", err)
		}
		w.clock.Advance(time.Minute)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatalf("past the cache lifetime the last set is kept through an outage: %v", err)
		}
		if got := w.idp.hits(); got != 2 {
			t.Fatalf("JWKS fetched %d times, want 2 (the refetch was tried)", got)
		}
	})

	t.Run("an unknown kid during an outage is an outage", func(t *testing.T) {
		w := newValidatorWorld(t)
		if _, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat)); err != nil {
			t.Fatal(err)
		}
		w.idp.mu.Lock()
		w.idp.jwksOverride = func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(500) }
		w.idp.mu.Unlock()
		w.clock.Advance(jwksCooldown)
		_, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read", header("kid", "key-9")))
		if !errors.Is(err, ErrKeysUnreachable) {
			t.Fatalf("err = %v, want ErrKeysUnreachable", err)
		}
	})

	t.Run("a caller that gives up does not strand the others", func(t *testing.T) {
		w := newValidatorWorld(t)
		release := make(chan struct{})
		w.idp.jwksOverride = func(rw http.ResponseWriter, _ *http.Request) {
			<-release
			w.idp.mu.Lock()
			keys := w.idp.published
			w.idp.mu.Unlock()
			writeJSONKeys(rw, keys)
		}
		token := w.idp.sessionToken(subPat)
		impatient, cancel := context.WithCancel(ctx)
		first := make(chan error, 1)
		go func() { _, err := w.v.ValidateSession(impatient, token); first <- err }()
		second := make(chan error, 1)
		go func() { _, err := w.v.ValidateSession(ctx, token); second <- err }()
		time.Sleep(30 * time.Millisecond)
		cancel()
		if err := <-first; !errors.Is(err, ErrKeysUnreachable) {
			t.Fatalf("cancelled caller: err = %v", err)
		}
		close(release)
		if err := <-second; err != nil {
			t.Fatalf("patient caller: %v", err)
		}
	})
}
