package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// refreshBuffer is how far ahead of expiry a session token is refreshed.
const refreshBuffer = 60 * time.Second

type sessionKey struct{}

// sessionState is what the middleware learned about the request beyond the
// caller, for this package's own handlers.
type sessionState struct {
	impersonationCookieValid bool
	// lookupFailed is set when the token was valid but the database could
	// not be asked whose it is. The request is then answered with an error.
	lookupFailed error
	unavailable  bool
	needsRenewal bool
}

// Impersonating reports the "impersonating" flag of GET /me for this
// request: the real user is a site admin holding a valid impersonate cookie
// that names them. It is computed from the admin and the cookie alone, so it
// stays true when the target has since been deactivated or deleted and the
// caller is the admin themself. Always false for anonymous and bearer
// requests.
func Impersonating(ctx context.Context) bool {
	state, _ := ctx.Value(sessionKey{}).(sessionState)
	return state.impersonationCookieValid
}

// Middleware authenticates a request to /api/v1 and attaches the caller with
// httpx.WithCaller. Apply it around everything under /api/v1/, inside the
// cross-site check.
//
// An unusable grant is anonymous. When Identity is unavailable and the
// credentials cannot be checked, return a retryable service error.
//
// A request with an Authorization header is a bearer request: its cookies
// are ignored entirely (so it can never impersonate), and a missing, bad or
// under-scoped token is answered here, 401, 403 or 503, never downgraded to
// anonymous. GET and HEAD need haruspex:read; every other method needs
// haruspex:write.
//
// It also sets Cache-Control: no-store, which API.md requires of every
// /api/v1 response and which matters most for the ones that carry
// Set-Cookie.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		if HasAuthorization(r) {
			caller, err := s.bearerCaller(r)
			if err != nil {
				s.writeBearerRefusal(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(httpx.WithCaller(r.Context(), caller)))
			return
		}

		caller, state := s.cookieCaller(w, r)
		if state.needsRenewal {
			w.Header().Set("Haruspex-Session", "renew")
			writeEnvelope(w, http.StatusPreconditionRequired, ops.CodeUnauthorized, "Session renewal required")
			return
		}
		if state.unavailable {
			w.Header().Set("Retry-After", "30")
			writeEnvelope(w, http.StatusServiceUnavailable, ops.CodeUnknown, "Sign-in is temporarily unavailable. Try again shortly.")
			return
		}
		if state.lookupFailed != nil {
			// The token was good and the database could not say whose it
			// is. Carrying on as nobody would show a signed-in reader the
			// signed-out view of whatever they asked for (a private
			// competition "not found"), so this request fails instead.
			httpx.WriteError(w, r, ops.Unknown("Something went wrong").WithCause(state.lookupFailed))
			return
		}
		account := "anonymous"
		if real, ok := caller.RealUser(); ok {
			account = strconv.FormatInt(real.ID, 10) + "/" + strconv.FormatInt(caller.User.ID, 10)
		}
		w.Header().Set("Haruspex-Account", account)
		// An expired session must still be able to discard its local cookies.
		checkAccount := !isLogout(r) || !caller.Anonymous()
		if expected := r.Header.Get("Haruspex-Account"); checkAccount && expected != "" && expected != account {
			w.Header().Set("Haruspex-Session", "changed")
			writeEnvelope(w, http.StatusConflict, ops.CodeUnauthorized, "The signed-in account changed")
			return
		}
		ctx := context.WithValue(r.Context(), sessionKey{}, state)
		// A nil caller is still attached, so the request log sees "nobody".
		next.ServeHTTP(w, r.WithContext(httpx.WithCaller(ctx, caller)))
	})
}

// bearerCaller is the gate for a bearer request to /api/v1, in API.md's
// order: the token, the scope floor, the scope this method needs, the user.
func (s *Service) bearerCaller(r *http.Request) (*ops.Caller, error) {
	claims, err := s.VerifyBearer(r.Context(), r)
	if err != nil {
		return nil, err
	}
	needed := ops.ScopeWrite
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		needed = ops.ScopeRead
	}
	if err := s.RequireScope(claims, needed); err != nil {
		return nil, err
	}
	return s.ResolveBearerRequest(r.Context(), r, claims)
}

// writeBearerRefusal answers a refused bearer request with the usual error
// envelope. The statuses are fixed by the refusal, not by whether there is a
// caller, so httpx.WriteError's 401-or-403 rule is not used.
func (s *Service) writeBearerRefusal(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *BearerError
	if !errors.As(err, &refusal) {
		// A database failure while looking the user up.
		httpx.WriteError(w, r, ops.Unknown("Something went wrong").WithCause(err))
		return
	}
	refusal.WriteHeaders(w)
	code := ops.CodeUnauthorized
	if refusal.Status == http.StatusServiceUnavailable {
		code = ops.CodeUnknown
	}
	writeEnvelope(w, refusal.Status, code, refusal.Message)
}

// writeEnvelope writes {"error":{"code","message"}} with an explicit status.
func writeEnvelope(w http.ResponseWriter, status int, code ops.Code, message string) {
	type body struct {
		Code    ops.Code `json:"code"`
		Message string   `json:"message"`
	}
	httpx.WriteJSON(w, status, struct {
		Error body `json:"error"`
	}{body{Code: code, Message: message}})
}

