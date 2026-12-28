# Decisions made during the rewrite

Written as they are made, for the owner to read afterwards. Each entry says
what was decided, why, and what it costs if it turns out wrong. Entries marked
**YOURS TO CONFIRM** are the ones worth discussing.

## Standing instructions from the owner (2026-11-28)

- Go backend, standalone lightweight frontend, both in this repository.
- Reimplement everything, with the existing app as the spec.
- Compatibility may be broken where it is purely an inconvenience.
- A hard cutover on 2026-11-29 or 11-30; both versions supported only briefly.
- Layout and setup are Claude's call.
- The owner was asleep while most of this was built; nothing was merged,
  promoted or deployed without him.

## Decisions

1. **Everything happens on the branch `go-rewrite`.** Nothing reaches `main`,
   so staging and production keep running the current app until the owner
   merges the cutover. *If wrong:* nothing; it is a branch.

2. **Layout: `api/` (Go module) and `web/` (the frontend), beside the old app.**
   The old Next app stays at the repository root until the cutover commit
   deletes it, so the old tests keep running as the reference while the new
   code is written. *If wrong:* a rename.

3. **Go libraries.** Standard-library `net/http` routing; `pgx` for Postgres;
   `goose` for migrations; `go-oidc` and `oauth2` for sign-in (the pattern
   bifrost uses); the official MCP Go SDK (v1.8.0); Google's Pub/Sub client;
   `sentry-go`; Testcontainers for database tests. Versions are pinned in
   `api/go.mod`. *If wrong:* each is behind an internal package and
   replaceable.

