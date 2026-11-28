package ops

// The enums and small shapes of API.md sections 3.1 and 3.2 that more than
// one domain uses. A domain's own types go in its types_<domain>.go.

const (
	sectionEnums  = "3.1 Enums and the envelope"
	sectionShared = "3.2 Small shared shapes"
)

func init() {
	registerTypeAs(sectionEnums, "ErrorCode", Code(""))
	registerTypes(sectionEnums, PropKind(""), CompetitionRole(""), ErrorBody{}, ErrorResponse{})
	registerTypes(sectionShared, IdResponse{}, CountResponse{}, RoleResponse{}, EnabledResponse{}, PropCreated{})
}

// Values lists the five error codes.
func (Code) Values() []string {
	return []string{string(CodeUnauthorized), string(CodeNotFound), string(CodeValidation), string(CodeDatabase), string(CodeUnknown)}
}

// PropKind is how a prop is forecast and settled. The values are
// rules.PropKind's.
type PropKind string

// The three kinds.
const (
	KindBinary PropKind = "binary"
	KindOneOf  PropKind = "one_of"
	KindAnyOf  PropKind = "any_of"
)

// Values lists the kinds.
func (PropKind) Values() []string {
	return []string{string(KindBinary), string(KindOneOf), string(KindAnyOf)}
}

// CompetitionRole is a member's role in a private competition.
type CompetitionRole string

// The two roles.
const (
	RoleAdmin      CompetitionRole = "admin"
	RoleForecaster CompetitionRole = "forecaster"
)

// Values lists the roles.
func (CompetitionRole) Values() []string {
	return []string{string(RoleAdmin), string(RoleForecaster)}
}

// ErrorBody is the inside of the error envelope. httpx writes the envelope;
// these two types exist so the generator can describe it.
type ErrorBody struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	// Fields is absent unless the endpoint says the error carries field
	// errors: the one response member that may be left out.
	Fields map[string][]string `json:"fields,omitempty" ts:"key=field"`
}

// ErrorResponse is the body of every non-2xx response from /api/v1.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// CountResponse wraps a count (E9, E48): every response is an object, an
// array or null, never a bare number.
type CountResponse struct {
	Count int64 `json:"count"`
}

// RoleResponse wraps the caller's role in a competition (E8); null for a
// non-member.
type RoleResponse struct {
	Role *CompetitionRole `json:"role"`
}

// IdResponse wraps a new row's id (E21, E23, E42). The name is the
// contract's, hence not "IDResponse".
type IdResponse struct {
	ID int64 `json:"id"`
}

// EnabledResponse wraps whether a feature flag is on for the caller (E40).
type EnabledResponse struct {
	Enabled bool `json:"enabled"`
}

// PropCreated is E16's result: the new prop's id.
type PropCreated struct {
	PropID int64 `json:"prop_id"`
}

// NullableID is a query parameter that is either an id or the literal
// "null" (API.md: "int or the literal null"). It is not a wire type; the
// handlers build it and the read operations take it.
type NullableID struct {
	// Null is true for the literal null: "rows with no such id".
	Null bool
	// ID is the id when Null is false.
	ID int64
}

// ID returns a NullableID holding id.
func ID(id int64) NullableID { return NullableID{ID: id} }

// NullID is the literal null.
var NullID = NullableID{Null: true}