// cookieCaller resolves the session cookies to a caller, refreshing the
// access token first when it is about to expire. It may set or clear cookies
// on w. A nil caller is anonymous.
//
// The web client defers rotation to a keepalive request that survives a
// cancelled navigation. Older clients can still rotate inline. A fresh
// access JWT never needs to consult Identity or the shared refresh cache.
// Nor does a token cookie identity did not sign: only a request that
// renewalPayer accepts may start a renewal, within the refresher's limits.
func (s *Service) cookieCaller(w http.ResponseWriter, r *http.Request) (*ops.Caller, sessionState) {
	ctx := r.Context()
	token := cookieValue(r, cookieToken)
	refreshToken := cookieValue(r, cookieRefreshToken)
	if token == "" && refreshToken == "" {
		return nil, sessionState{}
	}

	backoff := hasCookie(r, cookieBackoff)
	renew := !backoff && !isLogout(r) && refreshToken != "" && tokenNearExpiry(token, s.now(), refreshBuffer)
	var charge payer
	if renew {
		// A renewal costs database writes and a call to identity, so the
		// request must first show the access token of the session it renews
		// (renewalPayer, DECISIONS.md 81). One that cannot is not asked to
		// renew and goes on as if it had no refresh token.
		charge, renew = s.renewalPayer(ctx, token)
	}
	if renew {
		if r.Header.Get("Haruspex-Session") == "defer-renewal" && !(r.Method == "POST" && r.URL.Path == "/api/v1/session/renew") {
			return nil, sessionState{needsRenewal: true}
		}
		result, ok := s.refresher.refreshAs(ctx, refreshToken, token, charge)
		switch {
		case !ok:
			return nil, sessionState{unavailable: true}
		case result.outcome == refreshSucceeded:
			// Keep the expired JWT as proof of the old pair for a late
			// renewal. ValidateSession still enforces its signed expiry.
			s.setCookie(w, cookieToken, result.tokens.AccessToken, refreshTokenMaxAge)
			if result.tokens.RefreshToken != "" {
				s.setCookie(w, cookieRefreshToken, result.tokens.RefreshToken, refreshTokenMaxAge)
			}
			token = result.tokens.AccessToken
		case result.outcome == refreshRejected:
			slog.InfoContext(ctx, "Refresh token rejected by the IdP, clearing session",
				"operation", "auth.refresh", "error", result.err)
			s.clearCookie(w, cookieToken)
			s.clearCookie(w, cookieRefreshToken)
			s.clearCookie(w, cookieBackoff)
			return nil, sessionState{}
		case result.outcome == refreshRefused:
			// A limit was reached, which says nothing about this session:
			// keep it and back off, as after a failure. The refresher logs
			// refusals, a line a minute, so a flood of them is not a flood
			// of log lines.
			backoff = true
			s.setCookie(w, cookieBackoff, "1", backoffMaxAge)
		default:
			slog.WarnContext(ctx, "Token refresh failed; keeping the session",
				"operation", "auth.refresh", "error", result.err)
			backoff = true
			s.setCookie(w, cookieBackoff, "1", backoffMaxAge)
		}
	}

	claims, err := s.validator.ValidateSession(ctx, token)
	if err != nil {
		if errors.Is(err, ErrKeysUnreachable) {
			slog.ErrorContext(ctx, "Could not validate a session: identity's keys are unreachable", "error", err)
		} else {
			slog.DebugContext(ctx, "Session token refused", "reason", err.Error())
		}
		return nil, sessionState{unavailable: !isLogout(r) && (errors.Is(err, ErrKeysUnreachable) || (backoff && refreshToken != ""))}
	}
	resolved, err := s.ResolveSession(ctx, claims.Subject, cookieValue(r, cookieImpersonate))
	if err != nil {
		if !errors.Is(err, ErrUnknownUser) && !errors.Is(err, ErrDeactivated) {
			slog.ErrorContext(ctx, "Could not resolve a session to a user", "error", err)
			return nil, sessionState{lookupFailed: err}
		}
		return nil, sessionState{}
	}
	s.recordActiveDay(resolved.Real.ID)
	return resolved.Caller, sessionState{impersonationCookieValid: resolved.ImpersonationCookieValid}
}

// isLogout reports whether r is the sign-out request, E54.
func isLogout(r *http.Request) bool {
	return r.Method+" "+r.URL.Path == logoutPattern
}

// tokenNearExpiry reports whether a session token should be refreshed: its
// exp is within buffer of now, or it cannot be read (isTokenNearExpiry).
//
// The payload is decoded WITHOUT verifying anything. That is safe because
// the answer only decides whether to try a refresh; it never decides whether
// the token is accepted.
func tokenNearExpiry(token string, now time.Time, buffer time.Duration) bool {
	exp, ok := unverifiedExp(token)
	if !ok {
		return true
	}
	return exp*1000 < float64(now.UnixMilli()+buffer.Milliseconds())
}

func unverifiedExp(token string) (float64, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0, false
	}
	var claims map[string]json.RawMessage
	if err := json.Unmarshal(payload, &claims); err != nil {
		return 0, false
	}
	return numberClaim(claims["exp"])
}
