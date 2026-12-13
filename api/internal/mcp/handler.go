package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// Path is where the MCP server is served.
const Path = "/mcp"

// maxRequestBodyBytes bounds a POST body: 4 MiB, the old SDK's limit and the
// Go SDK's default. Larger bodies are answered 413 by the SDK.
const maxRequestBodyBytes = 4 << 20

// maxBatchMessages bounds a JSON-RPC batch. The SDK serves batches to
// clients of 2025-03-26 and earlier (later versions have none) and sets no
// limit of its own, so only the body size bounded one: tens of thousands of
// tool calls, each running its operations. 50 is far more than any client
// batches. A longer batch is refused before the SDK sees it
// (batchTooLong); the server also counts the tool calls it dispatches
// (callBudget), in case this parser and the SDK's ever disagree on a body.
const maxBatchMessages = 50

// Operations is the part of *ops.Service the tools call, as an interface so
// the package states exactly what it depends on. *ops.Service satisfies it.
type Operations interface {
	ListCompetitions(ctx context.Context, caller *ops.Caller) ([]ops.CompetitionWithRole, error)
	ListCategories(ctx context.Context, caller *ops.Caller) ([]ops.Category, error)
	ListProps(ctx context.Context, caller *ops.Caller, competitionIDs, userIDs []ops.NullableID) ([]ops.VProp, error)
	GetProp(ctx context.Context, caller *ops.Caller, propID int64) (*ops.PropWithOptions, error)
	// ListForecasts reads the caller's own forecast on a prop for get_prop's
	// your_forecast, which ops.GetProp does not return.
	ListForecasts(ctx context.Context, caller *ops.Caller, filter ops.ForecastFilter) ([]ops.VForecast, error)
	CreateProp(ctx context.Context, caller *ops.Caller, in ops.PropCreate) (*ops.PropCreated, error)
	ResolveProp(ctx context.Context, caller *ops.Caller, propID int64, in ops.ResolveRequest) error
}

var _ Operations = (*ops.Service)(nil)

// Options configures the MCP server.
type Options struct {
	// Config supplies MCP_RESOURCE_URL and IDP_PUBLIC_URL for the metadata
	// document. The gate reads the same two through Auth.
	Config config.Config
	// Ops runs the operations. Required.
	Ops Operations
	// Auth is the bearer gate. Required.
	Auth *auth.Service
	// Suggestions lists suggested props for list_suggested_props: in the
	// server, SuggestionsFrom(the ops service). While it is nil the
	// admin-only tool is offered to nobody.
	Suggestions SuggestionLister
	// Now is the clock prop and competition statuses are judged against.
	// Defaults to time.Now.
	Now func() time.Time
	// Log defaults to slog.Default().
	Log *slog.Logger
}

// Register serves /mcp and its protected-resource metadata on mux.
//
// Both paths are registered without a method so that every method reaches
// this package and is answered as the old routes answered it, rather than
// with the mux's own 405.
func Register(mux *http.ServeMux, o Options) {
	h := New(o)
	mux.Handle(Path, h)
	mux.Handle(MetadataPath, Metadata(o.Config))
}

// Handler serves /mcp: the bearer gate, then the MCP SDK, with a server
// built for each request for the caller the gate verified.
type Handler struct {
	ops         Operations
	auth        *auth.Service
	suggestions SuggestionLister
	now         func() time.Time
	log         *slog.Logger
	// legacy serves 2025-era requests and modern 2026-07-28 ones; they
	// differ only in how a reply is framed (see New).
	legacy, modern *mcpsdk.StreamableHTTPHandler
}

