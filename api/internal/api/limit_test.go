package api_test

import (
	"strconv"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// E26's limit is at most ops.MaxRecentlyResolvedLimit; one more is the
// generic invalid-parameters refusal, before any query runs (an anonymous
// caller and a user with no forecasts would otherwise get 200 []).
func TestE26LimitMaximum(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	path := "/forecasts/recently-resolved?user_id=" + id(w.forecaster.ID) + "&limit="
	maximum := strconv.FormatInt(ops.MaxRecentlyResolvedLimit, 10)
	if rec := h.do(session(w.admin), "GET", path+maximum, ""); rec.Code != 200 {
		t.Errorf("limit=%s: %d %s", maximum, rec.Code, rec.Body.String())
	}
	for _, limit := range []string{strconv.FormatInt(ops.MaxRecentlyResolvedLimit+1, 10), "2147483647", "2147483648"} {
		for _, caller := range []*ops.Caller{session(w.admin), nil} {
			wantError(t, h.do(caller, "GET", path+limit, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	}
}
