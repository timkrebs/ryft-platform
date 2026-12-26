# #431 body: replaces "Steps before the merge" and adds the opening (D466)

**The owner approved the English 2026-12-23 text as it is on 25 Dec** (D466, like D440). German stays a draft with its
banner. This PR now also opens Garmin: `CONNECT_GARMIN_PREVIEW=off`, push types with dailies and activities,
`CONNECT_GARMIN_USER_CAP=100`. Every account whose current health consent is to 2026-12-23 may connect; no other.

## Steps before the merge

```premerge
- merged timkrebs/ryft-platform#430
  run: merge #430 (keep its branch), then gh pr edit 462 --base main
- merged timkrebs/ryft-platform#462
  run: merge #462 (keep its branch), then gh pr edit 431 --base main
- merged timkrebs/ryft-platform#432
  run: merge #432, the erasure of health data after a withdrawal (Garmin data included)
- [ ] the export of what Garmin delivered is merged (branch connect/garmin-export)
  run: gh pr list --head connect/garmin-export
- [ ] the other lead's Garmin decoder and apply PR is merged (without it Garmin data stays held and testers see nothing)
  run: gh pr list --search "garmin in:title is:merged"
- [ ] the app release is out (the app items below)
  run: App Store Connect, TestFlight: the build testers have
- [ ] effective is the publication day
  run: set effective in web/content/legal/en/privacy/2026-12-23.mdx and in web/tests/legal.test.ts and output.test.ts, last commit before the merge
- [ ] confirm consent grants are paused
  run: adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'
- smoke-consent 2026-12-23
  run: right before the merge, never earlier: Supabase SQL editor of production, as postgres: scripts/sql/consent_smoke_account.sql with 2026-12-23
```

Dropped: the lawyer (D466); #435 and #437 (their code merged as #477, D464).

## The app release (one line each)
- Names `2026-12-23` as the version that unlocks the training import, drinks and Garmin, and asks for consent again.
- Before a withdrawal, says that the health data is erased (D442), not that the scores stay.
- Shows the Garmin connect entry from `GET /v1/me/connections` (no flag), with "no history is imported" from `history: "none"`.
- Shows Garmin's attribution next to Garmin-sourced values (`Workout.attribution` now; day/sleep `attribution` once D468 ships).
- Includes `GET /v1/me/connections/garmin/export` in the data export, paging `after`/`next_after`.
- Exports drinks and NFC tags (`GET /v1/me/hydration-export`) and deletes its Apple Health entry list on sign-out.

## What happens to the owner's preview connection
His link stays. His grant is to 2026-12-17, so until he consents to 2026-12-23 in the app his deliveries are refused
(`no_consent`) and his link isn't refreshed; what the preview held stays held until the 14-day sweep. Nothing refused
is replayed after his consent.

## Rollback
Stopping new connections: lower `CONNECT_GARMIN_USER_CAP` to today's count by PR. Garmin off: `CONNECT_PROVIDERS=` and
cap 0 by PR. The preview can't come back under 2026-12-23 (`check_cloudrun.py`).
