# Frontend data layer: running note

## Stage status (all four done; gates pass in `web/`)
- Stage 1 (types): every named type in API.md section 3 is in `web/src/api/types.gen.ts`. No new EXTRA_DATE_KEYS needed.
- Stage 2 (keys, hooks): `api/keys.ts`, `api/hooks/*.ts` (one file per API.md domain). `client.ts` now repeats array query values (`?resolution=true&resolution=null`).
- Stage 3 (mocks): `mocks/builders.ts` (builders + sample data), `mocks/http.ts` (apiPath, apiError, noContent, failEndpoint; re-exported by handlers.ts), one handler file per domain, all in `defaultHandlers`.
- Stage 4 (tests): one `*.test.ts(x)` per hooks file, plus an array-query test in `client.test.ts`.

## Conventions a page author needs
- A mutation function takes ONE argument (what `useServerAction` passes): a plain id, a body, or `{ id, update }` / `{ competition_id, user_id, ... }` when there is a path id and a body.
- Each mutation has `<name>Invalidates`, a readonly list of keys for `useServerAction({ invalidates })`. Lists use resource `all` prefixes (generous). `keys.competitions.all` also covers members, role, scores and unforecasted props (they sit under `/competitions/{id}/...`); `keys.props.all` covers E25.
- Query hooks take path/query params then `{ enabled }`; an `undefined` id holds the request back.
- Test helpers: `api/hooks/test-utils.tsx` (`serve`, `runQuery`, `failure`). Error handlers: `failEndpoint(method, path, status, code, message, fields?)`.
