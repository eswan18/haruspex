# syntax=docker/dockerfile:1

# One image for every environment (staging, prod, previews): the Go server,
# the built frontend it serves, and the migration runner the `migrate`
# initContainer executes. Nothing environment-specific may be baked in here;
# what differs per environment arrives at run time from the configmaps.
#
# Build args (all optional; a bare `docker build .` works):
#   SENTRY_RELEASE       the commit's short SHA. Stamped into the Go binary
#                        (main.release) and the browser bundle.
#   SENTRY_SOURCEMAPS    "1" makes the frontend build write source maps.
# One build secret (optional), passed with `--secret`, never as an argument:
#   sentry_auth_token    when given, those maps are uploaded to Sentry in a
#                        stage of their own. The frontend build never sees it.
#   SENTRY_ORG, SENTRY_PROJECT   for that upload only.
#   VITE_SENTRY_DSN      the browser's DSN; defaults to the shared one below.
#   VITE_SENTRY_RELEASE  defaults to SENTRY_RELEASE.
ARG SENTRY_RELEASE=""

# ---------------------------------------------------------------------------
# The migration runner: `db/migrations/` compiled to one self-contained script
# by db/scripts/build-migration-runner.ts (`npm run build:migrate`, output in
# dist/migrate). The schema is still migrated by this Node runner
# (docs/rewrite/DECISIONS.md, 6).
#
# The root package's `dependencies` are exactly what that build needs
# (esbuild, kysely, pg); everything else in it is for development and CI, so
# --omit=dev leaves it out. Nothing from this stage but dist/migrate reaches
# the final image.
FROM node:25-alpine AS migrate
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev
COPY db/scripts/build-migration-runner.ts db/scripts/generate-migration-manifest.ts ./db/scripts/
COPY db/runner ./db/runner
COPY db/migrations ./db/migrations
# Fails when db/migrations/ and db/runner/manifest.ts disagree.
RUN npm run build:migrate

# ---------------------------------------------------------------------------
# The frontend.
# Its dependencies are a stage of their own, so the source-map stage below
# can start from the same installed packages before any frontend code has run.
FROM node:25-alpine AS web-deps
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci

FROM web-deps AS web
COPY web/ ./

# Vite inlines VITE_* into the bundle at build time.
#
# The browser's Sentry DSN. A DSN is public by design (every visitor's browser
# holds it) and staging and prod share this one, so it is baked into the one
# image; the environment tag is derived from the hostname at run time.
ARG VITE_SENTRY_DSN="https://42fb7fde7d5842831f2324ed33c7f50f@o4509062063587328.ingest.us.sentry.io/4509062066012160"
ARG SENTRY_RELEASE
ARG VITE_SENTRY_RELEASE=$SENTRY_RELEASE
# The build runs the frontend's own code (its stylesheet plugins, anything a
# module does at import), and some of that code can be merged by the software
# factory with nobody having read it. So nothing secret may be in this step's
# environment. SENTRY_SOURCEMAPS only asks for .map files to be written.
#
# `vite build` and not `npm run build`: the script type-checks first, and
# every commit that reaches this build was type-checked by PR Checks already.
ARG SENTRY_SOURCEMAPS
RUN VITE_SENTRY_DSN="$VITE_SENTRY_DSN" VITE_SENTRY_RELEASE="$VITE_SENTRY_RELEASE" \
    SENTRY_SOURCEMAPS="$SENTRY_SOURCEMAPS" npx vite build \
    && test -f dist/index.html

# ---------------------------------------------------------------------------
# Source maps go to Sentry from a stage of their own. It starts from the
# installed dependencies as they were before the build, so the Sentry CLI it
# runs is the one the lockfile names: the build stage above ran frontend code
# with a writable node_modules, and nothing from that filesystem is executed
# here. Only the build's output is copied in, as data, to a directory with
# nothing else in it, and the CLI is run from outside it so a file planted in
# the output cannot configure it. The token is a build secret mounted for
# the one upload command, and the final image copies only dist/ from here.
#
# The upload injects debug IDs into the bundle, which is how Sentry pairs a
# stack trace with its map. A failed upload costs legible stack traces, not
# the deploy, so it warns and carries on.
FROM web-deps AS sourcemaps
COPY --from=web /app/web/dist /upload/dist
WORKDIR /upload
ARG SENTRY_RELEASE
ARG VITE_SENTRY_RELEASE=$SENTRY_RELEASE
ARG SENTRY_ORG
ARG SENTRY_PROJECT
# The token arrives as a BuildKit secret, mounted for this one command as an
# environment variable. It must never be an ARG: a build argument's value is
# printed in the build log as part of the command, and recorded in the build
# cache that is pushed to the registry. (It was an ARG for one build, on
# 2026-11-29, and that token was replaced.) Without the secret, as in a
# preview or a local build, the variable is unset and nothing is uploaded.
RUN --mount=type=secret,id=sentry_auth_token,env=SENTRY_AUTH_TOKEN \
    if [ -n "${SENTRY_AUTH_TOKEN:-}" ] && [ -n "$(find /upload/dist -name '*.map')" ]; then \
      /app/web/node_modules/.bin/sentry sourcemaps upload /upload/dist --release "$VITE_SENTRY_RELEASE" \
        || echo "WARNING: source maps were not uploaded to Sentry"; \
    fi

# Source maps are for Sentry, never for browsers: the application's source
# must not be served. A build that would ship one fails here.
RUN find /upload/dist -name '*.map' -delete \
    && test -z "$(find /upload/dist -name '*.map')" \
    && test -f /upload/dist/index.html

