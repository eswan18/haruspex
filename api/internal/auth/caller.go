package auth

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// SessionCaller is who a validated session token resolves to.
type SessionCaller struct {
	// Caller is the effective caller: the impersonated user (with
	// Impersonator set) when impersonation is in force, otherwise the real
	// user.
	Caller *ops.Caller
	// Real is the user the token itself belongs to.
	Real ops.User
	// ImpersonationCookieValid is the old getImpersonatingAdmin() != null:
	// the real user is a site admin holding a verified impersonate cookie
	// that names them as the admin. It says nothing about the target, so it
	// can be true while Caller is the admin themself (the target was since
	// deactivated or deleted). GET /me reports it as "impersonating".
	ImpersonationCookieValid bool
}

// ResolveSession turns a validated session token's subject into a caller
// (lib/get-user.ts getUserFromCookies). impersonateCookie is the value of the
// "impersonate" cookie, or "".
//
// It returns ErrUnknownUser when no user has that subject and ErrDeactivated
// when the user is switched off; both are checked on every call, so
// deactivating someone ends their session at their next request.
//
// Impersonation applies only when ALL of these hold; otherwise the cookie is
// ignored without being cleared and the real user is the caller: the real
// user is a site admin; the cookie verifies (see verifyImpersonation); the
// admin id inside it is the real user's; the target exists; the target is
// not deactivated. The target's is_admin is not looked at here, as it was
// not: only starting an impersonation refuses an admin target.
func (s *Service) ResolveSession(ctx context.Context, subject, impersonateCookie string) (SessionCaller, error) {
	real, err := s.users.FindByIDPSubject(ctx, subject)
	if err != nil {
		return SessionCaller{}, fmt.Errorf("resolving session user: %w", err)
	}
	if real == nil {
		return SessionCaller{}, ErrUnknownUser
	}
	if real.Deactivated() {
		slog.WarnContext(ctx, "Deactivated user attempted access via IDP", "userId", real.ID, "idpUserId", subject)
		return SessionCaller{}, ErrDeactivated
	}

	out := SessionCaller{Caller: &ops.Caller{User: *real, View: ops.ViewRLS}, Real: *real}
	if impersonateCookie == "" || !real.IsAdmin {
		return out, nil
	}
	imp, ok := verifyImpersonation(s.cfg.JWTSecret.Reveal(), impersonateCookie, s.now())
	if !ok || imp.AdminID != real.ID {
		return out, nil
	}
	out.ImpersonationCookieValid = true

	target, err := s.users.FindByID(ctx, imp.UserID)
	if err != nil {
		// The original let this throw and the page fail. Falling back to
		// the admin's own account is the same answer the other refusals
		// give, and keeps a database blip from taking the request down.
		slog.ErrorContext(ctx, "Could not load the impersonated user; ignoring the impersonation cookie",
			"error", err, "adminId", real.ID, "impersonatedUserId", imp.UserID)
		return out, nil
	}
	// An admin is never a valid target. Starting an impersonation already
	// refuses one, but the cookie lasts an hour and the target may have been
	// made an admin since; acting as them would then carry their powers and
	// not only their view.
	if target == nil || target.Deactivated() || target.IsAdmin {
		return out, nil
	}
	slog.DebugContext(ctx, "Admin impersonating user", "adminId", real.ID, "impersonatedUserId", target.ID)
	admin := *real
	out.Caller = &ops.Caller{User: *target, Impersonator: &admin, View: ops.ViewRLS}
	return out, nil
}

// ResolveBearer turns a validated bearer token into a caller
// (lib/mcp/auth.ts steps 5 and 6): Bearer set, the token's scopes, the
// member view, and never impersonation. ErrUnknownUser when the subject has
// no account (bearer tokens never create one), ErrDeactivated when it is
// switched off.
func (s *Service) ResolveBearer(ctx context.Context, claims BearerClaims) (*ops.Caller, error) {
	user, err := s.users.FindByIDPSubject(ctx, claims.Subject)
	if err != nil {
		return nil, fmt.Errorf("resolving bearer user: %w", err)
	}
	if user == nil {
		slog.WarnContext(ctx, "MCP caller has no haruspex account", "idpUserId", claims.Subject, "clientId", claims.ClientID)
		return nil, ErrUnknownUser
	}
	if user.Deactivated() {
		slog.WarnContext(ctx, "Deactivated user attempted MCP access", "userId", user.ID, "idpUserId", claims.Subject)
		return nil, ErrDeactivated
	}
	return &ops.Caller{User: *user, View: ops.ViewMember, Bearer: true, Scopes: append([]string(nil), claims.Scopes...)}, nil
}
