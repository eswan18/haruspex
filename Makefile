# The frontend's API types (web/src/api/types.gen.ts) are generated from the
# Go types in api/internal/ops by api/cmd/gentypes. See
# docs/rewrite/notes/types.md.

.PHONY: types types-check

# Regenerate web/src/api/types.gen.ts after changing a Go wire type.
types:
	cd api && go run ./cmd/gentypes -o ../web/src/api/types.gen.ts

# Fail, printing a diff, when web/src/api/types.gen.ts is not what the Go
# types generate. For CI.
types-check:
	cd api && go run ./cmd/gentypes -check ../web/src/api/types.gen.ts