# ---------------------------------------------------------------------------
# The server. The Go version is the one api/go.mod pins: the same minor
# release, and at least the patch release its `go` line names, which is
# exactly the Go that CI runs (setup-go reads that line).
#
# The tag floats to the newest patch of the minor, so the image is never
# behind CI, and two things stop it drifting further:
#   - The official golang images set GOTOOLCHAIN=local, under which a `go`
#     line newer than the image's Go fails the build rather than downloading
#     a toolchain. (A `toolchain` line would be ignored here, which is why
#     go.mod pins with its `go` line.)
#   - The check below fails the build when the image is a different minor
#     release from go.mod, as when only one of the two was changed. Move to
#     a new Go minor by changing both in one pull request: this tag and
#     api/go.mod's `go` line. A Dependabot pull request for this image
#     changes only the tag, so take it by adding the go.mod change to it.
FROM golang:1.26-alpine AS server
WORKDIR /src/api
ENV CGO_ENABLED=0 GOOS=linux GOFLAGS=-trimpath

COPY api/go.mod api/go.sum ./

RUN image="$(go env GOVERSION | cut -d. -f1-2)" \
    && pinned="go$(sed -n 's/^go \([0-9]*\.[0-9]*\).*/\1/p' go.mod)" \
    && if [ "$image" != "$pinned" ]; then \
         echo "This image's Go is $(go env GOVERSION), but api/go.mod's go line is $pinned." >&2; \
         echo "Change the golang tag in the Dockerfile and api/go.mod's go line together." >&2; \
         exit 1; \
       fi

# Fetch and compile the heavy dependencies before the source arrives. The
# build layer below is invalidated by every commit; this one changes only
# with go.mod. The environment above must stay identical for both, or Go's
# cache keys differ and nothing is reused. A package listed here that leaves
# go.mod fails this step: delete it here too.
#
# There is deliberately no `go mod download` before it. That fetches every
# module go.mod names, the test-only ones included (the Docker client the
# database tests use, for one), and a warm build then has to download and
# unpack all of it. Building these packages fetches only what the server
# links. The downloaded archives are deleted once unpacked, since nothing
# reads them again. A dependency the server gains that is not reachable from
# this list is fetched by the final build instead: slower, never wrong.
RUN go build \
      github.com/getsentry/sentry-go \
      github.com/go-jose/go-jose/v4 \
      github.com/jackc/pgx/v5/pgxpool \
      github.com/modelcontextprotocol/go-sdk/mcp \
      golang.org/x/oauth2 \
      golang.org/x/oauth2/google \
    && find /go/pkg/mod/cache/download -name '*.zip' -delete

# The directory layout mirrors the repository, because `go generate` in
# internal/schema reads ../../../db/migrations.
COPY db/migrations /src/db/migrations
COPY api/ ./

# The startup check compares the database with internal/schema/manifest_gen.go,
# a committed file generated from db/migrations/. If it is stale, the runner
# above would migrate to one schema and the server would refuse to start on
# it, so regenerate it here and fail the build on any difference.
RUN cp internal/schema/manifest_gen.go /tmp/manifest_gen.committed.go \
    && go generate ./internal/schema \
    && if ! cmp -s /tmp/manifest_gen.committed.go internal/schema/manifest_gen.go; then \
         echo "api/internal/schema/manifest_gen.go is stale: it does not match db/migrations/." >&2; \
         echo "Run 'go generate ./internal/schema' in api/ and commit the result." >&2; \
         diff /tmp/manifest_gen.committed.go internal/schema/manifest_gen.go >&2; \
         exit 1; \
       fi

ARG SENTRY_RELEASE
RUN go build -ldflags "-s -w -X main.release=${SENTRY_RELEASE}" -o /out/haruspex ./cmd/haruspex

# ---------------------------------------------------------------------------
# The runtime image. Node is here for the migration runner and nothing else;
# the server is a static binary.
FROM node:25-alpine AS runner
WORKDIR /app

# The server verifies the database's certificate (docs/rewrite/DECISIONS.md,
# 72), and Go's crypto/x509 reads the trusted roots from the system bundle,
# /etc/ssl/certs/ca-certificates.crt. Alpine's base layer ships it (the
# ca-certificates-bundle package), so nothing is installed here; this only
# makes a base image without it fail the build rather than every database
# connection. The migration runner does not read it: Node verifies against
# the CA list compiled into Node itself.
RUN grep -q "BEGIN CERTIFICATE" /etc/ssl/certs/ca-certificates.crt

# uid 1001 is what the Kubernetes securityContext runs as (runAsUser: 1001).
RUN adduser -D -u 1001 appuser

# NODE_ENV is read by the Go server under its old name ("production" turns on
# Secure cookies); the base configmap sets it too. The server listens on every
# interface, so Next's HOSTNAME is gone.
ENV NODE_ENV=production
ENV PORT=3000
ENV WEB_DIST=/app/web

# Owned by root and read-only to appuser: nothing here is written at run time.
COPY --from=server /out/haruspex ./haruspex
COPY --from=sourcemaps /upload/dist ./web

# The migration runner. The bundle inlines kysely and pg, so it needs nothing
# from node_modules; dist/migrate also carries the package.json that marks it
# as an ES module.
#
# The `migrate` initContainer (k8s overlays) and bifrost's preview
# environments both run it as:
#   ["node", "/app/migrate/index.js"]
# See the README's "Applying migrations from inside the image".
COPY --from=migrate /app/dist/migrate ./migrate

USER appuser
EXPOSE 3000

CMD ["/app/haruspex"]
