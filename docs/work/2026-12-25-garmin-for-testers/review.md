# Review · #462 merge, #431 go-live (code-reviewer, 25 Dec, read-only)

No blockers. Under 2026-12-23 with the preview off no 2026-12-01/08/17 grant opens Garmin; before the switch the
preview works as on main. ClaimRefreshes CASE, the single-list paths, garminRoute.enabled, served and the
check_cloudrun guard checked and sound.

- **Should fix (fixed):** `cmd/api/connections.go` `requiresConsent` skipped the grant check for Garmin under
  `CONSENT_ENFORCE=off` with the preview off, so a link could be made without a 2026-12-23 grant (data still
  refused by ingest). Now Garmin always requires current consent.
- **Nit (fixed):** check_cloudrun test for preview off at 2026-12-17 with Garmin served (main's state).
- Nit (left): `NamesAnyConnection` used only in tests.
- Nit (left): `TestSyncStatusEarliestWaitingDelivery` runs the preview at 2026-12-08, a state check_cloudrun refuses.
- DB tests ran nowhere locally (no Postgres): CI is their first run.
