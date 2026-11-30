# Cutover: from the Next.js image to the Go image

**The cutover happened on 2026-11-29.** The pull request (#294) merged as
`fc5575a`, staging took the new image, and prod was promoted the same
evening. This file is kept as the record of how it was done; sections 1 to 7
are the checklist as it was used, and section 8 is what remains.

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
      `db/runner/manifest.ts` is out of step with `db/migrations/`.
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
     longer injected, which nothing reads. Removing it changes the pod spec,
     so prod's pods do a rolling restart on the old image. (This said "no
     pod restarts" until the day of the cutover; it was wrong.)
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
| `K8S` (base configmap) | Removed after the cutover. The Next image exits at start without it, so it was kept while a Next image might still run. |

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

## 6. After a successful cutover

Done:

- [x] The Next app is deleted and the schema tooling is in `db/` (this was
      folded into the cutover pull request itself).
- [x] The root `package.json` is the small tools package.
- [x] `K8S` is removed from `k8s/haruspex-base/configmap.yaml`. It existed
      only so a Next image could start, so **from this point rolling back
      to a Next image (`f4e3fcb`) needs that variable put back first.**
- [x] The README and `CLAUDE.md` describe the new layout.

Also done, in the infra repository (ethans-services-infra#84): the secrets
nothing reads any more (`haruspex_{staging,prod}_argon2_salt` and
`haruspex_server_actions_encryption_key`) are deleted with their access
grants.

## 7. Rolling back

**Prod:** in the bifrost UI, **Roll back** on haruspex, to the tag noted in
section 1. That re-points the same ArgoCD image override `bif promote` writes.
To go back to another Go image, that is all. To go back to the Next image
(`f4e3fcb`), `K8S: "1"` must first be restored in
`k8s/haruspex-base/configmap.yaml` and synced, or the old pods exit at start
(section 6). The schema is untouched: the old image's startup check finds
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

The cutover pull request merged on 2026-11-29 (`fc5575a`); staging took the
new image and prod stayed on `f4e3fcb` until promoted.

1. **Done on the first main build: the source-map upload works** (66 files
   uploaded for release `fc5575a`). That same build printed the Sentry token
   in its log, because it was passed as a build argument and BuildKit prints
   a command with its arguments filled in; it is also in that build's cache
   in the registry. The token is a build secret from the next build on, and
   **the token used on 2026-11-29 must be replaced in Sentry and in Secret
   Manager (`forecasting_sentry_auth_token`).**
2. **Mixed pods during a rollout.** With two replicas, old and new pods share
   the Service for a few seconds, and the frontend of one cannot use the
   other. Accepted as a blip.
3. **Server-side Sentry is now on** in staging and prod (decision 48).
   Expect server events where there were none. Panics only.
4. **Browser events are no longer tunnelled** through `/monitoring`
   (decision 42).
5. **The runtime image still carries `npm` and `yarn`** from `node:24-alpine`.
   Node is needed only for the migration runner.
6. **Not seen working anywhere real:** Pub/Sub publishing (one notification of
   each type on staging), a real MCP client, Sentry receiving a browser
   event and a server panic.
7. **Prod's database URL is Neon's pooled host.** Decision 68 is what makes
   that safe. The failure and the fix were reproduced against a local
   PgBouncer (`api/internal/db/pooler_test.go`), which is run by hand: CI
   has no pooler, so nothing guards it automatically.
8. **Follow-ups, none blocking:**
   - Build and check times, as worked on after the cutover (2026-11-30):
     - Pull request checks: 6 min 10 s to 3 min 18 s, by turning off
       Postgres's JIT in the test databases (the Go suite alone went from
       3 min 05 s to 1 min), running the smoke suite's spec files four at a
       time, and running the Go, frontend and tools jobs side by side.
     - Since then PR Checks also runs on main, so pull requests have a
       cache to restore. Before that every cache belonged to one pull
       request and none was ever reused.
     - Image build: 76 to 97 s warm, 156 s when a branch changes `go.mod`
       or the Dockerfile, 4 min 19 s cold. On trial: a zstd-compressed
       build cache (`cloudbuild.yaml`).
     - Considered and left: a larger build machine or runner, a separate
       cache for previews, reusing CI's binaries in the image build.
   - Certificate verification for the database connection (decision 72):
     try it on a preview before it merges, since every deploy's migration
     step uses this connection. It changes nothing for a connection string
     that says `sslmode=require`; see the decision.
   - Storybook was not carried over.
   - The two Docker-backed tests of the compiled migration runner were
     deleted with the old test harness.
   - The bifrost registry's comments (bifrost#91) and the fleet notes still
     describe Next.
   - Bundle size (decision 44).
   - The factory agent cannot add an API endpoint (`routes.json` is test
     data); decide whether that should change when the middle tier is
     loosened.
