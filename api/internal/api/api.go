// Package api is the HTTP face of the operations: for each endpoint of
// docs/rewrite/API.md it decodes the request, calls one ops.Service method
// and encodes the result. It holds no rules. Who may do what, which query
// runs and which message a refusal carries are all in ops; what a handler
// adds is only what HTTP adds (path and query parsing, the body's shape, the
// status code).
//
// One file per domain. Each exports nothing but an unexported
// register<Domain>(mux, h), and Register calls them all.
//
// The handlers rely on the wiring in cmd/haruspex: the cross-site check and
// the authentication middleware run around the mux, so by the time a handler
// runs the caller is in the context (httpx.CallerFrom; nil is anonymous) and
// a bearer token has already been checked for the scope its method needs.
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// prefix is the base path of every route here.
const prefix = "/api/v1"

// Messages of the generic request errors (API.md section 1.4) and of the
// scope refusal (section 1.3).
const (
	msgInvalidBody       = "Invalid request body"
	msgInvalidParameters = "Invalid request parameters"
	msgInsufficientScope = "Insufficient scope"
	msgUnknownSortKey    = "Unknown sort key"
)

// Handlers carries what the handlers share.
type Handlers struct {
	svc *ops.Service
}

// Register adds every /api/v1 endpoint this package serves to mux. The
// session endpoints (E51 to E55) belong to auth and E56 to notify; they are
// registered by those packages.
func Register(mux *http.ServeMux, svc *ops.Service) {
	h := &Handlers{svc: svc}
	registerCompetitions(mux, h)
	registerBenchmarks(mux, h)
	registerCompetitionMembers(mux, h)
	registerCategories(mux, h)
	registerProps(mux, h)
	registerForecasts(mux, h)
	registerResolutions(mux, h)
	registerScores(mux, h)
	registerFeatureFlags(mux, h)
	registerNotificationPreferences(mux, h)
	registerSuggestedProps(mux, h)
	registerUsers(mux, h)
	registerMail(mux, h)
}

// endpoint is a handler reduced to its substance: given the request and the
// caller, return the result or an error. route turns the result into the
// response: an error into the envelope, noContent into 204, anything else
// into 200 with that value as the whole body.
type endpoint func(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error)

// noContent is what an endpoint returns when the old operation returned
// nothing: 204 and no body.
var noContent = struct{ noContent bool }{true}

// route registers fn for method and path (relative to /api/v1).
//
// It also re-checks a bearer caller's scope: GET and HEAD need
// haruspex:read, every other method needs haruspex:write (API.md section
// 1.3). The authentication middleware has already enforced exactly this,
// with the WWW-Authenticate challenge; this is a second lock for a mux that
// is ever mounted without it, and answers with the same status, code and
// message (no challenge header).
func route(mux *http.ServeMux, method, path string, fn endpoint) {
	needed := ops.ScopeWrite
	if method == http.MethodGet || method == http.MethodHead {
		needed = ops.ScopeRead
	}
	mux.HandleFunc(method+" "+prefix+path, func(w http.ResponseWriter, r *http.Request) {
		caller := httpx.CallerFrom(r.Context())
		if !caller.HasScope(needed) {
			httpx.WriteError(w, r, ops.Unauthorized(msgInsufficientScope))
			return
		}
		result, err := fn(w, r, caller)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if result == noContent {
			httpx.WriteJSON(w, http.StatusNoContent, nil)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, emptyNotNull(result))
	})
}

// emptyNotNull replaces a nil slice with an empty one, so a list is always
// [] on the wire and never null (API.md section 1.8). Operations already
// return empty slices; this makes the rule hold even if one forgets.
func emptyNotNull(v any) any {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
	}
	return v
}

// plainInteger is a base-10 integer and nothing else: no sign but a leading
// minus, no spaces, no exponent.
var plainInteger = regexp.MustCompile(`^-?[0-9]+$`)

