package auth

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"
)

// renewalPayer decides whether a request that carries a refresh_token cookie
// may start a renewal, and who the exchange is charged to (DECISIONS.md, 81).
// token is the request's token cookie, possibly empty. It makes no database
// call and no call to identity beyond the cached key set.
//
//   - A token identity signed for this app, expired or not: yes, charged to
//     its subject. The two cookies are written together and live as long as
//     each other, so a real session always has one.
//   - No token cookie at all: only until lonePairsAcceptedUntil, and from the
//     shared unverified allowance. Browsers last served before pull request
//     #347 hold a refresh token alone.
//   - identity's keys unreachable, so the token cannot be checked: yes, from
//     the unverified allowance, as before this check existed; an outage at
//     identity must not sign everyone out.
//   - Anything else (not a JWT, a forged or unsigned one, another app's
//     token, an unknown key id): no. The request goes on without renewing,
//     and the token is then judged as it is.
func (s *Service) renewalPayer(ctx context.Context, token string) (payer, bool) {
	if token == "" {
		if s.now().Before(s.refresher.loneUntil) {
			return unverifiedPayer, true
		}
		return payer{}, false
	}
	subject, err := s.validator.renewalSubject(ctx, token)
	switch {
	case err == nil:
		return verifiedPayer(subject), true
	case errors.Is(err, ErrKeysUnreachable):
		return unverifiedPayer, true
	default:
		slog.DebugContext(ctx, "Not renewing: the token cookie is not a session token from identity", "reason", err.Error())
		return payer{}, false
	}
}

// renewalSubject checks that token is a session token identity signed for
// this app, as ValidateSession does, except that it may have expired: the
// expired access token is what proves a renewal belongs to a real session.
// It must have expired no longer ago than the cookies live, since a browser
// cannot hold a refresh token older than the token cookie written with it.
// Returns the subject.
//
// Errors: ErrInvalidToken, ErrKeysUnreachable, ErrAudienceNotConfigured.
func (v *Validator) renewalSubject(ctx context.Context, token string) (string, error) {
	if v.sessionAudience == "" {
		return "", ErrAudienceNotConfigured
	}
	tok, err := v.verify(ctx, token)
	if err != nil {
		return "", err
	}
	iss := stringClaim(tok.claims, "iss")
	if iss == nil || *iss != v.issuer {
		return "", invalid("issuer is not identity")
	}
	exp, ok := numberClaim(tok.claims["exp"])
	if !ok {
		return "", invalid("exp is missing or not a number")
	}
	if exp <= float64(v.now().Add(-refreshTokenMaxAge*time.Second).Unix()) {
		return "", invalid("expired longer ago than a session lasts")
	}
	audiences := audienceClaim(tok.claims)
	if !slices.Contains(audiences, v.sessionAudience) {
		return "", invalid("audience is not this app")
	}
	if v.bearerResource != "" && slices.Contains(audiences, v.bearerResource) {
		return "", invalid("MCP access tokens are not valid web session tokens")
	}
	sub := stringClaim(tok.claims, "sub")
	if sub == nil || *sub == "" {
		return "", invalid("sub is missing")
	}
	return *sub, nil
}
