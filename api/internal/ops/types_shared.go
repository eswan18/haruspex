package ops

// The enums and small shapes of API.md sections 3.1 and 3.2 that more than
// one domain uses. A domain's own types go in its types_<domain>.go.

const (
	sectionEnums  = "3.1 Enums and the envelope"
	sectionShared = "3.2 Small shared shapes"
)

func init() {
	registerTypeAs(sectionEnums, "ErrorCode", Code(""))
	registerTypes(sectionEnums, CompetitionRole(""), ErrorBody{}, ErrorResponse{})
	registerTypes(sectionShared, CountResponse{}, RoleResponse{})
}

// Values lists the five error codes.
func (Code) Values() []string {
	return []string{string(CodeUnauthorized), string(CodeNotFound), string(CodeValidation), string(CodeDatabase), string(CodeUnknown)}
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
