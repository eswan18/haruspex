package mcp

import (
	"net/http"
	"strings"

	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// MetadataPath is where the RFC 9728 protected-resource metadata for /mcp
// is served.
const MetadataPath = "/.well-known/oauth-protected-resource/mcp"

// metadataAllow is what the old route's automatic OPTIONS answer listed: GET,
// HEAD (served as GET) and OPTIONS.
const metadataAllow = "GET, HEAD, OPTIONS"

// Metadata serves the protected-resource metadata: where an MCP client
// learns that identity issues the tokens /mcp accepts.
//
// It is built by hand, as the old route was, so that resource and issuer go
// out exactly as configured (trimmed, nothing else): the token's aud and iss
// are compared with them as strings, and normalising either, a trailing
// slash for instance, would break sign-in. With MCP_RESOURCE_URL or
// IDP_PUBLIC_URL unset it is 404 {"error":"not_found"}.
func Metadata(cfg config.Config) http.Handler {
	// Trimmed as the gate trims them, so the document exists exactly when
	// the gate is configured.
	resource := strings.TrimSpace(cfg.MCPResourceURL)
	issuer := strings.TrimSpace(cfg.IDPPublicURL)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		case http.MethodOptions:
			w.Header().Set("Allow", metadataAllow)
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if resource == "" || issuer == "" {
			writeJSON(w, http.StatusNotFound, object{{"error", "not_found"}})
			return
		}
		writeJSON(w, http.StatusOK, object{
			{"resource", resource},
			{"authorization_servers", []string{issuer}},
			{"scopes_supported", []string{ops.ScopeRead, ops.ScopeWrite}},
			{"bearer_methods_supported", []string{"header"}},
			{"resource_name", "Haruspex"},
		})
	})
}
