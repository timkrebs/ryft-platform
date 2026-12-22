# RFT-111 Garmin direct, phase 1: the adapter and the receiver (2026-12-22)

Brief: head architect, 22 Dec 12:05 (root `docs/briefs/2026-12-22-garmin-adapter-plattform.md`, with the root plan
and `facts.md` of `docs/work/2026-12-22-garmin-direct/`). Garmin's documents are confidential: nothing of their text
is in this repo; field names that the code needs are marked provisional until the owner's recorded shapes confirm
them (D454).

Numbers from the head architect: D451–D454, migrations 0119–0122.

## What exists (merged, dark)

`internal/connect` (provider interface, registry, PKCE, fake), the api's OAuth flow, confirm, disconnect,
deregistration queue with 30-day retry and refresh step (`cmd/api/connections.go`), the push hook, inbox
(`provider_inbox`, migration 0042) and its consumer on ingest (`cmd/ingest/connect.go`), `ApplyDirect`,
`ApplyDeregistration`, `ApplyPermissions` (`internal/store/direct.go`). Production serves no provider
(`CONNECT_PROVIDERS=` in `deploy/run/config.env`).

## Tickets

| PR | Ticket | Acceptance | Numbers |
|---|---|---|---|
| A `connect: the Garmin provider` | `internal/connect/garmin`: authorize URL with PKCE, exchange (then the user id and the permissions), refresh with rotation, deregistration; URLs, client id from env, secret from Secret Manager pinned by version; the provider-agnostic conformance suite run against fake and garmin; token life cycle with a fake clock; a permissions notice stores the list, and a record kind the user no longer shares is dropped (`not_shared`) | `go test ./...` green; the suite passes for both providers; check_cloudrun refuses garmin served without its settings | D451, migration 0119 (ingest may read `connections.permissions`) |
| B `ingest: the receiver for Garmin's deliveries` | per-summary routes under a secret path segment (two accepted, constant-time, dark when unset), Garmin's IP ranges (env + Cloud Armor rule, variable without default), size limit, known user; store first and answer 200; idempotent by summary id; the fixture tool; mapping for sleeps, HRV, dailies, activities pinned by synthetic fixtures, held (not applied) until RFT-110; metrics, runbook | as the brief's PR B list; each review class with a test | D452, D453, D454, migration 0120 |

B is stacked on A (it uses A's `garmin` package). Unused numbers go back to the head architect.

## Risks

- Field names are provisional until the owner records shapes; a wrong name is counted (`unknown field`), and a
  wrong user id field refuses deliveries, which Garmin retries for 7 days (nothing is lost while it is fixed).
- Scoring must not read Garmin rows before RFT-110: mapped records are held in the inbox, never applied (D452).
- Terraform workspace: a full plan destroys the nutrition job. Only `-target` plans, printed for the owner.

## Owner steps (in order, none done by the agents)

1. Client secret: `connect-garmin-client-secret`, a new version.
2. Path segment: `connect-garmin-push-segment`, a version of 48 hex characters (after the Terraform apply that creates
   the container).
3. `garmin_push_cidrs` in the HCP workspace, then the `-target` plan and apply printed in PR B.
4. The activation PR (pins the versions, `CONNECT_PROVIDERS=garmin`, the URLs and the cap).
5. The delivery URLs per summary type in Garmin's tools; the domain review takes 24–48 h.
6. Connect his own account, then run the fixture tool (PR B's runbook).
