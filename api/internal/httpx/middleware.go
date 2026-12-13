package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// Middleware wraps a handler.
type Middleware func(http.Handler) http.Handler

// Chain applies middlewares so the first listed is the outermost.
func Chain(h http.Handler, middlewares ...Middleware) http.Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		h = middlewares[i](h)
	}
	return h
}

// RequestIDHeader carries the request id in both directions.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestID returns the id WithRequestID gave this request, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// WithRequestID gives every request an id, echoes it in the response, and
// puts it in the context for log lines. An id sent by the client or a proxy
// is kept when it is short and plain, so a trace can span services; anything
// else is replaced, because the value ends up in logs.
func WithRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(RequestIDHeader)
		if !plainID(id) {
			id = newRequestID()
		}
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

func plainID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

func newRequestID() string {
	b := make([]byte, 16)
	// crypto/rand.Read does not fail on supported platforms; an all-zero id
	// would still be a usable, if unhelpful, id.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// statusWriter remembers what was written so the logger and the recoverer
// can see it.
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Flush sends what has been written so far, which the MCP server's event
// streams rely on. Like a first Write it commits the response to 200, and
// that has to be remembered here: going round this writer (through Unwrap)
// would leave Recover thinking it may still write an error.
func (w *statusWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the underlying writer, for its
// deadlines for example.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func wrapWriter(w http.ResponseWriter) *statusWriter {
	if sw, ok := w.(*statusWriter); ok {
		return sw
	}
	return &statusWriter{ResponseWriter: w}
}

// Recover turns a panic in a handler into a logged 500 with the usual
// envelope, so one bad request cannot take the process down or leak a stack
// to the client. http.ErrAbortHandler is passed through: it is how a handler
// deliberately aborts a response.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := wrapWriter(w)
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			slog.ErrorContext(r.Context(), "Panic in request handler",
				"error", fmt.Sprint(rec), "stack", string(debug.Stack()),
				"method", r.Method, "path", r.URL.Path, "requestId", RequestID(r.Context()))
			// If the handler already started the response there is nothing
			// honest left to send.
			if sw.status == 0 {
				WriteEnvelope(sw, http.StatusInternalServerError, ops.Unknown(msgUnexpected))
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// WithDeadline gives each request's context a deadline of d from when the
// handler starts, so everything the request does through its context ends
// by then: pgx cancels a query whose context ends, which bounds the bare-pool
// queries that have no transaction to carry a statement_timeout, and a
// waiting pool acquire gives up too. It does not write a response or cut
// the connection: the handler sees its calls fail and answers as it would
// any other failure (a database error is the operation's usual 500). Work a
// handler deliberately detaches from the request (context.WithoutCancel, or
// context.Background as the session refresh does) is not affected.
func WithDeadline(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// healthPath is logged at debug: the probes hit it every few seconds.
const healthPath = "/api/health"

// LogRequests writes one line per request when it finishes: method, path,
// status, duration in milliseconds, request id, and who made it when that is
// known. userId is the user the request acted as; realUserId is there only
// while a site admin is impersonating them, and is the admin. Both are bare
// ids: names and email addresses stay out of the log. The query string is
// left out too, because it can carry tokens (unsubscribe links, OAuth
// codes). Server errors log at error, everything else at info.
func LogRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := wrapWriter(w)
		// The authentication middleware runs inside this one and attaches
		// the caller to a derived request, which this frame cannot see.
		// WithCaller reports back through this holder.
		holder := &callerHolder{}
		r = r.WithContext(context.WithValue(r.Context(), callerHolderKey{}, holder))

		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			attrs := []any{
				"method", r.Method, "path", r.URL.Path, "status", status,
				"duration", time.Since(start).Milliseconds(), "requestId", RequestID(r.Context()),
			}
			caller := holder.caller.Load()
			if id, ok := caller.UserID(); ok {
				attrs = append(attrs, "userId", id)
			}
			if real, ok := caller.RealUser(); ok && caller.Impersonated() {
				attrs = append(attrs, "realUserId", real.ID)
			}
			level := slog.LevelInfo
			switch {
			case status >= http.StatusInternalServerError:
				level = slog.LevelError
			case r.URL.Path == healthPath:
				level = slog.LevelDebug
			}
			slog.Log(r.Context(), level, "HTTP request", attrs...)
		}()
		next.ServeHTTP(sw, r)
	})
}

type callerHolderKey struct{}

// callerHolder is atomic because nothing ties a handler that attaches a
// caller to the goroutine LogRequests runs on.
type callerHolder struct{ caller atomic.Pointer[ops.Caller] }
