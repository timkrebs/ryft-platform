# D468: Garmin decoder, HRV metric, one night per real night (plan, 25 Dec)

Brief: head architect, 25 Dec (P0). Owner's diagnosis stays out of git.
Deadline: the two `failed / parse` rows are purged around **31 Dec 06:29 UTC**.

| # | PR / branch | Owner | Score change | Status |
|---|---|---|---|---|
| 1 | #482 `garmin/shapes-failed` | backend-engineer (prior session) | no | green; `docs/work/garmin-shapes/OWNER-COMMAND.md` pushed (0a70e8f6); waits for the owner's run |
| 2 | `fix/garmin-decoder` | backend-engineer | no (hold mode stays) | built, reviewed, fixes in progress |
| 3 | `garmin/apply` | backend-engineer + database-engineer | **yes** (data reaches scoring) | not started; needs a model version from the head architect |
| 3b | `api/connection-deliveries` | api-contract-owner then backend-engineer | no | proposal below |
| 4 | `scoring/hrv-metric` | scoring-scientist | **yes** | not started |
| 5 | `scoring/one-night` | scoring-scientist + backend-engineer | **yes** | not started |
| 6 | `scoring/late-data` | backend-engineer | **yes** | not started |

## Step 2 acceptance (all as tests)
Observed outer structure decoded; assumptions A1–A6 marked `Assumption (D468)`; integer seconds, ranges, end > start;
UTC instants, offset carried (`Records.Offset`, `Records.Day`), never added; wake day ±1 day of the local end date;
intervals sorted/deduped/trimmed, gaps kept, awake kept, no stages from sums, naps/unmeasurable never sleep;
unknown `validation` never final; `lastNight5MinHigh` never a sample; optional/unknown never reject, broken core and
size limits do; bounded reason codes (`connect.ParseReason`), counts only in logs; daily/activity/permissions/
deregistration pinned; new delivery `accepted → held`.

## Open for step 3 (from review)
- Version 0 without `changeTimeInSeconds`: the inbox upsert keeps the last arrival, so a late tentative copy may
  replace a final one. Before applying: rank by validation (final over provisional) or take a version from the payload.
- The owner-run reset of the two failed rows: read-only check of exact ids and count, then one transaction resetting
  only `state='failed' AND error='parse' AND payload IS NOT NULL` with those ids to `pending` (new revision, outbox
  event through the normal path), rollback on an unexpected count. No held row is ever reset.

## Step 3b proposal (contract, additive)
Today the app sees `status` and `last_data_at`; `last_data_at` moves on `held` too, so connected ≠ received ≠ applied.
Smallest field set on `Connection`: `deliveries` (array, one entry per kind seen in the last 14 days):
`{kind, state, at}` with `state` the latest row's state (`pending` | `processing` | `held` | `failed` | `applied`,
open: unknown reads as `pending`), `at` its receipt time; and `last_applied_at` (timestamp?, the newest applied row).
No error text, no counts of values, no raw data.

## Needs the owner
1. Run the shapes command (OWNER-COMMAND.md) before 31 Dec 06:29 UTC.
2. Merge #482, then step 2.
3. Model version and freeze exception for steps 3–6 (via the head architect).