// pathID reads an id path parameter. Ids are Postgres integers; anything
// that is not a base-10 integer in that range is the generic 400 "Invalid
// request parameters" (API.md sections 1.1 and 1.4), before any query runs.
func pathID(r *http.Request, name string) (int64, error) {
	raw := r.PathValue(name)
	if !plainInteger.MatchString(raw) {
		return 0, ops.Validation(msgInvalidParameters)
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id > math.MaxInt32 || id < math.MinInt32 {
		return 0, ops.Validation(msgInvalidParameters)
	}
	return id, nil
}

// decodeBody reads the JSON object body into dst, a pointer to one of the
// ops request types, and applies the two rules encoding/json does not:
//
//   - Required members. A field whose json tag has `omitempty` may be left
//     out; any other field is required.
//   - Null. A member may be null only if its type includes null: a pointer,
//     a slice or map, an ops.Optional whose ts tag does not refuse null
//     (ops.TSTag.RefusesNull: nonnull without acceptnull), or a field whose
//     ts tag has nullable. (encoding/json would silently leave the field at
//     its zero value, so {"name": null} would otherwise create a competition
//     named "".)
//
// Breaking either is the generic 400 "Invalid request body", the same answer
// the decoder gives a member of the wrong JSON type. The old code let both
// reach the database as NULL and reported its refusal as that endpoint's
// DATABASE_ERROR; see docs/rewrite/notes/operations.md. Unknown members are
// ignored. Only top-level members are checked.
//
// The checks look members up by exact name, which agrees with what the
// decoder stored only because httpx has already refused a body with two
// names equal ignoring case, or with a name that matches a field only when
// case is ignored (httpx.DecodeJSONBody).
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	// httpx owns the body rules (size limit, must be one object, one reading
	// of every member name) and decodes into dst; it hands back the bytes so
	// the raw values can be read here.
	raw, _, err := httpx.DecodeJSONBody(w, r, dst)
	if err != nil {
		return err
	}
	members, err := membersOf(reflect.TypeOf(dst).Elem())
	if err != nil {
		// A ts tag ops cannot parse: a server bug, not a bad request. The
		// generator refuses the same tag, so this cannot pass the tests.
		return fmt.Errorf("decoding into %T: %w", dst, err)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return ops.Validation(msgInvalidBody).WithCause(err)
	}
	for _, m := range members {
		value, present := values[m.name]
		switch {
		case !present && m.required:
			return ops.Validation(msgInvalidBody).WithCause(fmt.Errorf("required member %q is missing", m.name))
		case present && !m.nullable && string(bytes.TrimSpace(value)) == "null":
			return ops.Validation(msgInvalidBody).WithCause(fmt.Errorf("member %q may not be null", m.name))
		}
	}
	return nil
}

// member is what decodeBody needs to know about one field of a request
// type.
type member struct {
	name     string
	required bool
	nullable bool
}

var optionalType = reflect.TypeFor[interface{ OptionalType() reflect.Type }]()

// membersOf lists t's JSON members, looking through embedded structs. The
// ts tag is read with ops.ParseTSTag, the generator's own parser, so a word
// means the same to both.
func membersOf(t reflect.Type) ([]member, error) {
	var out []member
	for i := range t.NumField() {
		f := t.Field(i)
		tag, tagged := f.Tag.Lookup("json")
		if f.Anonymous && !tagged && f.Type.Kind() == reflect.Struct {
			embedded, err := membersOf(f.Type)
			if err != nil {
				return nil, err
			}
			out = append(out, embedded...)
			continue
		}
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		ts, err := ops.ParseTSTag(f.Tag.Get("ts"))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", t.Name(), f.Name, err)
		}
		m := member{name: name, required: !strings.Contains(","+options+",", ",omitempty,")}
		switch f.Type.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
			m.nullable = true
		default:
			switch {
			case ts.Nullable:
				m.nullable = true
			case f.Type.Implements(optionalType):
				m.nullable = !ts.RefusesNull()
			}
		}
		out = append(out, m)
	}
	return out, nil
}
