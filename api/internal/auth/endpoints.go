package auth

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// userJSON is the VUser of API.md section 3.8: a v_users row. Every member
// is always present; one with no value is null.
type userJSON struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Email         string     `json:"email"`
	IsAdmin       bool       `json:"is_admin"`
	DeactivatedAt *time.Time `json:"deactivated_at"`
	IDPUserID     *string    `json:"idp_user_id"`
	Username      *string    `json:"username"`
	PictureURL    *string    `json:"picture_url"`
	IsTest        bool       `json:"is_test"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func toUserJSON(u ops.User) *userJSON {
	out := &userJSON{
		ID: u.ID, Name: u.Name, Email: u.Email, IsAdmin: u.IsAdmin,
		IDPUserID: u.IDPUserID, Username: u.Username, PictureURL: u.PictureURL, IsTest: u.IsTest,
		// UTC so the offset is always the literal Z (API.md section 1.7).
		CreatedAt: u.CreatedAt.UTC(), UpdatedAt: u.UpdatedAt.UTC(),
	}
	if u.DeactivatedAt != nil {
		t := u.DeactivatedAt.UTC()
		out.DeactivatedAt = &t
	}
	return out
}

// meJSON is the Me of API.md section 3.14.
type meJSON struct {
	User          *userJSON `json:"user"`
	Impersonating bool      `json:"impersonating"`
}

// handleMe is E51, GET /api/v1/me: who am I. Never an error for a missing or
// bad session; an anonymous caller gets {"user":null,"impersonating":false}.
// While impersonating, user is the target.
func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	caller := httpx.CallerFrom(r.Context())
	out := meJSON{Impersonating: Impersonating(r.Context())}
	if !caller.Anonymous() {
		out.User = toUserJSON(caller.User)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// refuseBearer answers 403 for the three session-management endpoints when
// they are called with a bearer token, and reports whether it did.
func refuseBearer(w http.ResponseWriter, r *http.Request) bool {
	if caller := httpx.CallerFrom(r.Context()); caller != nil && caller.Bearer {
		httpx.WriteEnvelope(w, http.StatusForbidden, ops.Unauthorized(msgBrowserSessionOnly))
		return true
	}
	return false
}

type impersonationStart struct {
	UserID *int64 `json:"user_id"`
}

// handleStartImpersonation is E52, POST /api/v1/impersonation
// (startImpersonation). The checks look at the REAL user, ignoring any
// impersonation in force, so an admin already impersonating can switch
// targets directly.
func (s *Service) handleStartImpersonation(w http.ResponseWriter, r *http.Request) {
	if refuseBearer(w, r) {
		return
	}
	ctx := r.Context()
	admin, ok := httpx.CallerFrom(ctx).RealUser()
	if !ok {
		slog.WarnContext(ctx, "Impersonation attempt without authentication")
		httpx.WriteError(w, r, ops.Unauthorized("Not authenticated"))
		return
	}

	if !admin.IsAdmin {
		slog.WarnContext(ctx, "Non-admin attempted impersonation", "userId", admin.ID)
		httpx.WriteError(w, r, ops.Unauthorized("Not authorized"))
		return
	}

	var body impersonationStart
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if body.UserID == nil {
		httpx.WriteError(w, r, ops.Validation("Invalid request body"))
		return
	}
	targetID := *body.UserID

	target, err := s.users.FindByID(ctx, targetID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	switch {
	case target == nil:
		httpx.WriteError(w, r, ops.NotFound("User not found"))
		return
	case target.ID == admin.ID:
		httpx.WriteError(w, r, ops.Validation("Cannot impersonate yourself"))
		return
	case target.IsAdmin:
		slog.WarnContext(ctx, "Attempt to impersonate admin user", "adminId", admin.ID, "targetUserId", targetID)
		httpx.WriteError(w, r, ops.Validation("Cannot impersonate another admin"))
		return
	case target.Deactivated():
		httpx.WriteError(w, r, ops.Validation("User is deactivated"))
		return
	}

	token, err := signImpersonation(s.cfg.JWTSecret.Reveal(), targetID, admin.ID, s.now())
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	s.setCookie(w, cookieImpersonate, token, impersonateMaxAge)
	slog.InfoContext(ctx, "Admin started impersonation",
		"adminId", admin.ID, "adminName", admin.Name, "targetUserId", targetID, "targetName", target.Name)
	w.WriteHeader(http.StatusNoContent)
}

// handleStopImpersonation is E53, DELETE /api/v1/impersonation
// (stopImpersonation). It deletes the cookie for anyone who asks, signed in
// or not: there is nothing to protect in letting someone drop their own
// cookie.
func (s *Service) handleStopImpersonation(w http.ResponseWriter, r *http.Request) {
	if refuseBearer(w, r) {
		return
	}
	s.clearCookie(w, cookieImpersonate)
	slog.InfoContext(r.Context(), "Impersonation stopped")
	w.WriteHeader(http.StatusNoContent)
}

// handleLogout is E54, POST /api/v1/logout (lib/auth/logout.ts). It expires
// every cookie that carries the session in this browser: token,
// refresh_token, impersonate and refresh_backoff. The old app cleared only
// token, and the refresh token it left behind was not inert: a request with
// any unreadable token cookie counts as near expiry and spends the refresh
// token, which could sign the previous reader back in (DECISIONS.md, 36). The
// impersonate cookie went the same way, so an admin who signed out and back
// in within the hour was still impersonating.
//
// The middleware never refreshes on this request (isLogout).
//
// identity's own session is untouched, so "Continue" on the login page can
// still sign straight back in while that session lives.
func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if refuseBearer(w, r) {
		return
	}
	for _, name := range []string{cookieToken, cookieRefreshToken, cookieImpersonate, cookieBackoff} {
		s.clearCookie(w, name)
	}
	w.WriteHeader(http.StatusNoContent)
}

// appConfigJSON is the AppConfig of API.md section 3.14.
type appConfigJSON struct {
	Environment  string  `json:"environment"`
	IDPPublicURL *string `json:"idp_public_url"`
	MCPURL       *string `json:"mcp_url"`
}

// handleConfig is E55, GET /api/v1/config: the three values pages used to
// read from the environment while rendering on the server. Nothing here is
// secret.
func (s *Service) handleConfig(w http.ResponseWriter, r *http.Request) {
	out := appConfigJSON{Environment: s.cfg.Env}
	if out.Environment == "" {
		out.Environment = "local"
	}
	if s.cfg.IDPPublicURL != "" {
		v := s.cfg.IDPPublicURL
		out.IDPPublicURL = &v
	}
	// The old helpLinks(): the MCP resource as configured, else this site's
	// own /mcp, else nothing.
	if resource := jsTrim(s.cfg.MCPResourceURL); resource != "" {
		out.MCPURL = &resource
	} else if base := jsTrim(s.cfg.AppBaseURL); base != "" {
		v := strings.TrimRight(base, "/") + "/mcp"
		out.MCPURL = &v
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
