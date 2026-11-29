// Command genmanifest writes internal/schema/manifest_gen.go from the
// repository's migrations directory, db/migrations. It is run by
// `go generate` in internal/schema, whose working directory the default paths
// assume.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/eswan18/haruspex/api/internal/schema/manifestgen"
)

func main() {
	migrations := flag.String("migrations", "../../../db/migrations", "directory holding the migration .ts files")
	out := flag.String("out", "manifest_gen.go", "file to write")
	flag.Parse()

	names, err := manifestgen.ReadNames(*migrations)
	if err != nil {
		fmt.Fprintln(os.Stderr, "genmanifest:", err)
		os.Exit(1)
	}
	if len(names) == 0 {
		// An empty manifest would make the startup check demand an empty
		// database; far likelier the path is wrong.
		fmt.Fprintf(os.Stderr, "genmanifest: no .ts migrations found in %s\n", *migrations)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, manifestgen.Render(names), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "genmanifest: writing manifest:", err)
		os.Exit(1)
	}
	fmt.Printf("Wrote %d migration name(s) to %s\n", len(names), *out)
}
