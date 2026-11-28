package mcp

import (
	"net/http/httptest"
	"testing"

	"github.com/eswan18/haruspex/api/internal/config"
)

// GET /.well-known/oauth-protected-resource/mcp
// (app/.well-known/oauth-protected-resource/mcp/route.test.ts).
func TestProtectedResourceMetadata(t *testing.T) {
	get := func(cfg config.Config, method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		Metadata(cfg).ServeHTTP(rec, httptest.NewRequest(method, MetadataPath, nil))
		return rec
	}
	prod := config.Config{MCPResourceURL: "https://haruspex.fyi/mcp", IDPPublicURL: "https://identity.ethanswan.com"}

	t.Run("describes the MCP resource, naming identity as its authorization server", func(t *testing.T) {
		wantResponse(t, get(prod, "GET"), 200,
			`{"resource":"https://haruspex.fyi/mcp","authorization_servers":["https://identity.ethanswan.com"],"scopes_supported":["haruspex:read","haruspex:write"],"bearer_methods_supported":["header"],"resource_name":"Haruspex"}`,
			"Content-Type", "application/json")
	})
	t.Run("keeps the issuer exactly as configured, with no trailing slash", func(t *testing.T) {
		wantResponse(t, get(config.Config{MCPResourceURL: "http://localhost:3000/mcp", IDPPublicURL: "http://localhost:8080"}, "GET"), 200,
			`{"resource":"http://localhost:3000/mcp","authorization_servers":["http://localhost:8080"],"scopes_supported":["haruspex:read","haruspex:write"],"bearer_methods_supported":["header"],"resource_name":"Haruspex"}`)
	})
	t.Run("and a trailing slash, when configured, stays", func(t *testing.T) {
		rec := get(config.Config{MCPResourceURL: "https://haruspex.fyi/mcp/", IDPPublicURL: "https://identity.ethanswan.com/"}, "GET")
		wantResponse(t, rec, 200,
			`{"resource":"https://haruspex.fyi/mcp/","authorization_servers":["https://identity.ethanswan.com/"],"scopes_supported":["haruspex:read","haruspex:write"],"bearer_methods_supported":["header"],"resource_name":"Haruspex"}`)
	})
	t.Run("values are trimmed, as the old config trimmed them", func(t *testing.T) {
		rec := get(config.Config{MCPResourceURL: "  https://haruspex.fyi/mcp\n", IDPPublicURL: " https://identity.ethanswan.com "}, "GET")
		wantResponse(t, rec, 200,
			`{"resource":"https://haruspex.fyi/mcp","authorization_servers":["https://identity.ethanswan.com"],"scopes_supported":["haruspex:read","haruspex:write"],"bearer_methods_supported":["header"],"resource_name":"Haruspex"}`)
	})
	t.Run("a URL with & is not HTML-escaped", func(t *testing.T) {
		rec := get(config.Config{MCPResourceURL: "https://haruspex.fyi/mcp?a=1&b=2", IDPPublicURL: "https://identity.ethanswan.com"}, "GET")
		wantResponse(t, rec, 200,
			`{"resource":"https://haruspex.fyi/mcp?a=1&b=2","authorization_servers":["https://identity.ethanswan.com"],"scopes_supported":["haruspex:read","haruspex:write"],"bearer_methods_supported":["header"],"resource_name":"Haruspex"}`)
	})
	for name, cfg := range map[string]config.Config{
		"MCP_RESOURCE_URL unset": {IDPPublicURL: "https://identity.ethanswan.com"},
		"IDP_PUBLIC_URL unset":   {MCPResourceURL: "https://haruspex.fyi/mcp"},
		"blank values":           {MCPResourceURL: " ", IDPPublicURL: "https://identity.ethanswan.com"},
	} {
		t.Run("is 404 when MCP is not configured: "+name, func(t *testing.T) {
			wantResponse(t, get(cfg, "GET"), 404, `{"error":"not_found"}`, "Content-Type", "application/json")
		})
	}
	t.Run("HEAD is GET without a body", func(t *testing.T) {
		rec := get(prod, "HEAD")
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("HEAD: %d %q", rec.Code, rec.Header().Get("Content-Type"))
		}
	})
	t.Run("OPTIONS is 204 with Allow", func(t *testing.T) {
		wantResponse(t, get(prod, "OPTIONS"), 204, "", "Allow", "GET, HEAD, OPTIONS")
	})
	t.Run("any other method is a bare 405", func(t *testing.T) {
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			wantResponse(t, get(prod, method), 405, "", "Allow", "", "Content-Type", "")
		}
	})
	t.Run("it is served by Register, needing no token", func(t *testing.T) {
		w := newWorld(t, worldOpts{})
		rec := w.do("GET", MetadataPath, "", "")
		wantResponse(t, rec, 200,
			`{"resource":"https://haruspex.test/mcp","authorization_servers":["https://identity.test"],"scopes_supported":["haruspex:read","haruspex:write"],"bearer_methods_supported":["header"],"resource_name":"Haruspex"}`)
		// The gate's challenges point here.
		if got := w.auth.ResourceMetadataURL(); got != "https://haruspex.test"+MetadataPath {
			t.Errorf("ResourceMetadataURL = %q", got)
		}
	})
}
