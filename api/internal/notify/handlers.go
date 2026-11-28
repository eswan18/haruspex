package notify

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

// Handlers are the two HTTP endpoints an unsubscribe link leads to.
//
// They cannot use httpx (which imports ops, which imports this package), so
// the JSON error envelope of the preview is written here in the same shape.
type Handlers struct {
	Signer Signer
	Prefs  *Preferences
	// BaseURL is APP_BASE_URL, where the page's 303 sends the browser. When
	// empty the request's own origin is used.
	BaseURL string
	Log     *slog.Logger
}

// NewHandlers returns the handlers. log may be nil.
func NewHandlers(signer Signer, prefs *Preferences, baseURL string, log *slog.Logger) *Handlers {
	if log == nil {
		log = slog.Default()
	}
	return &Handlers{Signer: signer, Prefs: prefs, BaseURL: baseURL, Log: log}
}

// Register mounts both handlers: `POST /api/unsubscribe` (note: not under
// /api/v1, and public: the signed token in the URL is the credential, so no
// session, cookie or cross-site check applies) and
// `GET /api/v1/unsubscribe-preview` (E56, public, never writes). The
// coordinator must make sure the /api/v1 authentication middleware lets E56
// through without a session.
func (h *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/unsubscribe", h.Unsubscribe)
	mux.HandleFunc("GET /api/v1/unsubscribe-preview", h.UnsubscribePreview)
}

const (
	textPlain          = "text/plain; charset=utf-8"
	msgInvalidLink     = "This unsubscribe link is not valid."
	msgUnsubscribeFail = "Something went wrong. Please try again."
)

func writeText(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", textPlain)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// Unsubscribe is POST /api/unsubscribe: it ACTS on an unsubscribe link.
//
// POST only, and that is the point: link scanners, prefetchers and some mail
// clients fetch every URL in a message, so a GET that changed a setting would
// unsubscribe readers who never clicked. The GET lives at /unsubscribe in the
// frontend and only asks.
//
// Two callers arrive here. A mail client's one-click unsubscribe (RFC 8058)
// POSTs the fixed body `List-Unsubscribe=One-Click` and wants a bare 200. The
// page's plain HTML form POSTs `enabled` and an Accept header naming
// text/html, and wants to be sent back to a page that says what happened.
//
// Responses, all plain text except the redirect:
//
//   - 400 "This unsubscribe link is not valid." for a missing or invalid
//     token, or one for mail that cannot be turned off. Only the token's
//     length is logged.
//   - 500 "Something went wrong. Please try again." when the write fails (a
//     mail client retries a 500; it must not be told the unsubscribe stuck),
//     or when no JWT secret is configured.
//   - 303, Accept contains text/html: to
//     `<APP_BASE_URL or origin>/unsubscribe?t=<encodeURIComponent(token)>&done=on|off`.
//     303 so the browser follows with GET, not by repeating the POST.
//   - 200 otherwise: "Unsubscribed. You will not get these again." or "Turned
//     back on."
//
// The desired state `enabled` is: if the query has `enabled`, it is
// `enabled == "true"` (and the query wins over the body, Q11); otherwise the
// form body's `enabled == "true"`; no body or not a form is false. So RFC
// 8058's body means off. There is no check that the user still exists or is
// active.
func (h *Handlers) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	token := r.URL.Query().Get("t")

	claims, err := h.Signer.Verify(token)
	if err != nil {
		if errors.Is(err, ErrNoSecret) {
			h.Log.ErrorContext(ctx, "Failed to check an unsubscribe token", "error", err)
			writeText(w, http.StatusInternalServerError, msgUnsubscribeFail)
			return
		}
		// Never the token itself: it is a credential, and logs travel.
		h.Log.WarnContext(ctx, "Rejected an unsubscribe token", "tokenLength", len(token))
		writeText(w, http.StatusBadRequest, msgInvalidLink)
		return
	}

	enabled := readEnabled(w, r)

	if err := h.Prefs.Set(ctx, claims.UserID, claims.Type, enabled); err != nil {
		h.Log.ErrorContext(ctx, "Failed to act on an unsubscribe link", "error", err,
			"userId", claims.UserID, "type", string(claims.Type), "enabled", enabled)
		writeText(w, http.StatusInternalServerError, msgUnsubscribeFail)
		return
	}
	h.Log.InfoContext(ctx, "Notification preference set from an unsubscribe link",
		"userId", claims.UserID, "type", string(claims.Type), "enabled", enabled)

	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		done := "off"
		if enabled {
			done = "on"
		}
		w.Header().Set("Location", h.origin(r)+"/unsubscribe?t="+EncodeURIComponent(token)+"&done="+done)
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	if enabled {
		writeText(w, http.StatusOK, "Turned back on.")
		return
	}
	writeText(w, http.StatusOK, "Unsubscribed. You will not get these again.")
}

// origin is where the 303 points: APP_BASE_URL when set, else the request's.
func (h *Handlers) origin(r *http.Request) string {
	if h.BaseURL != "" {
		return h.BaseURL
	}
	scheme := "http"
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	} else if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// readEnabled is the desired state, defaulting to off: a one-click
// unsubscribe says nothing but `List-Unsubscribe=One-Click`, so the request
// itself is the whole intent. Only the page's undo asks for true.
func readEnabled(w http.ResponseWriter, r *http.Request) bool {
	if q := r.URL.Query(); q.Has("enabled") {
		return q.Get("enabled") == "true"
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	// PostFormValue reads urlencoded and multipart bodies only and ignores
	// errors: anything else (no body, JSON, text) is false, an unsubscribe.
	return r.PostFormValue("enabled") == "true"
}

type previewResponse struct {
	Type Type `json:"type"`
}

type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeEnvelope(w http.ResponseWriter, status int, code, message string) {
	var e errorEnvelope
	e.Error.Code, e.Error.Message = code, message
	body, _ := json.Marshal(e)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// UnsubscribePreview is E56, GET /api/v1/unsubscribe-preview?t=<token>: what
// does this link do? It is the check the old /unsubscribe page made while
// rendering, and like it NEVER writes (the page must not act on GET: mail
// scanners follow links). No session is read.
//
// 200 {"type": "<optional notification type>"} when the token verifies and
// its type is optional. 400 VALIDATION_ERROR "This unsubscribe link is not
// valid." when `t` is missing, malformed, wrongly signed, or for mail that
// cannot be turned off. 500 UNKNOWN_ERROR "Something went wrong" when no JWT
// secret is configured.
func (h *Handlers) UnsubscribePreview(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("t")
	claims, err := h.Signer.Verify(token)
	if err != nil {
		if errors.Is(err, ErrNoSecret) {
			h.Log.ErrorContext(r.Context(), "Failed to check an unsubscribe token", "error", err)
			writeEnvelope(w, http.StatusInternalServerError, "UNKNOWN_ERROR", "Something went wrong")
			return
		}
		writeEnvelope(w, http.StatusBadRequest, "VALIDATION_ERROR", msgInvalidLink)
		return
	}
	body, _ := json.Marshal(previewResponse{Type: claims.Type})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(body, '\n'))
}
