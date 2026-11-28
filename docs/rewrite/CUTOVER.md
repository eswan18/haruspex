# Cutover: from the Next.js image to the Go image

A checklist for the person doing it. Written 2026-11-28 against the branch
`go-rewrite`; "Not done yet" at the end lists what was missing on that day.

The facts everything below rests on:

- **One image, same name, same tags.** `cloudbuild.yaml` still pushes
  `us-central1-docker.pkg.dev/ethans-services/containers/haruspex:<short-sha>`.
  The image now holds the Go server (`/app/haruspex`), the built frontend
  (`/app/web`) and the migration runner (`/app/migrate/index.js`, run with the
  image's `node`). Port 3000, uid 1001, `/api/health`: all unchanged.
- **The schema does not change.** The same 47 migrations, the same runner, the
  same `kysely_migration` table. Both images pass their startup check against
  the same database, which is what makes rolling back possible.
- **Manifests reach prod when they merge; the image reaches prod when it is
  promoted.** So between the merge and `bif promote`, prod runs the *old* image
  under the *new* manifests, and after a rollback it does so again. The
  manifests on this branch were changed with that in mind: they suit both
  images. Keep it that way until the cleanup step.

## 1. Before merging

- [ ] `DECISIONS.md` reviewed, in particular 5 (one image, one origin) and 6
      (migrations stay on the Node runner).
- [ ] Everything under "Not done yet" is either done or knowingly accepted.
- [ ] The branch builds: `docker build -t haruspex-rewrite:local .` from the
      repository root, no build args. That is exactly what the preview build
      runs. It fails by design if `api/internal/schema/manifest_gen.go` or
      `lib/migrations/manifest.ts` is out of step with `migrations/`.
- [ ] `npx vitest run k8s/manifests.test.ts` passes.
- [ ] Rehearsal: `bif preview up go-rewrite`, sign in, click through. The
      preview trigger's config is pinned to `main`, so it runs main's
      `cloudbuild-preview.yaml` against this branch's Dockerfile; that works
      because the command (no build args) is the same in both. A preview gets
      its own Neon branch off staging's, so nothing it does touches staging.
- [ ] No migration is added in the cutover pull request. The rollback story
      depends on the old image still matching the schema.
- [ ] Note prod's current image tag (`bif status haruspex -v`). That is the
      tag to roll back to.
- [ ] Nobody else needs staging for the next hour: the merge deploys there on
      its own.

## 2. The order

1. **Merge the pull request to `main`.**
   - Cloud Build trigger `haruspex-build` builds and pushes `:<short-sha>`.
     The first build is cold (new Dockerfile, nothing in `buildcache` matches);
     judge build time by the second.
   - ArgoCD syncs the manifests to **both** environments at once. In prod this
     changes one thing for the still-running Next pods: `ARGON2_SALT` is no
     longer injected, which nothing reads. No pod restarts because of it.
   - The image updater moves **staging** to the new tag. The pod's `migrate`
     initContainer runs first and should log `Already up to date (47
     migrations).`; then the Go server starts.
2. **Check staging** (`https://staging.haruspex.fyi`, tailnet only):
   - [ ] `bif status haruspex -v`: staging is on the new tag and ready.
   - [ ] `kubectl logs -n haruspex-staging deploy/haruspex -c migrate`
         ends with `Already up to date (47 migrations).`
   - [ ] `kubectl logs -n haruspex-staging deploy/haruspex` shows
         `Haruspex is listening | {"env":"staging","port":3000}` and no
         `Refusing to start`.
   - [ ] `curl -s https://staging.haruspex.fyi/api/health` returns
         `{"status":"ok","timestamp":"..."}`.
   - [ ] Sign in through identity (the round trip through
         `/oauth/login` and `/oauth/callback`), then sign out and in again.
   - [ ] Click through: dashboard, a competition, forecast on a prop, standings,
         the admin pages, impersonation, account, notification preferences.
   - [ ] An unsubscribe link from an old email still opens and still works.
   - [ ] `/mcp` answers a client that worked before (claude.ai or Claude Code).
   - [ ] Trigger one notification and confirm comms sends it (staging topic).
   - [ ] Sentry: a browser event arrives tagged `staging` with the release set
         to the short SHA, and its stack trace shows source, not minified code
         (this is the first real test of the source-map upload). The banner
         reads "STAGING ENVIRONMENT".
   - [ ] Open DevTools on any page: no request for a `.map` file succeeds.
3. **`bif promote haruspex`.** Prod's pods are replaced one at a time. For the
   seconds both kinds of pod are behind the Service, a page loaded from one may
   ask the other for its assets and fail; a reload fixes it.
4. **Check prod** with the same list, at `https://haruspex.fyi`, minus anything
   that writes. The GCP uptime check on `/api/health` should stay green
   throughout.
5. Leave the cleanup (section 6) for a later pull request, once you are sure
   you will not roll back.

## 3. What readers will notice

- **Everyone signs in once.** Treat that as certain when telling people. (The
  cookie names and the token inside are the same as before, so some sessions
  may in fact carry over; nobody has tested which.)
- A page left open across the deploy stops working until reloaded: its forms
  posted to Next server actions that no longer exist.
- URLs keep their shape; anything that changed is in `DECISIONS.md`.
- Browser error reports now go straight to Sentry, not through `/monitoring`,
  so an ad blocker can drop them (decision 42).

## 4. Variables and secrets

Nothing has to be created for the cutover. Every value the Go server needs
already exists in every environment.

`config.Load` (see `notes/foundation.md`) reads the following. "Base" is
`k8s/haruspex-base/configmap.yaml`; "env configmap" is
`k8s/haruspex-{staging,prod}/configmap-env.yaml`; "SM" is Secret Manager via
the CSI driver, synced to the Kubernetes Secret `haruspex-{env}-secrets` and
injected with `secretKeyRef` in the overlay's `deployment-patch.yaml`. The
preview column is what `bifrost/internal/registry/registry.yaml` does.

| Variable | Needed to start? | Staging | Prod | Preview | Exists already? |
|---|---|---|---|---|---|
| `DATABASE_URL` | yes | SM `haruspex_staging_database_url` (`app_user`) | SM `haruspex_prod_database_url` | the preview's own Neon branch, as `app_user` | yes |
| `IDP_BASE_URL` | yes | env configmap: `http://identity.identity-staging.svc.cluster.local` | env configmap: `http://identity.identity-prod.svc.cluster.local` | `{{ internalUrl identity }}` | yes |
| `IDP_PUBLIC_URL` | yes | env configmap: `https://identity-staging.tailc06f30.ts.net` | env configmap: `https://identity.ethanswan.com` | `{{ url identity }}` | yes |
| `IDP_AUDIENCE` | **yes (new: the old app ran without it)** | env configmap: `ethanswan:haruspex` | env configmap: `ethanswan:haruspex` | inherited from staging | yes |
| `IDP_CLIENT_ID` | no (sign-in fails without it) | SM `haruspex_staging_idp_client_id` | SM `haruspex_prod_idp_client_id` | copied from staging's Secret | yes |
| `IDP_CLIENT_SECRET` | no (same) | SM `haruspex_staging_idp_client_secret` | SM `haruspex_prod_idp_client_secret` | copied from staging's Secret | yes |
| `JWT_SECRET` | no (impersonation and unsubscribe links fail) | SM `haruspex_staging_jwt_secret` | SM `haruspex_prod_jwt_secret` | copied from staging's Secret | yes |
| `APP_BASE_URL` | no | env configmap: `https://staging.haruspex.fyi` | env configmap: `https://haruspex.fyi` | `{{ url self }}` | yes |
| `MCP_RESOURCE_URL` | no (`/mcp` answers 503 without it) | env configmap: `https://staging.haruspex.fyi/mcp` | env configmap: `https://haruspex.fyi/mcp` | inherited from staging (so `/mcp` on a preview expects staging's audience, as before) | yes |
| `PUBSUB_TOPIC` | no (needed at first publish) | env configmap: `haruspex-events-staging` | env configmap: `haruspex-events-prod` | inherited from staging: previews send real notifications, as before | yes |
| `GCP_PROJECT_ID` | no (same) | base: `ethans-services` | base | base | yes |
| `ENV` | no (default `local`) | env configmap: `staging` | env configmap: `prod` | inherited: `staging` | yes |
| `NODE_ENV` | no | base and the image: `production` | same | same | yes |
| `SENTRY_DSN` | no (empty = off) | env configmap, the shared DSN | env configmap, same DSN | `""`: server-side Sentry off | yes |
| `SENTRY_ENABLED` | no | not set (on) | not set | not set | n/a |
| `SENTRY_TRACES_SAMPLE_RATE` | no | not set | not set | not set | n/a |
| `LOG_LEVEL` | no (default `info`) | not set | not set | not set | n/a |
| `PORT` | no (default 3000) | the image: `3000` | same | same | new, set in the Dockerfile |
| `WEB_DIST` | no (default `./web/dist`) | the image: `/app/web` | same | same | new, set in the Dockerfile |

The `migrate` initContainer reads only `DATABASE_URL`, from its own Secret
`haruspex-{env}-migrate-secrets` (SM `haruspex_{env}_migrate_database_url`, the
owner role on Neon's direct host). Unchanged. The app container still never
receives it; `k8s/manifests.test.ts` pins that.

Still in the manifests but read by nothing in the new image:

| Variable | Why it is still there |
|---|---|
| `K8S` (base configmap) | The Next image exits at start without it (it goes looking for `.env.prod`). Needed for as long as a Next image might run: before promotion, and after a rollback. |

Removed from the manifests on this branch:

| Variable | Why |
|---|---|
| `ARGON2_SALT` (env entry in both `deployment-patch.yaml`, and the object in both `secret-provider-class.yaml`) | Read by neither image: a leftover from local password sign-in. The Secret Manager secrets are untouched; see section 6. |

Build-time (Cloud Build to the Dockerfile):

| Build arg | Main build | Preview build | Comes from |
|---|---|---|---|
| `SENTRY_RELEASE` | `${SHORT_SHA}` | absent | Cloud Build. Becomes `main.release` in the Go binary and `VITE_SENTRY_RELEASE` in the bundle. |
| `SENTRY_AUTH_TOKEN` | secret | absent: no source maps are built or uploaded | SM `forecasting_sentry_auth_token` (old name kept on purpose). Exists. |
| `SENTRY_ORG`, `SENTRY_PROJECT` | `haruspex`, `haruspex-app` | absent | substitutions in `cloudbuild.yaml` |
| `SENTRY_VERBOSE` | `1` | absent | `cloudbuild.yaml` |
| `VITE_SENTRY_DSN` | not passed: the Dockerfile's default, the same public DSN the Next image baked in | same | the Dockerfile |
| `VITE_SENTRY_RELEASE` | not passed: defaults to `SENTRY_RELEASE` | absent | the Dockerfile |
| `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY` | **no longer passed** | n/a | SM `haruspex_server_actions_encryption_key`: now unused, see section 6 |

## 5. Other repositories

| Repository | Change needed | When |
|---|---|---|
| **bifrost** (`internal/registry/registry.yaml`, the `haruspex` entry) | None to make it work. `baseDir`, `stagingDir`, `migrate: ["node", "/app/migrate/index.js"]`, the Neon roles and the four `env` overrides all still hold; `SENTRY_DSN: ""` still turns server-side Sentry off (the Go server treats empty as off). Two comments in the entry describe Next ("All three of haruspex's Sentry configs read `process.env.SENTRY_DSN`", "haruspex's runner image carries neither kysely-ctl nor tsx") and should be reworded. | Comments: any time after the cutover |
| **identity** | None. The redirect URI is still `${APP_BASE_URL}/oauth/callback` (`api/internal/auth/oauth.go`), the client id and secret are the same secrets, the audience is still `ethanswan:haruspex`, and MCP still uses `haruspex:read` / `haruspex:write` against `MCP_RESOURCE_URL`. Nothing to register in either identity database. | n/a |
| **comms** | None, provided the Go notifier publishes the same four event types with the same envelope (`notes/notify.md`). Check one of each on staging. | n/a |
| **infra** (`__main__.py`) | Nothing before the cutover. Afterwards: delete `haruspex_server_actions_encryption_key` and its Cloud Build IAM grant (around lines 676 and 722-731); delete `haruspex_{staging,prod}_argon2_salt` and their grants (around lines 522, 533, 657, 667). The uptime check on `/api/health` needs no change. | After the cleanup in section 6, never before: a pod whose SecretProviderClass still lists a deleted secret cannot mount its volume and will not start. |
| **the fleet notes** (`ibormeith/.claude/CLAUDE.md`) | The haruspex line says "TypeScript/Next.js", and "haruspex has `/api/health` in Next.js". | After the cutover |

## 6. After a successful cutover (a separate pull request)

Do this only when rolling back to a Next image is no longer wanted.

- [ ] Delete the Next app: `app/`, `components/`, `hooks/`, `stories/`,
      `types/`, `tests/`, `proxy.ts`, `proxy.test.ts`, `instrumentation.ts`,
      `instrumentation-client.ts`, `sentry.*.config.ts`, `next.config.mjs`,
      `next-env.d.ts`, `postcss.config.mjs`, `components.json`,
      `STORYBOOK_SETUP.md`, and everything in `lib/` **except
      `lib/migrations/`**. (`DESIGN.md` has this in the cutover pull request
      itself; either works, but the old tests are the reference until then.)
- [ ] **Keep, because the image build needs them at these exact paths:**
      `migrations/`, `lib/migrations/{runner,check,manifest}.ts`,
      `scripts/build-migration-runner.ts`,
      `scripts/generate-migration-manifest.ts`, and in the root
      `package.json` the `build:migrate` script with `esbuild`, `kysely`, `pg`
      (and `kysely-ctl` for writing migrations). If they move (the design
      suggests `db/`), change together: the `migrate` stage and the
      `COPY migrations` line in the `Dockerfile`, the allow-list in
      `.dockerignore`, and the default path in `api/cmd/genmanifest`.
- [ ] Trim the root `package.json` to those dependencies. Until then the
      image's `migrate` stage runs `npm ci` over all of Next's dependencies
      (cached, and none of it reaches the final image, but slow when cold).
- [ ] Remove `K8S` from `k8s/haruspex-base/configmap.yaml`.
- [ ] Delete the secrets named under **infra** above, in infra, after this
      pull request has synced and the pods have restarted.
- [ ] Rewrite the README's migration and deployment sections and the
      repository's `CLAUDE.md` for the new layout.

## 7. Rolling back

**Prod:** in the bifrost UI, **Roll back** on haruspex, to the tag noted in
section 1. That re-points the same ArgoCD image override `bif promote` writes.
The old pods start under the current manifests, which still suit them (`K8S`
is still set). The schema is untouched: the old image's startup check finds
exactly the 47 migrations it expects, and its `migrate` initContainer reports
nothing to do.

**Staging:** it follows the newest build on `main`, so the image updater will
undo a manual rollback. Revert the cutover commit on `main` and let the build
redeploy it.

**What rolling back does to sessions:** expect everyone to sign in once more.
The cookies are the same shape, so a session may survive in either direction,
but identity's refresh tokens are single-use with reuse detection, and while
old and new pods overlap two of them can spend the same one, which revokes
that sign-in. Pages left open on the new frontend stop working against the old
server until reloaded.

**What a rollback cannot undo:** nothing in the database needs undoing, since
no migration ran. If a migration *was* added after the cutover, the old image
will refuse to start ("the database is ahead of this build") and rolling back
past that point means writing a down-migration first.

## 8. Not done yet

As found on 2026-11-28. Each is something the rewrite still lacks for
deployment, or something this document asserts that nobody has seen happen.

1. **The API is incomplete and `/mcp` is not registered.**
   `api/cmd/haruspex/routes.go` still lists `mcp.Register` under "Still to
   come". Until it is, `/mcp` and
   `/.well-known/oauth-protected-resource/mcp` return a JSON 404.
2. **The source-map upload has never run.** With no token the build is
   verified (no maps emitted, none in the image, none served). With a token,
   only the configuration was checked (`build.sourcemap` becomes `hidden` and
   the Sentry plugin is loaded); no upload was attempted, because that means
   contacting Sentry. The first main build is the test: if it fails, the
   image build fails, and nothing deploys.
3. **The Sentry token is a build arg, not a BuildKit secret.** That matches
   the old Dockerfile (which went further and made it an `ENV`). It is scoped
   to the `web` stage and is not in the final image, but `--secret` would keep
   it out of build history altogether.
4. **A page open across a later deploy can fail to load a route.** Route
   chunks are hashed files; after a deploy the old names are gone and the
   server answers 404 for them. Nothing in `web/src` handles
   `vite:preloadError` by reloading. This is the new form of the trap the
   server-action key existed for (`platform.md` T8).
5. **CI still checks the Next app.** `.github/workflows/pr-checks.yml` runs
   `npm run build` at the root and knows nothing of `api/` or `web/`: no
   `go test`, no `web` typecheck/lint/test, no check that
   `types.gen.ts` is current. (The image build does check the migration
   manifest.)
6. **The smoke suite is not retargeted** at the Go binary, and the server has
   no bind-address setting, which the e2e harness wanted (`LEDGER.md`).
7. **No rehearsal has happened.** The image has only run on a laptop against
   an empty database loaded from the test schema snapshot, with made-up
   identity URLs: no sign-in, no Pub/Sub, no real data.
8. **The image has only been built for arm64.** Cloud Build builds amd64.
   Nothing in the Dockerfile is architecture-specific, but it has not been
   seen to work there.
9. **Mixed pods during a rollout.** With two replicas, old and new pods share
   the Service for a few seconds, and the frontend of one cannot use the
   other. Accepted as a blip for this cutover; it also applies in miniature
   to every later deploy (see 4).
10. **Server-side Sentry is now on** in staging and prod (decision 48; in the
    old app it appears never to have run there). Expect server events where
    there were none. Panics only; no traces.
11. **Browser events are no longer tunnelled** through `/monitoring`
    (decision 42).
12. **The runtime image still carries `npm` and `yarn`** from `node:24-alpine`
    (about 167 MB of the image's 192 MB is that base). Node is needed only for
    the migration runner; porting the migrations to a Go tool (decision 6)
    would let the image be a few tens of megabytes.
13. **The README, the repository's `CLAUDE.md`, the factory's rules and the
    bifrost registry comments** still describe the Next app.
14. **The foundation's database tests** were recorded as never run
    (`notes/foundation.md`). The startup schema check was exercised by hand
    for this document (it refuses to start, exit 1, when one
    `kysely_migration` row is missing), but that is not the test suite.
