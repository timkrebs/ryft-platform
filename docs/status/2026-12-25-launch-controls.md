## Launch controls: maintenance per scope, account block, minimum build (2026-12-25, D469, migration 0124)

- **PR.** `feat/launch-controls`: the contract (`docs/API.md` → Conventions → Launch controls) is the first commit, then the code.
- **Done.** Per-scope pauses (`sync`, `training`, `imports`, `connections`, `scoring`, `push`, `all`) answer
  `503 maintenance` with `Retry-After`, `scope` and `state`. An admin block answers `403 account_blocked` from the next
  request on api and ingest, with a narrow path for deletion, withdrawal and export. Pushes, scoring, coaching and
  connection work stop, and nothing is deleted. Soft and hard minimum builds are read from `X-RYFT-App-Build`.
  `GET /v1/config` gains `invite_required`, `maintenance` and `app_update`. A repeat after a lost answer stores one
  copy and sends `X-RYFT-Already-Stored: true`. The runbook is in `docs/OPERATIONS.md` → Launch controls (D469).
- **Open.** The privacy text and terms should name the block before the first block in production (D469 → Open). The
  5xx alert fires during a planned pause, and the Terraform to subtract it is not prepared yet. Add a `deploy.yml`
  preflight that refuses a merge while a pause runs. Raising the Garmin cap to 100 needs the publication PR
  (`check_cloudrun.py` pins the cap to 1 while `CONNECT_GARMIN_PREVIEW=on`). Narrow `ryft_ingest`'s table-wide `UPDATE`
  on `users` in a later migration.
- **Deploy.** Merging runs `deploy.yml`: the migrate job applies 0124, then api, ingest, scoring and notify roll. No
  pause, no block and empty minimums, so nothing changes. The owner's controls, all optional:
  `POST /v1/admin/maintenance/{scope}` and `DELETE` to pause and resume; `POST|DELETE /v1/admin/users/{id}/block`;
  `APP_MIN_BUILD_SOFT` / `APP_MIN_BUILD_HARD` by a PR to `deploy/run/config.env`. Exact commands are in the runbook.

### Handover for the app (plain English)

The app reads `GET /v1/config` (`invite_required`, `maintenance`, `app_update`) and the error `code`. Two rules hold
in every state. Never delete local data. Never drop or reorder the outbox. A missing field means an older server:
treat it as "not known", never as "off", and let the upload's own answer decide.

- **Maintenance, one scope** (`503`, `code: "maintenance"`, `scope`, `state: "paused"`, `Retry-After: <s>`).
  - **Show:** a quiet line, for example "Syncing is paused for maintenance. Your data is safe on this iPhone." It is not
    an error alert.
  - **Keep doing:** record workouts, strength sessions and offline sessions locally. They stay in the outbox.
  - **Retry:** after `Retry-After` plus jitter (0–20 %), never sooner. The routes of other scopes work as usual.
  - **Never:** drop the item or upload it twice in parallel.
  - **Scoring or push paused:** the app gets no answer for either. Scores arrive late. A push due in a push pause is
    skipped.
- **Maintenance, state unknown** (`503`, `state: "unknown"`, `Retry-After: 30`). The server could not read the pause
  state. Same as paused: keep the queue and retry after 30 s or more. In config, `maintenance.state: "unknown"` means
  keep queuing and let the upload answer decide.
- **Blocked** (`403`, `code: "account_blocked"`).
  - **Show:** a block screen offering export, consent withdrawal and account deletion.
  - **Still served:** the narrow path, namely every `DELETE`, a `declined` AI choice, Apple authorization, `GET /v1/me`,
    the exports and the reads they are built from, the App Attest routes, and a sync page that holds only deletions.
  - **Keep:** all local data and the outbox, and offline recording continues locally. The server deletes nothing.
  - **Never:** delete local data, clear the outbox or sign the user out.
  - **After the unblock** (the next request succeeds): send `GET /v1/config`, then `GET /v1/me`, then the outbox in
    its original order. Repeats answer `200` with `X-RYFT-Already-Stored: true`.
- **Soft update** (`app_update.state: "soft"`). Show a friendly, dismissible update hint. Everything else works.
- **Hard update** (`403`, `code: "update_required"`; config shows `state: "hard"`).
  - **Show:** the update screen with a TestFlight link.
  - **Still served:** `GET /v1/config` and the narrow path.
  - **Keep:** the outbox and local data. They go up after the update.
  - **Always:** send `X-RYFT-App-Build` (CFBundleVersion) on every request. Without it the build is never refused, and
    `app_update.state` is `unknown`.
- **No invite needed** (`invite_required: false`). Hide the invite-code field. A `403 invite_required` at any time
  still shows it.
- **Garmin cap full** (`available[].accepting: false` up front, or `409 connection_limit` in a race). Show "Garmin
  direct is full right now; Apple Health keeps working". It is not an error alert, and Apple Health stays connected.
- **Repeat after a lost answer** (the app restarted and uploads again).
  - **Sync:** `200`, with the repeat counted in `ignored.*.duplicate`.
  - **Session `PUT`:** `200`, not `201`.
  - **`complete`:** `200` with the same body.
  - **Each repeat:** sends `X-RYFT-Already-Stored: true`. Mark the item done and remove it from the outbox.
- **Which answer wins.** 401, then `account_blocked`, `app_attest_required`, `update_required`, `maintenance`,
  `invite_required`, `consent_required` and `connection_limit`. On ingest, a blocked account's sync page is answered
  after attest, update and pause, because a deletions-only page is admitted.
