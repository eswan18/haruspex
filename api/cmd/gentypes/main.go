// Command gentypes writes the TypeScript declarations of the HTTP contract
// from the Go types that implement it, so the frontend never hand-writes a
// request or response type (DESIGN.md, "Frontend > Types").
//
//	go run ./cmd/gentypes                 # to stdout
//	go run ./cmd/gentypes -o ../web/src/api/types.gen.ts
//	go run ./cmd/gentypes -check ../web/src/api/types.gen.ts   # exit 1 if stale
//
// The input is ops.WireTypes(): every types_<domain>.go in internal/ops
// registers its types there. How a Go type becomes TypeScript is described
// on render in gen.go.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"

	"github.com/eswan18/haruspex/api/internal/ops"
)

func main() {
	out := flag.String("o", "", "write to this file instead of stdout")
	check := flag.String("check", "", "compare with this file and exit 1 if it differs; writes nothing")
	flag.Parse()

	generated, err := render(ops.WireTypes())
	if err != nil {
		fmt.Fprintln(os.Stderr, "gentypes:", err)
		os.Exit(1)
	}
	switch {
	case *check != "":
		existing, err := os.ReadFile(*check)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gentypes:", err)
			os.Exit(1)
		}
		if !bytes.Equal(existing, generated) {
			fmt.Fprintf(os.Stderr, "gentypes: %s is stale; run `go run ./cmd/gentypes -o %s` from api/\n", *check, *check)
			os.Exit(1)
		}
	case *out != "":
		if err := os.WriteFile(*out, generated, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "gentypes:", err)
			os.Exit(1)
		}
	default:
		if _, err := os.Stdout.Write(generated); err != nil {
			os.Exit(1)
		}
	}
}
