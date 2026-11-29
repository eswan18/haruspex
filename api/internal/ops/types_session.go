package ops

func init() {
	registerTypes("3.14 Session and shell", Me{}, ImpersonationStart{}, AppConfig{}, UnsubscribePreview{})
}

// The session and shell endpoints (E51, E52, E55, E56) are served by auth
// and notify, which write their own unexported structs (auth's meJSON,
// impersonationStart and appConfigJSON; notify's previewResponse). These are
// mirrors of them, registered so the type generator covers every contract
// type; no handler encodes them. api's session_types_test.go calls the real
// handlers and checks their JSON member names equal these, so the two cannot
// drift apart unnoticed.

// Me is E51's result: the caller (impersonation applied), or null when
// anonymous, and whether the real user is a site admin holding a valid
// impersonation cookie (always false for anonymous and bearer callers).
type Me struct {
	User          *VUser `json:"user"`
	Impersonating bool   `json:"impersonating"`
}

// ImpersonationStart is E52's body: the user to view as.
type ImpersonationStart struct {
	UserID int64 `json:"user_id"`
}

// AppConfig is E55's result: the values pages used to read from the
// environment while rendering on the server.
type AppConfig struct {
	// Environment is ENV, "local" when unset.
	Environment string `json:"environment"`
	// IDPPublicURL is IDP_PUBLIC_URL; the account page links to it.
	IDPPublicURL *string `json:"idp_public_url"`
	// MCPURL is MCP_RESOURCE_URL, else {APP_BASE_URL}/mcp, else null.
	MCPURL *string `json:"mcp_url"`
}

// UnsubscribePreview is E56's result: the notification type a valid
// unsubscribe link turns off.
type UnsubscribePreview struct {
	Type OptionalNotificationType `json:"type"`
}
