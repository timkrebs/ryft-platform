# Garmin re-delivery of older nights for the pilot account (owner-run)

Brief: root `docs/work/2026-12-28-garmin-signals-recompute/plan.md` (head architect), 2026-12-28. Branch
`connect/garmin-backfill` from origin/main 18195cef. No migration, decision or model number was given: none is taken.

## Rules carried from the brief
- No Garmin host, URL, path, parameter name, segment, ID or quote in git, logs, PRs or reports. Endpoints are
  Secret Manager values, like `connect-garmin-token-url` today. Limits are config with no default: empty = refuse.
- Owner-run only, never automatic; only while `CONNECT_GARMIN_USER_CAP=1`. Never disconnect, never log a token.
- Leave #497, #500, #501, #505/#507 and the all-testers chain alone.

## Shape (proposed, platform-architect to confirm or change)
The outside call runs **in the api**, because only the api opens the tokens (`DATA_ENCRYPTION_KEY`, AD per
provider/account) and owns refresh rotation. A second refresher would race the api's refresh step, and a lost
rotation means a dead grant (a disconnect in effect). So:
- `POST /v1/admin/users/{id}/garmin/backfill`, **key-only** (`ADMIN_API_KEY`), body `{type, from, to, dry_run}`.
  One provider call per request at most. Dry run: link, consent in force (policy that names Garmin), permissions,
  and whether the type's endpoint and the limits are configured; never a call.
- An expired access token is refused (`token_expired`), never refreshed inline: the refresh step renews it.
- `cmd/garmin-backfill` is the owner's thin client: `-user -from -to -types hrv,sleep -dry-run (default) -request`.
  It splits the range into chunks of `CONNECT_GARMIN_BACKFILL_MAX_DAYS`, prints chunks, calls and time, and with
  `-request` calls the route chunk by chunk with the configured spacing, printing counts and states, stopping on
  the first refusal.
- Endpoints: secrets `connect-garmin-backfill-sleep-url`, `connect-garmin-backfill-hrv-url`, each a URL template
  whose `{start}` and `{end}` the api fills with epoch seconds. The code knows no host, path or parameter name.
- Limits (api env from `config.env`, empty by default = refuse): `CONNECT_GARMIN_BACKFILL_MAX_DAYS` (chunk),
  `CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS` (oldest start), `CONNECT_GARMIN_BACKFILL_SPACING` (between calls). The
  client reads them from the dry-run answer, so they live in one place.
- Arrival is unchanged: deliveries come by push into the inbox, D468 ranking applies, days queue for rescore,
  #501's switches decide breathing and oxygen. A test proves final > provisional, newer > older, no sums for a
  re-delivered copy.

## Tickets
| # | Owner | What | Accept when |
|---|---|---|---|
| T0 | platform-architect | design note `docs/work/…/design.md`; confirm/alter the shape; answer "can a range be requested twice" from code and config only | note covers failure modes, rollback, review classes 1, 4, 7, 8 |
| T1 | backend-engineer | admin route, provider method, cmd, fake-provider tests, OPERATIONS, API.md admin section | `go vet`, `go test` green; tests: chunking, limits, refusal stops, already-delivered, withdrawn consent, blocked account, removed link, expired token, no host/token in output |
| T2 | backend-engineer | arrival test (re-delivered copies through the inbox, D468) | final/provisional, older/newer, no sum, rescore queued |
| T3 | gitops-engineer | `deploy/run/api.yaml` (two secret refs, three env), `config.env` (empty limits), `check_cloudrun.py` | `make cloudrun-check` green; empty limits render |
| T4 | infra-engineer | `infra/gcp/secrets.tf` two containers, accessor ryft-api; no versions | `terraform validate`; plan command printed |
| V | code-reviewer, security-privacy-reviewer | read-only review → `review.md` | no open blocker |

Order: T0 → T1+T2 (one writer, backend) ∥ T3 ∥ T4 (disjoint files) → V → gate → PR (draft until the owner has
secrets and limits).

## Follow-up 1 (2026-12-29, head architect): limits private, ranking after purge, D475
| # | Owner | What | Accept when |
|---|---|---|---|
| F1 | gitops-engineer | the three limits from Secret Manager, pinned by version number in `config.env` like the URL templates; `check_cloudrun.py` checks the pins | `make cloudrun-check` + script tests green; no limit value in git |
| F2 | infra-engineer | containers `connect-garmin-backfill-max-days`, `-max-age-days`, `-spacing`, api-only; tf tests; monitoring test slots | `terraform validate`; CI terraform job green |
| F3 | backend-engineer (+ database-engineer review of 0132) | D468 store ranking compares what the applied record carries (rank final/provisional + arrival version), not the inbox row; migration **0132** if a column is needed | test: purge, older final, then newer wins; provisional never over final; synthetic pilot report of affected days |
| F4 | lead | `docs/decisions/D475-garmin-redelivery.md`, `proposed` | docs_fragments ok |

## Rollback
The route refuses while any secret or limit is unpinned. Emptying all five `CONNECT_GARMIN_BACKFILL_*_VERSION` lines
(the limits are all-or-none) closes it; the route stores only audit rows. Migration 0132 (follow-up 1) only adds two
nullable columns that older images ignore. Requests already accepted by the provider deliver by push like any other night.

## Needs the owner
Terraform plan/apply for the two containers; add secret versions (values from his agreement); set the three limits
in `config.env` in a later PR (or tell us to keep them as secrets); then dry run, request, `garmin-inventory.sh`.
