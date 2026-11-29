//go:build deps

// Package deps exists only to keep `go mod tidy` from dropping dependencies
// that packages not yet written (auth, mcp, notify, observability) will
// import. It is never compiled into anything: the build tag is never set.
// Delete an import here once a real package imports the module; delete the
// file when the list is empty.
package deps

import (
	_ "cloud.google.com/go/pubsub/v2"
	_ "github.com/coreos/go-oidc/v3/oidc"
	_ "github.com/getsentry/sentry-go"
	_ "github.com/go-jose/go-jose/v4"
	_ "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "golang.org/x/oauth2"
)
