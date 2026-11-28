package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"
)

// LogHandler is a slog.Handler that writes the old logger's line format
// (lib/logger.ts), which operators and saved log queries already know:
//
//	[2026-11-28T10:00:00.000Z] INFO: message | {"key":"value"}
//
// The timestamp is UTC with milliseconds, as JavaScript's toISOString gives.
// The " | {...}" part is the attributes as one JSON object, omitted when
// there are none. Lines are plain text, not JSON. Debug and info go to out,
// warn and error to errOut, as console.info and console.error did.
type LogHandler struct {
	out, errOut io.Writer
	level       slog.Leveler
	mu          *sync.Mutex
	// attrs are the handler's own attributes, already placed under groups.
	attrs  []slog.Attr
	groups []string
}

// NewLogHandler builds a LogHandler. A nil level means info.
func NewLogHandler(out, errOut io.Writer, level slog.Leveler) *LogHandler {
	if level == nil {
		level = slog.LevelInfo
	}
	return &LogHandler{out: out, errOut: errOut, level: level, mu: &sync.Mutex{}}
}

// Enabled implements slog.Handler.
func (h *LogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

// WithAttrs implements slog.Handler.
func (h *LogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(append([]slog.Attr{}, h.attrs...), nest(h.groups, attrs)...)
	return &c
}

// WithGroup implements slog.Handler.
func (h *LogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.groups = append(append([]string{}, h.groups...), name)
	return &c
}

// nest wraps attrs in the given groups, outermost first.
func nest(groups []string, attrs []slog.Attr) []slog.Attr {
	for i := len(groups) - 1; i >= 0; i-- {
		anys := make([]any, len(attrs))
		for j, a := range attrs {
			anys[j] = a
		}
		attrs = []slog.Attr{slog.Group(groups[i], anys...)}
	}
	return attrs
}

// Handle implements slog.Handler.
func (h *LogHandler) Handle(_ context.Context, rec slog.Record) error {
	var recAttrs []slog.Attr
	rec.Attrs(func(a slog.Attr) bool {
		recAttrs = append(recAttrs, a)
		return true
	})
	all := append(append([]slog.Attr{}, h.attrs...), nest(h.groups, recAttrs)...)

	ts := rec.Time
	if ts.IsZero() {
		ts = time.Now()
	}
	var line bytes.Buffer
	fmt.Fprintf(&line, "[%s] %s: %s", ts.UTC().Format("2006-01-02T15:04:05.000Z"), levelName(rec.Level), rec.Message)

	if context := attrsToMap(all); len(context) > 0 {
		encoded, err := json.Marshal(context)
		if err != nil {
			encoded, _ = json.Marshal(map[string]string{"logEncodingError": err.Error()})
		}
		line.WriteString(" | ")
		line.Write(encoded)
	}
	line.WriteByte('\n')

	w := h.out
	if rec.Level >= slog.LevelWarn {
		w = h.errOut
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := w.Write(line.Bytes())
	return err
}

func levelName(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "DEBUG"
	case level < slog.LevelWarn:
		return "INFO"
	case level < slog.LevelError:
		return "WARN"
	default:
		return "ERROR"
	}
}

func attrsToMap(attrs []slog.Attr) map[string]any {
	m := make(map[string]any, len(attrs))
	for _, a := range attrs {
		v := a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			continue
		}
		if v.Kind() == slog.KindGroup {
			inner := attrsToMap(v.Group())
			if a.Key == "" { // an inlined group
				for k, iv := range inner {
					m[k] = iv
				}
			} else if len(inner) > 0 {
				m[a.Key] = inner
			}
			continue
		}
		m[a.Key] = jsonValue(v)
	}
	return m
}

// jsonValue makes a slog value JSON-friendly. An error becomes
// {"name","message"}, the shape the old logger gave an Error (minus the
// stack, which Go errors do not carry).
func jsonValue(v slog.Value) any {
	switch v.Kind() {
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format("2006-01-02T15:04:05.000Z")
	case slog.KindAny:
		switch x := v.Any().(type) {
		case error:
			return map[string]string{"name": fmt.Sprintf("%T", x), "message": x.Error()}
		case json.Marshaler:
			return x
		case fmt.Stringer:
			return x.String()
		default:
			return x
		}
	default:
		return v.Any()
	}
}
