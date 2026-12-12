# The frontend's API types (web/src/api/types.gen.ts) are generated from the
# Go types in api/internal/ops by api/cmd/gentypes. See
# docs/rewrite/notes/types.md.

.PHONY: types types-check migration-artifacts

# Regenerate web/src/api/types.gen.ts after changing a Go wire type.
types:
	cd api && go run ./cmd/gentypes -o ../web/src/api/types.gen.ts

# Fail, printing a diff, when web/src/api/types.gen.ts is not what the Go
# types generate. For CI.
types-check:
	cd api && go run ./cmd/gentypes -check ../web/src/api/types.gen.ts

# After adding a migration (npm exec kysely migrate make <name>), regenerate
# the three files generated from db/migrations/, in order: the Node runner's
# manifest, the Go server's manifest, and the Go tests' schema snapshot. The
# last builds a database in Docker through Testcontainers, so Docker is
# checked for first rather than failing after the other two have been
# written. Needs `npm ci` at the root, Go, and Docker. Commit all three with
# the migration.
#
# Two checks, because the docker CLI and Testcontainers find Docker
# differently: the CLI follows its current context (OrbStack's, say), while
# Testcontainers looks only at DOCKER_HOST, ~/.testcontainers.properties and
# /var/run/docker.sock. OrbStack creates no /var/run/docker.sock, so there
# `docker info` succeeds and the dump still fails without DOCKER_HOST.
migration-artifacts:
	@docker info >/dev/null 2>&1 || { \
	  echo "migration-artifacts: Docker is not reachable (docker info failed). Start it." >&2; \
	  exit 1; }
	@if [ -z "$$DOCKER_HOST" ] && [ ! -S /var/run/docker.sock ] \
	    && ! grep -qs '^docker.host' "$$HOME/.testcontainers.properties"; then \
	  echo "migration-artifacts: Testcontainers will not find Docker: DOCKER_HOST is unset" >&2; \
	  echo "and there is no /var/run/docker.sock. Point DOCKER_HOST at Docker's socket;" >&2; \
	  echo "under OrbStack:" >&2; \
	  echo "  export DOCKER_HOST=unix://$$HOME/.orbstack/run/docker.sock" >&2; \
	  exit 1; \
	fi
	node db/scripts/generate-migration-manifest.ts
	cd api && go generate ./internal/schema
	node db/scripts/dump-test-schema.ts
