// Command gentypes writes the TypeScript declarations of the HTTP contract
// from the Go types that implement it, so the frontend never hand-writes a
// request or response type (DESIGN.md, "Frontend > Types"). Run it from api/
// (it reads the Go source for doc comments, so it must run inside the
// module):
//
//	go run ./cmd/gentypes                                       # to stdout
//	go run ./cmd/gentypes -o ../web/src/api/types.gen.ts        # regenerate
//	go run ./cmd/gentypes -check ../web/src/api/types.gen.ts    # for CI
//
// From the repository root, `make types` and `make types-check` run the
// last two.
//
// -check writes nothing. It exits 0 when the file is exactly what the Go
// types generate, and otherwise exits 1 and prints a unified diff from the
// file to what it should be, then how to regenerate it.
//
// The input is ops.WireTypes(): every types_<domain>.go in internal/ops
// registers its types there. How a Go type becomes TypeScript, and the ts
// struct tag that adjusts it, are described on render in gen.go.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/eswan18/haruspex/api/internal/ops"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// regenerate is the command a stale file's message tells the reader to run.
const regenerate = "make types (from the repository root), or from api/: go run ./cmd/gentypes -o ../web/src/api/types.gen.ts"

// run is main with its arguments and output passed in, and its exit status
// returned, so the check mode can be tested.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gentypes", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("o", "", "write to this file instead of stdout")
	check := flags.String("check", "", "compare with this file; exit 1 with a diff if it differs; writes nothing")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 || (*out != "" && *check != "") {
		fmt.Fprintln(stderr, "gentypes: give at most one of -o and -check, and no other arguments")
		return 2
	}

	types := ops.WireTypes()
	docs, err := loadDocs(types)
	if err != nil {
		fmt.Fprintln(stderr, "gentypes:", err)
		return 1
	}
	generated, err := render(types, docs)
	if err != nil {
		fmt.Fprintln(stderr, "gentypes:", err)
		return 1
	}
	switch {
	case *check != "":
		existing, err := os.ReadFile(*check)
		if err != nil {
			fmt.Fprintln(stderr, "gentypes:", err)
			return 1
		}
		if !bytes.Equal(existing, generated) {
			fmt.Fprintf(stderr, "gentypes: %s is stale: it is not what the Go types generate.\n", *check)
			fmt.Fprintf(stderr, "What has to change in it:\n\n%s\n", unifiedDiff(*check+" (on disk)", *check+" (generated)", existing, generated))
			fmt.Fprintf(stderr, "Regenerate it: %s\n", regenerate)
			return 1
		}
	case *out != "":
		if err := os.WriteFile(*out, generated, 0o644); err != nil {
			fmt.Fprintln(stderr, "gentypes:", err)
			return 1
		}
	default:
		if _, err := stdout.Write(generated); err != nil {
			fmt.Fprintln(stderr, "gentypes:", err)
			return 1
		}
	}
	return 0
}