// New builds the /mcp handler. It makes no network or database call.
func New(o Options) *Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	h := &Handler{ops: o.Ops, auth: o.Auth, suggestions: o.Suggestions, now: o.Now, log: o.Log}
	options := func(jsonResponse bool) *mcpsdk.StreamableHTTPOptions {
		return &mcpsdk.StreamableHTTPOptions{
			// No sessions: no Mcp-Session-Id is issued or read, and every
			// POST is served on its own, as the old route served it.
			Stateless:    true,
			JSONResponse: jsonResponse,
			// The SDK refuses a request that arrives on a loopback address
			// with another Host (DNS-rebinding protection for
			// unauthenticated local servers). The old route had no such
			// check, and every request here has already passed the gate.
			DisableLocalhostProtection: true,
			MaxRequestBodyBytes:        maxRequestBodyBytes,
			Logger:                     quietLogger(o.Log),
		}
	}
	// The old SDK answered a 2025-era POST with an event stream and a
	// 2026-07-28 one with plain JSON. The Go SDK frames both one way or the
	// other, so each era gets its own handler.
	h.legacy = mcpsdk.NewStreamableHTTPHandler(h.serverFor, options(false))
	h.modern = mcpsdk.NewStreamableHTTPHandler(h.serverFor, options(true))
	return h
}

// modernProtocol is the first protocol revision with per-request
// envelopes. The SDK decides a request's era from the MCP-Protocol-Version
// header in the same way, by comparing the date strings.
const modernProtocol = "2026-07-28"

// sdkFor picks the handler for the request's protocol era.
func (h *Handler) sdkFor(r *http.Request) *mcpsdk.StreamableHTTPHandler {
	if r.Header.Get("MCP-Protocol-Version") >= modernProtocol {
		return h.modern
	}
	return h.legacy
}

// requestKey carries a request's verified caller from ServeHTTP to
// serverFor, which the SDK calls (more than once) with the request.
type requestKey struct{}

type requestState struct {
	caller *ops.Caller
	claims auth.BearerClaims
	once   sync.Once
	server *mcpsdk.Server
}

// serverFor is the SDK's getServer: the request's server, built on first
// use. A request that did not come through ServeHTTP gets nil, which the
// SDK answers 400.
func (h *Handler) serverFor(r *http.Request) *mcpsdk.Server {
	st, _ := r.Context().Value(requestKey{}).(*requestState)
	if st == nil {
		return nil
	}
	st.once.Do(func() { st.server = h.buildServer(st.caller, st.claims) })
	return st.server
}

// mcpAllow is what the old route's automatic OPTIONS answer listed: the
// three methods it exported, HEAD (served as GET) and OPTIONS.
const mcpAllow = "DELETE, GET, HEAD, OPTIONS, POST"

// ServeHTTP answers every request to /mcp.
//
// POST, GET and DELETE pass the gate first, so all three answer 401 without
// a token, as the old route did; HEAD is served as GET. OPTIONS is answered
// without the gate, and any other method is a bare 405, which is what the
// old framework did for methods the route did not export.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost, http.MethodGet, http.MethodDelete, http.MethodHead:
	case http.MethodOptions:
		w.Header().Set("Allow", mcpAllow)
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	caller, claims, err := h.auth.AuthenticateBearer(r.Context(), r)
	if err != nil {
		h.refuse(w, r, err)
		return
	}

	// For the request log, which sits outside this handler.
	r = r.WithContext(httpx.WithCaller(r.Context(), caller))

	if r.Method != http.MethodPost {
		// Stateless serving has no stream to open and no session to end:
		// the old SDK's answer, word for word.
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, object{
			{"jsonrpc", "2.0"},
			{"error", object{{"code", -32000}, {"message", "Method not allowed."}}},
			{"id", nil},
		})
		return
	}

	// An unreadable or oversized body is not looked at here: the SDK reads
	// it again from what was kept and answers it (413 for the size).
	if body, err := readBody(r); err == nil {
		if batchTooLong(body) {
			http.Error(w, fmt.Sprintf("JSON-RPC batch over the limit of %d messages", maxBatchMessages), http.StatusBadRequest)
			return
		}
		// The 403 scope challenge, for the calls it can read with
		// certainty. A body it cannot read so is passed on to the SDK
		// unchallenged; that is safe because the challenge is not the
		// authority: each tool refuses a token without its scope where it
		// runs (tools.handler), whatever the SDK made of the body.
		if refusal := h.scopeChallenge(caller, claims, body); refusal != nil {
			h.refuse(w, r, refusal)
			return
		}
	}
	st := &requestState{caller: caller, claims: claims}
	h.sdkFor(r).ServeHTTP(&streamHeaders{ResponseWriter: w}, r.WithContext(context.WithValue(r.Context(), requestKey{}, st)))
}

