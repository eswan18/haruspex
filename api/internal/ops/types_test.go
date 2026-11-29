package ops_test

import (
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// ParseTSTag is the one reading of a ts tag, shared by cmd/gentypes and
// internal/api's decodeBody. The words are a list: order and spacing do not
// matter, and adding a word to nonnull changes the null answer only when the
// word is acceptnull.
func TestParseTSTag(t *testing.T) {
	cases := []struct {
		tag         string
		want        ops.TSTag
		refusesNull bool
	}{
		{"", ops.TSTag{}, false},
		{"nonnull", ops.TSTag{NonNull: true}, true},
		{"nonnull,required", ops.TSTag{NonNull: true, Required: true}, true},
		{"required,nonnull", ops.TSTag{NonNull: true, Required: true}, true},
		{"nonnull,acceptnull", ops.TSTag{NonNull: true, AcceptNull: true}, false},
		{"acceptnull,nonnull", ops.TSTag{NonNull: true, AcceptNull: true}, false},
		{"nonnull, required, acceptnull", ops.TSTag{NonNull: true, Required: true, AcceptNull: true}, false},
		{"nonnull,nonnull", ops.TSTag{NonNull: true}, true},
		{"required", ops.TSTag{Required: true}, false},
		{"nullable", ops.TSTag{Nullable: true}, false},
		{"nullable,required", ops.TSTag{Nullable: true, Required: true}, false},
		{"key=field", ops.TSTag{Key: "field"}, false},
		{"key=field,required", ops.TSTag{Key: "field", Required: true}, false},
	}
	for _, c := range cases {
		got, err := ops.ParseTSTag(c.tag)
		if err != nil {
			t.Errorf("ParseTSTag(%q): %v", c.tag, err)
			continue
		}
		if got != c.want || got.RefusesNull() != c.refusesNull {
			t.Errorf("ParseTSTag(%q) = %+v (refuses null %v), want %+v (refuses null %v)",
				c.tag, got, got.RefusesNull(), c.want, c.refusesNull)
		}
	}

	for tag, wantErr := range map[string]string{
		"optional":                  `unknown ts tag word "optional"`,
		"nonnull,optional":          `unknown ts tag word "optional"`,
		"nonnull,":                  `unknown ts tag word ""`,
		"key=":                      `unknown ts tag word "key="`,
		"NONNULL":                   `unknown ts tag word "NONNULL"`,
		"acceptnull":                "means something only beside nonnull",
		"acceptnull,nonnul":         `unknown ts tag word "nonnul"`,
		"nonnull,nullable":          "both nonnull and nullable",
		"required,nullable,nonnull": "both nonnull and nullable",
	} {
		if _, err := ops.ParseTSTag(tag); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("ParseTSTag(%q): err = %v, want one containing %q", tag, err, wantErr)
		}
	}
}
