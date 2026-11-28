# syntax=docker/dockerfile:1

# One image for every environment (staging, prod, previews): the Go server,
# the built frontend it serves, and the migration runner the `migrate`
# initContainer executes. Nothing environment-specific may be baked in here;
# what differs per environment arrives at run time from the configmaps.
#
# Build args (all optional; a bare `docker build .` works):
#   SENTRY_RELEASE       the commit's short SHA. Stamped into the Go binary
#                        (main.release) and the browser bundle.
#   SENTRY_AUTH_TOKEN    when set, the frontend build emits source maps and
#                        uploads them to Sentry; when absent it does neither.
#   SENTRY_ORG, SENTRY_PROJECT, SENTRY_VERBOSE   for that upload only.
#   VITE_SENTRY_DSN      the browser's DSN; defaults to the shared one below.
#   VITE_SENTRY_RELEASE  defaults to SENTRY_RELEASE.
ARG SENTRY_RELEASE=""

# ---------------------------------------------------------------------------
# The migration runner: `migrations/` compiled to one self-contained script by
# scripts/build-migration-runner.ts, exactly as the Next image built it (the
# same `npm run build:migrate`, the same dist/migrate output). The schema is
# still migrated by this Node runner (docs/rewrite/DECISIONS.md, 6).
#
# `npm ci` here installs the root package, which until the Next app is deleted
# is far more than the three packages the runner needs (esbuild, kysely, pg).
# It is its own cached layer and nothing from it reaches the final image.
FROM node:24-alpine AS migrate
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY scripts/build-migration-runner.ts scripts/generate-migration-manifest.ts ./scripts/
COPY lib/migrations ./lib/migrations
COPY migrations ./migrations
# Fails when migrations/ and lib/migrations/manifest.ts disagree.
RUN npm run build:migrate

# ---------------------------------------------------------------------------
# The frontend.
FROM node:24-alpine AS web
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./

# Vite inlines VITE_* into the bundle at build time.
#
# The browser's Sentry DSN. A DSN is public by design (every visitor's browser
# holds it) and staging and prod share this one, so it is baked into the one
# image; the environment tag is derived from the hostname at run time.
ARG VITE_SENTRY_DSN="https://42fb7fde7d5842831f2324ed33c7f50f@o4509062063587328.ingest.us.sentry.io/4509062066012160"
ARG SENTRY_RELEASE
ARG VITE_SENTRY_RELEASE=$SENTRY_RELEASE
# Source-map upload (web/vite.config.ts). Declared as ARG only, never ENV, and
# only in this stage: the token is in the environment of the one RUN below and
# in nothing the final image is built from.
ARG SENTRY_ORG
ARG SENTRY_PROJECT
ARG SENTRY_AUTH_TOKEN
ARG SENTRY_VERBOSE

# Source maps are for Sentry, never for browsers. The plugin deletes them after
# uploading; the `find` is the backstop, and the `test` makes a build that
# would ship one fail here.
RUN VITE_SENTRY_DSN="$VITE_SENTRY_DSN" VITE_SENTRY_RELEASE="$VITE_SENTRY_RELEASE" npm run build \
    && find dist -name '*.map' -delete \
    && test -z "$(find dist -name '*.map')" \
    && test -f dist/index.html

# ---------------------------------------------------------------------------
# The server. The Go version is the one api/go.mod pins.
FROM golang:1.26-alpine AS server
WORKDIR /src/api
ENV CGO_ENABLED=0 GOOS=linux GOFLAGS=-trimpath

COPY api/go.mod api/go.sum ./
RUN go mod download

# Compile the heavy dependencies before the source arrives. `go mod download`
# caches only their source, and the build layer below is invalidated by every
# commit; this one changes only with go.mod. The environment above must stay
# identical for both, or Go's cache keys differ and nothing is reused. A
# package listed here that leaves go.mod fails this step: delete it here too.
RUN go build \
      cloud.google.com/go/pubsub/v2 \
      github.com/coreos/go-oidc/v3/oidc \
      github.com/getsentry/sentry-go \
      github.com/go-jose/go-jose/v4 \
      github.com/jackc/pgx/v5/pgxpool \
      github.com/modelcontextprotocol/go-sdk/mcp \
      golang.org/x/oauth2

# The directory layout mirrors the repository, because `go generate` in
# internal/schema reads ../../../migrations.
COPY migrations /src/migrations
COPY api/ ./

# The startup check compares the database with internal/schema/manifest_gen.go,
# a committed file generated from migrations/. If it is stale, the runner above
# would migrate to one schema and the server would refuse to start on it, so
# regenerate it here and fail the build on any difference.
RUN cp internal/schema/manifest_gen.go /tmp/manifest_gen.committed.go \
    && go generate ./internal/schema \
    && if ! cmp -s /tmp/manifest_gen.committed.go internal/schema/manifest_gen.go; then \
         echo "api/internal/schema/manifest_gen.go is stale: it does not match migrations/." >&2; \
         echo "Run 'go generate ./internal/schema' in api/ and commit the result." >&2; \
         diff /tmp/manifest_gen.committed.go internal/schema/manifest_gen.go >&2; \
         exit 1; \
       fi

ARG SENTRY_RELEASE
RUN go build -ldflags "-s -w -X main.release=${SENTRY_RELEASE}" -o /out/haruspex ./cmd/haruspex

# ---------------------------------------------------------------------------
# The runtime image. Node is here for the migration runner and nothing else;
# the server is a static binary.
FROM node:24-alpine AS runner
WORKDIR /app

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
COPY --from=web /app/web/dist ./web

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
