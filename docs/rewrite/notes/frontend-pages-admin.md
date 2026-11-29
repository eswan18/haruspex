# Frontend pages (admin routes): running note

## State (2026-11-28)

Routes 22 to 31 of frontend.md section 2.1 are ported and tested. Gates in
`web/`: `typecheck`, `lint` (0 errors; 5 `react-hooks/incompatible-library`
warnings, all `form.watch`, 2 of them new: `announcements/announcement-form.tsx`
and `users/send-email-form.tsx`), `npm test` (81 files, 962 tests, all) and
`build` pass.

| # | Route | File | Done |
|---|---|---|---|
| 22 | `/admin` | `web/src/pages/admin/admin-index-page.tsx` (+ `admin-section-list.tsx`) | yes |
| 23 | `/admin/users` | `pages/admin/users/users-page.tsx` (+ `users-table`, `user-actions-cell`, `user-name-cell`, `user-badges`, `ledger-css`) | yes |
| 24 | `/admin/users/:userId` | `users/user-page.tsx` (+ `user-detail-card`) | yes |
| 25 | `/admin/users/:userId/email` | `users/user-email-page.tsx` (+ `send-email-form`) | yes |
| 26 | `/admin/competitions` | `competitions/admin-competitions-page.tsx` (+ `competition-row`, `competition-status-badge`, `create-competition-button`, `row-css`) | yes |
| 27 | `/admin/announcements` | `announcements/announcements-page.tsx` (+ `announcement-form`) | yes |
| 28 | `/admin/feature-flags` | `feature-flags/feature-flags-page.tsx` (+ `feature-widget`, `user-level-flags-container`) | yes |
| 29 | `/admin/suggested-props` | `suggested-props/suggested-props-page.tsx` (+ `suggested-props-review`, `review-queue`) | yes |
| 30 | `/admin/stats` | `stats/stats-page.tsx` (+ `stats-sheet`, `active-users-chart`, `bar-chart`) | yes |
| 31 | `/admin/forecast-progress` | `forecast-progress/forecast-progress-page.tsx` (+ `competition-picker`, `error-toast`, `forecast-progress-meter`, `progress`) | yes |

## Things the next person should know

- The admin gate is the scaffold's guard; every page's refusal is tested in
  `admin-index-page.test.tsx` (one parametrised test over all ten URLs, list in
  `admin-test-support.ts`).
- The three admin-user `redirect()` calls are `<Navigate replace>`; the id is
  read with `parseInt` as before, so `/admin/users/12abc` is user 12.
- Impersonation: success toast "Impersonating" / "Now viewing as NAME", close
  the dialog, `router.push("/")` (the old page's destination). The mutation is
  `useStartImpersonation` (it resets the session itself).
- Pages that were server components with no loading file (`/admin`,
  `/admin/announcements`, `/admin/stats`) show nothing while they load.
- `lib/email-markdown.ts` is a byte-for-byte copy (with its test); so are
  `lib/announcement.ts`, `lib/manual-email.ts` and their tests.
- Date pickers on the competition form still show and take UTC (the
  `DatePicker` is the old file). In tests the day chosen comes back at
  04:00 UTC rather than midnight (the old picker's own behaviour); tests pin
  the day only.