4. **Behaviour is ported, quirks included.** Where the inventories mark a
   quirk or an apparent bug, the new code reproduces it unless it falls under
   one of three allowed kinds of change (see `DESIGN.md`, "The rule for
   behaviour"). A rewrite that also fixes things cannot be checked against
   the original. Known bugs found on the way are listed at the end of this
   file for fixing afterwards. *If wrong:* each is a small change later.

5. **YOURS TO CONFIRM. One image and one origin: the Go binary serves the API
   and the built frontend.** You asked for a standalone frontend; it is one,
   as a codebase, a build and a test target, and it runs against mocks. But
   it ships inside the same image, under the same hostname, with the API at
   `/api/v1`. That avoids cross-origin setup, a second Deployment, a second
   tunnel route, and any window where the two are at different versions.
   *If wrong:* serving `web/dist` from a CDN or nginx later is a deploy
   change, not a code change.

6. **YOURS TO CONFIRM. The migrations and their Node runner are kept exactly
   as they are for the cutover.** The inventory found that the migration
   files cannot rebuild the database: the original tables predate them, and
   the only copy of that baseline is a test approximation that differs from
   production. Porting the history to a Go tool needs a schema dump from the
   real database, which means database credentials, which I will not fetch
   unattended. The schema does not change at the cutover, so the new image
   carries the existing `migrate` bundle and a Node runtime for it, and the
   Go app keeps the same fail-closed startup check against
   `kysely_migration`. *Cost:* the image is larger than a pure Go one, and
   schema changes are still written in TypeScript until this is revisited.

7. **Sessions keep their shape** (IdP access token in an httpOnly cookie,
   refresh token beside it, no server-side store), but every request now
   verifies the token fully, and parallel refreshes are collapsed. Readers
   sign in again once at the cutover. *If wrong:* a session store can be
   added behind the same cookie.

8. **YOURS TO CONFIRM. The user-facing API is `/api/v1` with the bearer
   tokens identity already issues for MCP,** same audience and the same two
   scopes, and it sees the "member" view as MCP does. That gave a public API
   with no new OAuth setup in identity. *If wrong:* a separate audience or
   scope for the REST API is a config and identity change.

9. **Owner fields come from the session, never the request.** The old
   `createForecast` took `user_id` from the caller and relied on row-level
   security, which let a site admin write forecasts in anyone's name. The
   API has no such field. *Cost:* if you ever used that deliberately, it is
   gone.

10. **No code generation on the Go side.** Plain `pgx` queries and
    hand-written handlers, with the frontend's types generated from the Go
    structs by a small program in the repo. `sqlc` and OpenAPI generators
    would add toolchains to a two-day job. *If wrong:* both can be adopted
    package by package later.

## Bugs found in the old app (not fixed here unless noted)

Collected from the inventories; each has a file and line there.

- Server-side Sentry appears to be off in staging and prod: the server
  config is only imported outside Kubernetes.
- `list_props` over MCP always returns an empty `options` list for choice props.
- The email preview and comms use different major versions of the markdown
  parser, so tables and heading levels render differently in the real mail.
- Sign-out clears only the access-token cookie; the refresh token and any
  impersonation cookie survive. (Fixed on 2026-12-01; see 36.)
- Parallel token refreshes can spend one single-use refresh token twice,
  which makes identity revoke the whole sign-in.
- Several updates and deletes report success when row-level security matched
  no rows.
- With `JWT_SECRET` unset, adding a member reports failure after the member
  was committed. With `APP_BASE_URL` unset, email links read `undefined/...`.

## Decisions made while writing the API contract (`API.md`)

11. **JSON names are snake_case everywhere.** Most already were, because the
    old components read view and table column names. Scores, admin stats and
    a few inputs were camelCase in the old TypeScript and are renamed;
    `API.md` §8 lists each one. *Cost:* a rename in the components that read
    them.

12. **Reads that used to succeed with "nothing" still do.** Looking up a
    prop, user or suggested prop that does not exist returns 200 with `null`,
    as the old operations did, not a 404. *If wrong:* a per-endpoint change.

13. **`createForecast`, `updateForecast` and `deleteProp` now require a
    session.** They had no sign-in check of their own and leaned on
    row-level security. They answer 401 with the wording the old proxy used.

14. **Two endpoints have no old operation behind them.** `GET /config`
    (environment name, identity's public URL, the MCP URL) and
    `GET /unsubscribe-preview` (checks an unsubscribe token without writing).
    The old pages read these while rendering on the server; a browser cannot.

15. **Bearer tokens get the "member" view everywhere.** *(Changed after a
    security review; this was first built the other way and marked for you
    to confirm.)* In the old app only four reads had a member view, so the
    first version let a site admin's bearer token read private competitions
    and other people's personal props through the other endpoints, as a
    site admin's browser session can. A bearer token now sees only
    competitions its user is a member of and personal props it owns, on
    every read and before every write, and a hidden prop looks exactly like
    a missing one. Browser sessions are unchanged. *Cost:* a site admin
    cannot administer other people's private competitions through the API,
    only through the site.

16. **Bearer requests are exempt from the same-origin check,** since a
    non-browser client sends no `Origin`. They cannot start impersonation or
    sign out. Cookie requests are checked as designed.

17. **Sign-out is `POST /api/v1/logout`** and kept the old behaviour of
    clearing only the access-token cookie. (Listed above as a bug to fix
    afterwards; reproduced at first, fixed on 2026-12-01, see 36.)

18. **Sorting takes `sort=<key>&order=asc|desc` from an allow-list.** The old
    operations accepted a raw ordering expression from the caller. No page
    used it, so the allowed keys are a judgement.

## Decisions made while porting the rules

19. **Text limits count as JavaScript counted them** (UTF-16 units, and
    JavaScript's notion of whitespace for trimming), so the carried-over
    browser forms and the server can never disagree about a length. An emoji
    counts as two.

20. **Deadlines compare at whole milliseconds,** as the old driver and
    `new Date()` did. The `<=` boundary is kept: a forecast at exactly the
    deadline is refused.

21. **Three unreachable edge cases behave differently, all in the safe
    direction.** A return path of the form `blob:https://…` now goes to `/`
    (the old function returned an absolute URL where a path was promised);
    a non-http base URL goes to `/`; and the calibration maths no longer
    throws on a bin count below one.

22. **An announcement button linking to an internationalised host name**
    (`https://bücher.example/`) is refused with the usual message, where the
    old code accepted it. Supporting it needs one extra library call in the
    operation; not done yet. *Cost:* none unless you link to such a host.

## Decisions made while scaffolding the frontend

23. **The login redirect is encoded once.** The old double encoding was an
    artefact of Next's middleware.

24. **A signed-out reader who submits a form sees "You've been signed out.
    Sign in again to send this."** and stays on the page with their input,
    whichever endpoint refused. Same words as before.

25. **An unknown URL sends a signed-out visitor to the login page** and shows
    a signed-in one the 404 sheet, as the old proxy did.

26. **The environment banner appears a moment after first paint,** once the
    browser has asked the server which environment this is. One image serves
    every environment, so it cannot be built in.

27. **Dates arrive as text and are turned into dates in one place,** the API
    client, by member name. Components keep receiving real dates, as they did.

28. **Not yet wired, and the UI currently overstates it:** the two error
    sheets say "The failure has been reported." Browser Sentry and the bug
    report button are stubbed until that task is done.

## Decisions made while porting the pages

29. **Quirks were reproduced, not fixed.** Among them: a site admin who is
    not a member of a private competition is refused its pages; upcoming
    seasons are hidden from admins on the dashboard but not on the
    competitions list; the user-scores page and the new-prop page skip the
    competition access check the other competition pages make, so a site
    admin can open the new-prop form of an upcoming public competition; the
    empty personal-props list says "…in this competition". Each is how the
    app behaves today.

30. **A reader without the personal-props flag sees "Not available"** even
    when the flag could not be read, where the old page showed an error.

31. **The "Not signed in" sheets some pages had are gone,** because the
    access guard sends a signed-out reader to the login page first.

## Decisions made while building sign-in and sessions

32. **`IDP_AUDIENCE` is now required.** Unset, the old app accepted any other
    app's token as a haruspex session. The new one refuses to start a
    session without it. It is set in both environments today, so nothing
    changes in practice.

33. **Session tokens must be ES256 and must carry an expiry and a subject.**
    The old check accepted whatever the key allowed, and a token with no
    expiry never expired.

34. **Parallel token refreshes are collapsed, and the result is remembered
    for 10 seconds.** identity's refresh tokens are single-use, and spending
    one twice revokes the whole sign-in; the old app could do that under
    parallel requests. Now one refresh happens per process, and a late
    request from the same browser gets the same new cookies. A review
    pointed out that remembering the result also meant answering anyone who
    presented the spent refresh token, so the memory was cut from 60 seconds
    to 10 and is shared only with a request that also presents the same
    expiring access-token cookie. Two replicas can still race each other, as
    before.

35. **The server never redirects a request to the login page.** The API
    answers 401 and the frontend redirects. A token with under a minute left
    and no refresh token works until it actually expires.

36. **Reproduced on purpose, each one a known weakness to revisit:** sign-out
    clears only the access-token cookie (fixed since; see below); the callback updates a deactivated
    user's profile before refusing them (issue 253); the temporary sign-in
    cookies are cleared only on success; stopping impersonation has no
    authorization check; a bad impersonation cookie is ignored, not cleared.
    One of these was NOT reproduced after a review: a user who becomes an
    admin while an impersonation cookie for them is still valid is no longer
    impersonated.

    **The sign-out weakness was fixed on 2026-12-01.** The surviving refresh
    token was not inert, as had been thought: a request with an unreadable
    `token` cookie counts as near expiry (`tokenNearExpiry`, ported on
    purpose and unchanged), so any such request after sign-out would spend
    the refresh token and could sign the previous reader back in. Sign-out
    now expires `token`, `refresh_token`, `impersonate` and
    `refresh_backoff`, so an admin who signs out also stops impersonating.

    Two smaller changes close the window around it. The sign-out request
    itself never refreshes (the middleware skips it), because a refresh
    there spends the refresh token for nothing, and a concurrent request
    that shared its result could set the cookies again after sign-out had
    cleared them. And the frontend cancels its in-flight queries before it
    sends sign-out, so none of their responses lands afterwards. Sign-out
    still does not contact identity, so identity's own session lives on and
    "Continue" on the login page can sign straight back in while it does.

37. **Code exchange and userinfo calls now time out after 15 seconds.** The
    old ones had no timeout.

## Decisions made while building notifications

38. **Adding a member can no longer fail because of the notification.** The
    old code read the newcomer's mail preference inside the same transaction
    and could fail the add if that read failed, or if `JWT_SECRET` was unset
    after the member was already committed. The notice is now sent after the
    commit and any failure is only logged. Sending the one-to-one email
    still reports a publish failure, as before.

39. **Unsubscribe links in mail already sent keep working.** The token is
    reproduced byte for byte, including the old parser's leniencies.

40. **With `APP_BASE_URL` unset, mail links are root-relative,** not the
    literal `undefined/...` the old code produced. Both are wrong; the
    variable is set in every environment.

41. **The outgoing message's JSON keys are in a fixed order.** The content is
    the same; comms reads it by name.

## Decisions made while wiring browser error reporting

42. **Browser events go straight to Sentry.** The old app tunnelled them
    through its own `/monitoring` route, a Next feature. *Cost:* an ad
    blocker may now drop them. A tunnel in the Go server is a small
    follow-up if that matters.

43. **Source maps are uploaded by a stage of the image build that runs no
    frontend code,** not by a bundler plugin. The frontend build runs code
    the factory may merge unread, so it must never hold the Sentry token.
    The upload itself has not yet been seen to work (CUTOVER.md, section 8).

44. **The frontend's main bundle grew to about 290 kB gzipped** with Sentry,
    replay and tracing in it. Splitting it is a follow-up.

45. **Server-side Sentry in Go is not initialised yet.** The old app's
    server-side Sentry appears to have been off in staging and prod anyway
    (see the bug list above).

## Decisions made while building the first operations

46. **A request that leaves out a required field, or sends `null` where null
    is not allowed, is refused as an invalid body (400).** The old server
    actions let such input reach the database and answered with that
    operation's generic database error. Without this, `{"name": null}` would
    have created a competition with an empty name.

47. **Reproduced on purpose, in competitions and members:** a site admin can
    add members to any private competition but cannot remove them or change
    roles unless they are themselves a member-admin; the last-admin guard
    only stops a sole admin removing *themselves*; a duplicate competition
    name is a generic database error; leaving a date out on create stores the
    Unix epoch as the open date. Each is pinned by a test carried over from
    the old suite.

48. **Server-side Sentry is now on,** reporting panics only, when
    `SENTRY_DSN` is set. It was effectively off in the old app. Ordinary
    500 responses are logged but not sent to Sentry yet.

## Decisions made while building props, forecasts and resolutions

49. **Three things the old code "handled" turned out to be unreachable or
    missing in the database,** and are reproduced as found, not fixed:
    - A forecast's probability has no range check in the database, so 1.5
      or -0.25 is stored. The browser form limits it; the API does not.
      **Worth fixing soon**, with a CHECK constraint or a validation rule.
    - "A proposition with this text already exists" can never appear: there
      is no unique constraint on a prop's text.
    - A prop that has a forecast or a resolution cannot be deleted; it fails
      with a generic database error, because those rows do not cascade.

50. **Reproduced on purpose in this area:** a site admin can edit anyone's
    forecast; a forecast on a prop the caller cannot see skips its checks
    and fails at the database; editing a prop the caller may not edit
    "succeeds" without changing anything; the prop list never includes a
    choice prop's options (the MCP bug noted above); overwriting a
    resolution keeps the original resolver.

51. **A request that repeats a single-valued query parameter is refused,**
    as is a non-positive `limit`. The old code had no query strings.

## Changed after a security review of props and forecasts

52. **A binary forecast must be a finite number from 0 to 1.** The old
    server stored whatever it was sent; only the browser form limited it.
    Entry 49's first bullet is therefore fixed in the API. The database
    still has no CHECK constraint; adding one needs a migration and a look
    at existing rows, and is a follow-up.

53. **YOURS TO CONFIRM. Forecasting on a settled prop is refused.** The old
    code checked only the deadline, so a prop resolved or voided before its
    deadline could still be forecast on by someone who knew the outcome.
    The API now answers "This prop has been resolved; forecasts are closed".
    This matches what you decided for issue 251 (a resolved prop is not
    open), but it is a rule change, not a port. A resolution racing a
    forecast is not closed by this; that needs a lock in the database.

## The owner's decisions on the factory (2026-11-28, evening)

54. **The factory must keep working across the cutover,** and the new layout
    should let its rules loosen. Decided with the owner:

    | Tier | What | Rule |
    |---|---|---|
    | Merges unread | All of `web/`, and `api/internal/rules` | From day one |
    | Waits for the owner | `api/internal/{ops,store,api}` | For now; **the plan is to loosen this later** |
    | Agent cannot touch | `auth`, `db`, `httpx`, the MCP gate, migrations, deploy config, CI | Blocked by the guard |

    The case for loosening the middle tier later: every operation has a
    caller-matrix test the agent may not edit, so a change that weakens an
    access check fails a test it cannot touch.

55. **Integration tests between the two halves are required for that,** in
    three layers, all run on every pull request whichever half it touches:
    types generated from Go with a CI check; the browser smoke suite against
    the real server, extended to cover every write flow; and a new check
    that the frontend's mock responses have the same shape as the real
    server's.

56. **The member view now covers competitions and members too.** For an API
    token, a private competition its user is not in answers exactly as one
    that does not exist: reading it, its roster and counts, and every write.
    A site admin's token keeps its powers over public competitions and
    private ones it belongs to, and can still create competitions. One
    consequence worth knowing: asking who is eligible to join a hidden
    competition returns the whole user directory, because that is what an
    unknown id returns and anything else would reveal who its members are.

## Changed after a security review of MCP and the last operations

57. **Every MCP tool checks its own scope at the point it runs.** As first
    written, a token with only the write scope could run read tools by
    sending the tool name in two letter-cases, or extra data after the
    request, because the check in front of the MCP library read the body
    differently from the library. Read tools now refuse with "This needs the
    haruspex:read scope. Reconnect and grant it."

58. **MCP input is bounded:** 1,000 items in a list argument, 100 reported
    validation problems, 8 KiB of error text, 50 calls in one request. The
    old server had none of these limits.

59. **A user can no longer change their email through the API.** The old
    operation allowed it with no verification, but nothing on the site
    called it. Email is set only from the identity provider at sign-in.

60. **YOURS TO CONFIRM. An admin who deactivates their own account gets
    their updated record back.** In the old app the change was saved and
    then an error was returned, because re-reading the record checked a
    session that had just been ended. The old test hid this.

61. **Three requests that used to act when a field was missing are now
    refused as invalid:** an announcement with no "test" flag (it went to
    everyone), a set-active request with no value (it deactivated the user),
    and a suggestion status update with nothing in it.

## The owner's answers on 2026-11-29

Entries 5, 6, 8, 53 and 60 are confirmed as built.

62. **A request body has one reading.** A body whose member names repeat,
    or differ only by letter case, is refused as invalid. The JSON decoder
    matches names ignoring case and lets a later one win, so the checks for
    "required" and "may not be null" could be passed with one spelling and
    undone with another. Three answers change as a result: a profile update
    sending `Name` or `NAME` gets "Invalid request body" where it used to
    get "You cannot update the following fields: NAME"; a forecast update
    sending `Forecast` gets 400 where it used to get 403; and an `email`
    member of any type in a profile update is refused by name.

63. **Frontend changes from the factory merge to staging unread, and the
    browser is told what a page may reach.** The API decides again who may
    do what, so a frontend change cannot give anyone a power they lack, but
    it runs with the session of whoever opens the page. The server now
    sends a content security policy: scripts from this site only; requests
    to this site and Sentry only; images from this site and identity's
    avatar bucket only. The outside hosts come from `CSP_IMG_SRC` and
    `CSP_CONNECT_SRC` in each environment's configmap. `CSP_IMG_SRC` must
    equal identity's `STORAGE_PUBLIC_URL` for that environment, or avatars
    stop loading. What this does not stop: an unread frontend change acting
    as the reader through the API. That reaches staging only, and is listed
    as unread at promotion.

64. **The pure rules merge unread, except the ones that decide access.**
    Scoring, deadlines and validation are pinned by tests the agent cannot
    edit. Prop write access and the sign-in return path always wait, as
    does any rules file that imports something able to reach outside a
    function, keeps state, or could change how its package's tests run.

65. **The MCP package is off-limits to the factory agent** for now, because
    the token gate lives in it. An issue about an MCP tool goes to a person.

66. **Every dependency bump may merge without the owner once checks pass:**
    npm or Go, patch, minor or major. This replaces the minor-and-patch
    rule. The week's cooldown before a version is proposed stays.

67. **The frontend's stand-in server (`web/src/mocks`) is editable by the
    agent,** because the smoke suite compares its answers with the real
    server's. Its tests are still tests.

## Changed after a review of the whole backend (2026-11-29)

68. **Every query is sent in one round trip, with no prepared statement.**
    The pool first used a describe-then-execute mode on Neon's pooled host,
    which is two round trips; the pooler can hand the connection to another
    client between them, so any query outside a transaction, including the
    user lookup on every request, could fail at random. The old app's
    driver sent each query in one round trip, and so does this now, on
    every host, so the tests run in the mode production does. Reproduced
    afterwards against PgBouncer in transaction mode
    (`api/internal/db/pooler_test.go`, run by hand): of 3,000 queries, 1,407
    failed in the old mode and none in the new one.

69. **A token cannot read the admin stats,** even a site admin's: the page
    counts every private competition, which a token never sees. The site
    itself is unchanged.

70. **The server lets go of slow and silent connections** (a minute to send
    a request, two minutes idle), waits five seconds at most to reach the
    database, and gives courtesy mail ten seconds to publish.

71. **When the database cannot say whose session a valid token is, the
    request fails.** The old code carried on as nobody, so a signed-in
    reader was shown the signed-out view of what they asked for: found in
    the rehearsal as "Competition not found" on a private competition.

72. **The database's certificate is verified.** **YOURS TO CONFIRM.** The
    server and the migration runner (and kysely-ctl) used TLS without
    checking the certificate, as the old app did, and turned TLS off for any
    connection string containing "localhost" anywhere, a password included.
    Now, when the string names no `sslmode`, a host of `localhost`,
    `127.0.0.1` or `::1`, read from the parsed string, gets no TLS, and any
    other host must present a certificate the trust store accepts for its
    name: `sslmode=verify-full` in pgx, against the image's CA bundle
    (already in `node:24-alpine`; the build now fails without it), and
    `rejectUnauthorized: true` in node-postgres, against Node's own CAs.
    Neon's pooled and direct hosts both serve publicly trusted certificates
    for their names. A string that names an `sslmode` is still taken at its
    word, which is the way out (`disable`; `require` for the server,
    `no-verify` for the runner) and also the catch: Neon's own strings say
    `sslmode=require`, which in pgx is TLS *without* verification. If the
    Secret Manager URLs, or bifrost's, which come from Neon's API, carry it,
    the server is no more verified than before until it is dropped or made
    `verify-full`. node-postgres 8 already reads `require` as `verify-full`
    (pg 9 will not, and `db/runner/ssl.test.ts` fails when that lands).
    **Try it on a preview before prod:** every deploy's `migrate`
    initContainer opens this connection before the server starts, so a
    certificate the pod cannot verify leaves each new pod in `Init`.
    *If wrong:* a deploy that does not come up while the old pods keep
    serving; put the way out in the secret, or revert this.

73. **Events are published to Pub/Sub with a plain HTTPS request, not
    Google's client library.** Publishing is one authenticated POST. The
    library is built on gRPC and brought in the generated client for every
    Google API: about 850 MB of module source and 330 MB of compiled output
    that every image build downloaded before compiling this server, for one
    request in one file (`api/internal/notify/publish.go`). What is sent is
    unchanged: one message whose data is the event's JSON, no attributes, no
    ordering key. Credentials are still ambient (workload identity in the
    cluster), found by `golang.org/x/oauth2/google`. Transient failures are
    retried twice; a retry after a lost answer can publish an event twice,
    as the library could.

## Added after the cutover (2026-12)

74. **Every request and every query has a time limit.** Decision 70 bounded
    connections but nothing bounded the work: with ten connections in the
    pool, ten slow or lock-blocked queries made every other request wait
    without limit, while `/api/health`, which touches no database, stayed
    green. Now every transaction `WithRLS` opens sets, in the same first
    statement as the acting user and transaction-local (Neon's pooler keeps
    no session state), `statement_timeout` 15 s,
    `idle_in_transaction_session_timeout` 10 s, `lock_timeout` 5 s and
    `jit_above_cost` 1,000,000, the last until now set only by hand on the
    role (`db.DefaultLimits`, `api/internal/db/db.go`, says why each). Every
    request to `/api/v1` and to `/mcp` gets a 30 s context deadline
    (`requestTimeout`, `api/cmd/haruspex/server.go`), which also ends
    queries on the bare pool, where no transaction carries a
    `statement_timeout`, and waits for a free connection. `/mcp` is served
    stateless, so it has no long-lived stream to cut. Sign-in (`/oauth/`),
    the one-click unsubscribe and the frontend's files get no deadline. A
    timeout is the operation's ordinary 500 with its existing message; only
    the log line differs, saying it timed out and which limit did it
    (`db.TimeoutOf`). The session refresh still runs detached from the
    request, as before. **`WriteTimeout` stays unset**: the deadline already
    bounds the handlers that do work, and a write timeout would also cut a
    slow download of the frontend's files and drop a late response without
    a word instead of the 500. *If wrong:* a legitimate request that takes
    longer than these (a very large benchmark import over a slow link to
    the database, an announcement to many readers while Pub/Sub is slow)
    fails with its usual 500, and the log says it timed out; raise the one
    limit named.

75. **E26's `limit` is at most 100, and E20 needs a filter.** The
    limit had no upper bound, so
    `GET /forecasts/recently-resolved?limit=2147483647` was accepted. The
    site asks for 4; a larger value is the generic 400 "Invalid request
    parameters", as a non-positive one already was. The mock models the
    refusal and the mock-truth check asks for it. Likewise `GET /forecasts`
    (E20) with none of `user_id`, `competition_id` and `prop_id` returned
    every forecast the caller could see; it is now the same 400, checked
    after the parameters' types and the sort key. `competition_id=null`
    counts as given; `resolution` and `sort` alone do not. The site and the
    MCP tools always pass one. The check is in the handler, so
    `ops.ListForecasts` still accepts no filter. *If wrong:* a script that
    listed everything with a bearer token must ask by competition or user.

76. **app_user holds only what the server's SQL needs, and only the
    migrations grant it.** Before, a script run by hand gave it DML on every
    table plus default privileges covering every future table, so it could
    make a site admin (`users` has no row-level security), write
    `kysely_migration`, and move a forecast to another prop. Migration
    `1796860800000_least-privilege-app-user` revokes all of that and grants
    table by table, UPDATE per column; later tables grant in their own
    migrations; the test databases create the role before migrating and
    grant nothing, so every suite runs with production's privileges. It
    refuses to finish if a key refusal still does not hold (a grant to
    PUBLIC or through another role), which stalls the deploy with the old
    pods serving rather than reporting success. `INSERT (is_admin)` on
    `users` was kept until the sign-up INSERT stopped naming the column and
    prod ran that image; `1797033600000_revoke-is-admin-insert` then took it
    away and set the column's default to `false`. *If wrong:* an operation fails with "permission denied" in
    staging; the fix is a migration granting the missing privilege.

77. **The server refuses to start as a role that row-level security does
    not apply to.** Next to the schema check, `db.CheckRole`
    (`api/internal/db/role.go`) reads `current_user` and fails when it is a
    superuser, has `BYPASSRLS`, or owns a table with row-level security,
    directly or through membership it inherits (`pg_has_role(current_user,
    relowner, 'USAGE')`, which is how Postgres itself decides "owner" here).
    Nothing checked this before: the app's and the migrations'
    connection strings both arrive as `DATABASE_URL`, are set by hand, and
    a swap would have turned every policy off with no error anywhere.
    Owning a `v_` view is not a failure: every view over a table with
    policies is `security_invoker`, so the policies apply to the reader
    whoever owns the view, and a view that were not would apply them as its
    owner, which is then this same role. Membership in the owner without
    `INHERIT` passes, since the app never `SET ROLE`s. *If wrong:* a deploy
    whose new pods exit 1 while the old ones keep serving; the message names
    the role and each reason.

78. **Sign-in uses neither `go-oidc` nor `oauth2`, and `go-oidc` is gone
    from `go.mod`.** Decision 3 named both for
    sign-in, but `internal/auth` was written on `net/http` and `go-jose`
    (the token exchange, refresh and key fetching are plain HTTP requests),
    and the two libraries stayed in `go.mod` only through
    `internal/deps/deps.go`, a placeholder behind a build tag that was never
    set. That file is deleted. `golang.org/x/oauth2` stays, for a different
    job: `golang.org/x/oauth2/google` finds the Pub/Sub credentials (73).
    *If wrong:* `go get github.com/coreos/go-oidc/v3` brings it back.

79. **identity's signing keys are kept through an outage, for an hour.**
    The key set was ported with jose's timings (decision 4): fetched keys
    are used for 10 minutes, and when the refetch then failed, the set was
    dropped and every signed-in request answered 503, with every request
    trying the fetch again. So an identity restart or outage longer than
    what was left of the 10 minutes took haruspex down for signed-in
    readers, though the keys in hand would still have verified their
    tokens. Now a failed refetch keeps the last good set for an hour past
    its 10 minutes (`jwksStaleGrace` in `api/internal/auth/jwks.go`), and
    while it is in use identity is asked again in the background at most
    every 30 seconds, so no request waits on an identity that is down.
    Both the switch to the old set and the recovery are logged at warn, and
    the end of the hour at error. An hour because identity's access tokens
    live an hour: by then every token that existed when identity went away
    has expired, and identity issues none while it is down, so a longer
    grace serves nobody. It is also the bound on the cost: a key identity
    has rotated out and revoked is honoured for at most 70 minutes after the
    last successful fetch, and only while the fetch keeps failing. Unchanged:
    the first refetch after the 10 minutes is still made while the request
    waits; an unknown `kid` still triggers a refetch at most once per 30
    seconds (and while the old set is in use, it is an outage, 503, not a
    verdict); with no set ever fetched, or after the hour, every request
    waits on one shared fetch and answers 503 when it fails, as before; and
    a token is still refused (401) only for something wrong with the token.
    *If wrong:* shorten or zero `jwksStaleGrace`.

80. **A production server refuses to start without `APP_BASE_URL` and a
    `JWT_SECRET` of at least 32 bytes.** Without `APP_BASE_URL`, sign-in
    built its redirect URI and mail links from the request's `Host` header;
    without `JWT_SECRET`, impersonation and unsubscribe links fail, and a
    short one is a weak key for both. When `NODE_ENV=production`, which the
    image sets for every container, `config.Load` lists these with its other
    problems and the server exits 1 (`config.ProductionProblems`). Outside
    production both stay optional. Staging and prod set both; a bifrost
    preview gets `APP_BASE_URL` from bifrost's registry (`{{ url self }}`)
    and `JWT_SECRET` from its copy of staging's Secret, which is in the
    container's `envFrom`. The fleet makes its secrets with
    `secrets.token_urlsafe(32)`, 43 characters; a deployed secret shorter
    than 32 bytes stalls the rollout (the old pods keep serving) until it is
    replaced, which signs out impersonation sessions and invalidates
    unsubscribe links in mail already sent. The smoke suite's server runs in
    production mode, so its secret was lengthened.
    *If wrong:* drop the append in `config.load`.

81. **A renewal must be earned, and there are only so many of them.** Any
    visitor could make the server renew a session: a `refresh_token` cookie
    with a missing or unreadable `token` cookie counted as near expiry, and
    every distinct made-up value started a new exchange, each a write to
    `browser_refresh_claims`, a call to identity's token endpoint with the
    client secret, and a second write, on a ten-connection pool. The
    `refresh_backoff` cookie that spaces out failures lives in the client, so
    an attacker never sends it. Now (`api/internal/auth/renewal_guard.go`,
    `refresh.go`):

    - **A renewal needs a token identity signed.** The `token` cookie must
      carry identity's ES256 signature for this app's audience (issuer,
      audience, not an MCP token, a subject, as `ValidateSession` checks),
      ignoring its expiry, provided it expired no more than 30 days ago: the
      two cookies are written together for 30 days, so a real session always
      has one. That costs no database call and no call to identity beyond
      the cached key set. A token that is not a JWT, forged, unsigned, for
      another app, or signed by a key identity no longer publishes is not
      renewed; the request is judged on the token as it stands, which means
      anonymous, and the web client is not sent a 428. This reverses the
      ported quirk "a `token` cookie that is not a JWT at all triggers a
      refresh" (its test in `refresh_test.go` now says the opposite).
    - **A `refresh_token` cookie alone still renews, until 2027-01-15, from a
      small allowance.** Before #347 (merged 2026-12-09 UTC) the `token`
      cookie lived only as long as the access token, an hour, beside a
      30-day `refresh_token` cookie. Every reader not seen since #347 reached
      prod holds a refresh token alone, and being strict would sign each of
      them out once on their return. #347 began renewing those, so for now
      they still are, from a per-process allowance of 30 at once, refilled at
      one every two seconds. Nothing written since leaves a refresh token
      alone; by 2027-01-15 every such cookie, and the refresh token in it,
      has expired, **provided #347 reached prod by 2026-12-16**. If it went
      later, move `lonePairsAcceptedUntil` (`refresh.go`) to 30 days after
      the promotion. After the date a lone refresh token is never renewed.
    - **Keys unreachable: renewal goes ahead,** from the same allowance, as
      it did before this check existed. An outage at identity must not sign
      everyone out.
    - **A ceiling, whatever proves itself.** Each process runs at most 16
      exchanges at once (requests joining one already running are not
      counted); a verified subject may start exchanges for at most 6
      distinct refresh tokens in 10 minutes (one browser presents one per
      access token); and a refresh token identity refused is answered
      "rejected" from memory for 15 minutes, whatever access token comes with
      it, since a refused grant never comes back. A request a limit turns
      away is treated as a failed exchange: the backoff cookie is set, a
      still-valid token keeps working, and an expired one gets the 503 that
      tells the browser to retry. No new message. Refusals are logged at
      most once a minute, with a count. The bookkeeping expires entries from
      a heap instead of scanning every remembered exchange on each call.
    - **No limit per client address:** behind Cloudflare Tunnel and the
      ingress the server has no address it can trust.

    *Who loses:* anyone whose `token` cookie is gone or unreadable while the
    refresh cookie lives, after 2027-01-15 (no legitimate way to get there
    is known since #347); everyone with an expired token on the day identity
    changes its signing key, since identity publishes only the current key
    (they sign in again, one click while identity's own session lives); and
    a reader whose subject has used up its 6 refresh tokens in 10 minutes,
    which takes holding one of their access tokens.

    *Still open:* before 2027-01-15, about 30 exchanges a minute per replica
    for anyone, plus 30 at once; after it, 6 per 10 minutes per account an
    attacker holds, each account needing a real sign-in. An attacker who
    spends the allowance also starves real lone-cookie readers, who get 503s
    until it refills.

82. **An announcement, once publishing, runs to the end, says who it
    missed, and gives every event an id.** The fan-out (one publish per
    recipient, eight at a time) used to run on the request's context, so a
    browser that went away, or a request deadline, cancelled the publishes
    not yet made, and the log kept only counts. The one retry was to send
    the announcement again to everyone. Now:
    - It publishes on a context detached from the request
      (`context.WithoutCancel`) under a deadline of its own: a publish's
      worst case (three ten-second attempts and the waits between, 31
      seconds) for each round of eight, capped at two minutes. The request
      still waits for it, so the counts the admin sees are always the final
      ones and the response is unchanged; a request that ends first is
      noted on the summary line (`requestEnded`), which is then the only
      record of the counts.
    - The HTTP server's graceful shutdown waits for it as for any request in
      flight (up to twenty seconds). After that `ops.Service.Wait` calls
      `notify.Notifier.Drain`, which allows five seconds more and then
      cancels it, so every recipient not reached is logged as a failure
      rather than lost with the process. Only a kill the process cannot
      see (the pod's thirty seconds running out, the node going) loses
      the tail, and then the start line below says who was meant to get it.
    - The log says who: a start line listing every recipient's user id,
      one error line per failed publish with the user id, correlation id
      and event id, a success line per publish with the user id and event
      id, and a summary with the counts (a warning when any failed). Never
      an address, a subject or a body. The same failure line, with user id
      and event id, now comes from `competition.prop_added`,
      `competition.member_added` and `admin.manual_email`, whose timing is
      unchanged: the two competition notices already ran detached, under
      `ops.Service.after`'s ten seconds.
    - Every event carries `event_id`, a version-5 UUID of the correlation
      id and the recipient's user id: the same action's mail to the same
      reader always has the same id, so a consumer can recognise a second
      copy. It is a new member of the message's JSON (the goldens in
      `notify/testdata` changed by that member only). comms on `main`
      ignores it: its `BaseEvent` is a TypeScript interface over
      `JSON.parse`, with no runtime validation, so an unknown member is
      neither refused nor read. Deduplication needs comms to pass it to
      Resend as the send's idempotency key.

    To find who an announcement missed: filter the server's log on its
    `correlationId` and take the `userId` of each "Failed to publish
    admin.announcement event" line; if the summary line ("Announcement
    queued") is absent, the process died mid-send, and the missed are the
    start line's `userIds` less those of the "Published event" lines.
    Re-sending to just those is not built: it needs either a record of who
    was queued (a table) or comms deduplicating on `event_id`, plus a way
    to ask for it in the request.

83. **A missing or null member inside a request body is refused, as one at
    the top is.** The decoder checked required members and nulls at the top
    level only, so an object inside the body was decoded by `encoding/json`
    alone, which leaves an absent or null member at its zero value. An E23
    item `{"option_id": 5}` was saved as probability 0 (always for a
    pick-several prop; for a pick-one prop whenever the other values summed
    to 1), and an E27 item without `outcome` resolved that option as
    `false`, with no error. The site's own forms always send both members;
    API clients and bearer-token scripts were exposed. MCP was not: its input
    schemas already refuse a missing or null `outcome`, and no tool records
    a forecast. Now `decodeBody` holds every object in the body that is
    decoded into a struct to the same two rules, and refuses a `null` element
    of an array of such objects, with §1.4's 400 "Invalid request body": the
    contract already listed these members as required ("both req"), and that
    is the answer it gives for a missing required member. No message was
    added and no type changed, so `types.gen.ts` is untouched. Inputs that
    were already refused, under another message, now get the generic one: an
    item without `option_id` in E23 or E27 ("Unknown option 0; Missing ...
    for option N"), an E19 label without `text` (the field error "Options
    cannot be blank") or `id` ("Options cannot be added or removed; ..."), and
    a benchmark row without `prop_id` ("Row N (prop 0): invalid prop ID") or
    an option without `option_id`. A benchmark option without `probability`
    is the one exception: it keeps "Row N (prop P): missing option
    probability", absent or `null`, because an admin pasting a long import
    needs to be told which row is wrong (the member is `omitempty` with
    `ts:"required"`, so the client's type is unchanged). Making the members
    pointers was rejected: it would have made the generated TypeScript
    nullable, or needed a tag to hide that, for each type, and left the next
    nested type to be found the same way.

84. **Removing a member and changing a role lock the competition's
    membership first.** The last-admin guard counted the admins and then
    wrote, in one transaction but with no lock, so two admins of a
    two-admin private competition who both left, or both stepped down, at
    the same moment each counted two and both succeeded, leaving a private
    competition nobody could manage. Two admins removing (or demoting) each
    other at once did the same without any count. E12 and E13 now take a
    transaction-scoped advisory lock keyed on the competition
    (`pg_advisory_xact_lock(0x48525350, competition_id)`) before reading the
    caller's own role, so the second waits for the first to commit and then
    reads what it wrote: it is refused as the last admin ("Cannot remove the
    last admin from a competition", "Cannot demote the last admin") or as no
    longer an admin ("Only competition admins can remove members" / "... can
    update roles"). An advisory lock was chosen over `SELECT ... FOR UPDATE`
    on the competition, which under row-level security also applies the
    UPDATE policy and can quietly lock nothing, and over locking the admin
    rows `FOR UPDATE`, which puts the lock under that table's UPDATE policy
    too and needs the count rewritten (`FOR UPDATE` cannot be combined with
    an aggregate). The advisory lock needs no table privilege and no policy,
    and a transaction-scoped one is safe behind Neon's transaction-mode
    pooler. The critical section
    is two reads and one write, so a waiter waits milliseconds. Adding a
    member takes no lock: it cannot leave a competition without an admin.
    A forecast racing a resolution (53) is still not locked: that race lets a
    late forecast in, while this one left a competition with no one able to
    manage it.

85. **Every response says `nosniff`, tells other sites nothing about where a
    reader came from, and in production asks for https.**
    `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin` and,
    when `NODE_ENV=production`, `Strict-Transport-Security:
    max-age=31536000` are set before routing, so pages, files, refusals,
    `/mcp` and recovered panics all carry them. `no-referrer` was rejected:
    it hides nothing more from other sites, and makes a browser send
    `Origin: null` with a form posted to this one. The https rule covers this
    host alone: `includeSubDomains` and `preload` bind names this server does
    not serve. The request log also names the admin behind an impersonated
    request, as `realUserId` beside `userId`, and names bearer callers on
    `/mcp`; ids only. *If wrong:* a browser that has seen the https rule
    keeps it for a year; sending `max-age=0` over https withdraws it.

86. **A deactivated admin is not an admin who is left.** The last-admin guard
    counted every membership with the role, so in a private competition whose
    only other admin had been deactivated, the one who could still sign in
    could leave or step down, and nobody could manage it. E12 and E13 now ask
    whether another admin with an active account remains. The question is
    about the others, not a total, so a deactivated admin can still be
    demoted or removed by the one active admin. Same messages. Deactivating
    a user does not ask it: a site admin can still take away a competition's
    last active admin that way, and can put one back.

87. **Other people's forecasts, and the averages of them, are held back until
    forecasting closes.** Anyone who could see a prop could read every
    forecast on it, by name, before committing to their own, and the field
    average was drawn on the very scale they set it on. With few forecasters
    an average gives individuals away: subtract your own and one other person
    is what is left. Now a prop's forecasts are readable to others only once
    its effective deadline has passed or it has been resolved or voided, the
    rule benchmarks already follow (`benchmark_released`). A prop with no
    deadline holds them back until it is settled; an upcoming season's props
    hold them back as open ones do; un-resolving holds them back again. One's
    own are always readable. A site admin still sees everything, because
    forecast progress needs it, by bearer token too, on the props in the
    member view; an admin impersonating someone does not, and neither does a
    private competition's admin, who forecasts there as well.
    The policies on `forecasts` and `forecast_options` do it
    (`1797120000000_hold-back-open-forecasts.ts`), through one uncorrelated
    set, `released_prop_ids()`, so a list read evaluates it once. Row-level
    security changes an aggregate silently, so each was settled by hand: the
    averages are null until release, not an average of the rows left (the
    reader's own forecast under another name); the standings' completeness
    and E24 count through `SECURITY DEFINER` functions that check the
    competition themselves and return counts and prop ids, because that
    someone has forecast was never the secret. Changing someone else's
    forecast on an open prop is now "Forecast not found" where it was a 204
    that changed nothing. Whoever may resolve a prop or move its deadline can
    still release its forecasts early, and what has been read cannot be
    unread; that was left, as those people are trusted with the outcome too.
    The frontend says where the field is held back, and the forecast stats are
    built from closed props alone. *If wrong:* the migration's `down` restores
    the old policies (with the image before it, and the pages' notices follow
    `web/src/lib/held-back.ts`); nothing stored changed.

88. **A site admin can mark an account as a test account.** Accounts made to
    try things with were counted as people: on forecast progress they were
    forever behind, and the Stats page and the announcement audience included
    them. `users.is_test` (E57, from the Users page) leaves them out of those
    three. It is a label, not a permission: the account signs in, forecasts,
    is scored and is emailed one-to-one as before, and the pickers that add a
    member or override a feature flag still offer it, because that is what a
    test account is for. Standings, rosters and prop averages still include
    it. Those are everyone's view, not an admin's, and dropping someone from
    one but not the others would make them disagree. The list of users (E31)
    carries the mark and each page decides, so the forecast progress page
    filters for itself; it now leaves out deactivated accounts too, which it
    had always listed as owing everything. Stats still count the competition
    props and suggestions a test account wrote. Where one is still shown, a
    site admin sees "Test" after its name (`web/src/components/test-mark.tsx`)
    and nobody else does: the mark is looked up in E31, which only they may
    read. The one other response with it is E51, `/me`, which tells an account
    about itself; nothing prints that. *If wrong:* unmark the
    accounts and every figure is as it was; nothing is deleted.