// streamHeaders adds X-Accel-Buffering: no to an event-stream reply, as the
// old SDK did, so a buffering proxy (nginx) passes events straight through.
type streamHeaders struct {
	http.ResponseWriter
	wrote bool
}

func (s *streamHeaders) WriteHeader(status int) {
	if !s.wrote {
		s.wrote = true
		if s.Header().Get("Content-Type") == "text/event-stream" {
			s.Header().Set("X-Accel-Buffering", "no")
		}
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *streamHeaders) Write(b []byte) (int, error) {
	if !s.wrote {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

// Flush passes through, so events are not held back. The controller finds
// the connection behind any wrapper that has Unwrap; asking the next writer
// alone for an http.Flusher once made this quietly do nothing.
func (s *streamHeaders) Flush() {
	if !s.wrote {
		s.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(s.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the real writer.
func (s *streamHeaders) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// readBody reads up to the body limit and puts what it read back on the
// request for the SDK. An error means the body could not be read within the
// limit; the request still has every byte that was read, followed by the
// rest, so the SDK can answer it.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	read, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(read), r.Body), r.Body}
	if err != nil {
		return nil, err
	}
	if len(read) > maxRequestBodyBytes {
		return nil, errBodyTooLarge
	}
	return read, nil
}

var errBodyTooLarge = errors.New("mcp: request body over the limit")

// batchTooLong reports whether body is a JSON-RPC batch of more than
// maxBatchMessages messages. Like the SDK it looks only at the first JSON
// value, so data after the array does not hide one. It stops counting at
// the first message over the limit.
func batchTooLong(body []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return false
	}
	for n := 1; dec.More(); n++ {
		if n > maxBatchMessages {
			return true
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return false
		}
	}
	return false
}

// refuse answers a request the gate turned away. A *auth.BearerError
// carries the status and headers; the body is the old gate's
// {"error", "error_description"}, without "error" for a request that had no
// token at all. Anything else (the user lookup failing) is the old route's
// unhandled exception: a bare 500.
func (h *Handler) refuse(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *auth.BearerError
	if !errors.As(err, &refusal) {
		h.log.ErrorContext(r.Context(), "MCP request failed", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	refusal.WriteHeaders(w)
	body := object{}
	if refusal.OAuthError != "" {
		body = append(body, member{"error", refusal.OAuthError})
	}
	body = append(body, member{"error_description", refusal.Message})
	writeJSON(w, refusal.Status, body)
}

// writeJSON writes v as the old Response.json did: Content-Type
// application/json, no HTML escaping, no trailing newline.
func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := marshalJS(v)
	if err != nil {
		// Only this package's own fixed shapes come here.
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

// quietLogger is the logger handed to the SDK: errors only. None of the
// SDK's lines carry headers or bodies.
func quietLogger(log *slog.Logger) *slog.Logger {
	return slog.New(minLevel{log.Handler(), slog.LevelError})
}

// minLevel drops records below a level. The SDK logs every stateless
// request's session coming and going at Info, which here is every request.
type minLevel struct {
	slog.Handler
	min slog.Level
}

func (m minLevel) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= m.min && m.Handler.Enabled(ctx, l)
}

func (m minLevel) WithAttrs(attrs []slog.Attr) slog.Handler {
	return minLevel{m.Handler.WithAttrs(attrs), m.min}
}

func (m minLevel) WithGroup(name string) slog.Handler {
	return minLevel{m.Handler.WithGroup(name), m.min}
}
