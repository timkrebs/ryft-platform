# RFT-111 reviews

## PR A (a67d2faa), 2026-12-22

code-reviewer and security-privacy-reviewer: no blocker.

| # | From | Finding | Decision |
|---|---|---|---|
| A1 | both | `cmd/api/connections.go` deregistration: after a refresh rotated the pair, a failed seal or save returns without the DELETE; the stored refresh token is spent, the next attempt meets 401 then `invalid_grant`, counted as gone: the registration at Garmin stays live while the app hears `deregistered: true` | fix: DELETE with the new pair anyway; queue a retry only when that fails too; test with the save failing once |
| A2 | code | refresh answer dropped when the consent changed between claim and save (`RefreshConsentChanged`): the link keeps a spent token and later goes `needs_reauth` | fix: save the rotated tokens anyway under the same compare on `refresh_enc` (credentials, not health data); test |
| A3 | code | `invalid_grant` on the refresh inside a deregistration counts as ended | fix: its own outcome, not ended (`deregistered: false`), retried until the 30-day give-up |
| A4 | code | permission notice order lost across a reconnect (the inbox rows go with the disconnect, so an older delayed notice applies over the confirm's newer list) | fix: `connections.permissions_at` (in 0119), set at confirm and by each applied notice; a notice older than it is `stale`; test both orders across a reconnect |
| A5 | sec | exchange succeeded but the identity or permissions call failed: the grant at Garmin is dropped without a deregistration | fix: best-effort `Deregister` with the access token before returning the error; test |
| A6 | sec | permission strings unbounded in length; `validID` accepts control characters | fix: each permission ≤ 64 printable ASCII; ids refuse `unicode.IsControl` |
| A7 | sec | client secret checked trimmed, sent untrimmed | fix: refuse surrounding whitespace |
| A8 | code | `check_cloudrun.py` `cfg["CONNECT_GARMIN_USER_CAP"]` KeyError | fix: `.get` and `fail()` |
| A9 | code | `ClaimDeregistration`: `DELETE /v1/me` reports "not ended" for a row in back-off | document in API.md (additive) |
| A10 | code | fake `Refresh` strips with `LastIndexByte('.')` | fix (compose only) |
| A11 | sec | the five endpoint URLs would be plain values in `api.yaml` at activation | owner's question (are Garmin's endpoint URLs confidential?); no change now |
| A12 | sec | activation needs the Garmin privacy version (RFT-238) and the agreement | already an owner step |

Re-verification of 2da167db (code-reviewer): A1, A2, A3, A5 fixed. A4 fixed, with one gap: a reconnect of the same
provider account while live lets the confirm overwrite a newer notice. Fixed by the lead: the confirm keeps a newer
stored list, its time and a permission suspension (`keepNewerPermissions`, `TestConfirmKeepsNewerNoticeOfSameAccount`).
