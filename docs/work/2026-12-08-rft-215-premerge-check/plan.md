# RFT-215: the steps before a merge are checked, not remembered

Branch `ops/premerge-check` from `origin/main` (10e8dff7, #346). One PR:
`ops: a pre-merge check that reads what a PR needs before it merges`. Decision D428 (from the head architect).
No migration.

## Why
2026-12-08 00:06: the merge run merged #338 (privacy 2026-12-08). The deploy preflight
(`smoke_prod.sh --auth-preflight` → `smoke_auth.py prepare` → `require_consent`) failed because the smoke
account had not consented to 2026-12-08 (`scripts/sql/consent_smoke_account.sql` was not run). The same day a
secret container (`plus-sandbox-cutover`) had to exist before #346 could merge. The preflight is right, but it
runs after the merge.

## Design (D428)
`scripts/premerge-check.sh <pr> [<pinned head sha>]`, read-only, exit 0 only when every step is done.

1. **Declared steps.** The PR body holds exactly one fenced block with the info string `premerge`: `none`, or one
   step per `- ` line, `<kind> <args>`, with an indented `run:` line (the owner's command, printed, never run).
   The kinds are a fixed list, each mapped to a fixed read-only probe; the PR body never supplies a command
   that runs:
   - `smoke-consent <YYYY-MM-DD>`: the smoke account's current consent is that version.
   - `secret-version <secret> <n>`: the version exists and is ENABLED.
   - `secret <secret>`: the container exists (Terraform applied).
   - `repo-variable <NAME> <value>`: the repository variable has that value.
   - `merged <owner>/<repo>#<n>`: that PR is merged.
   - `confirm <text>`: no probe; done only when written `- [x] confirm …`.
   No block, two blocks, an empty block, an unknown kind or a missing `run:` → refused.
2. **Derived checks**, whatever the PR declares, from the PR's tree against its merge base and `origin/main`:
   - **Consent.** Every merge to main deploys and every deploy runs the preflight, so the check always
     compares the smoke account's consent with the version the merge will deploy (the PR's
     `PRIVACY_POLICY_VERSION` when the PR moves it, else main's). Broader than the brief's "new or changed
     version": it also catches the reverse trap (consent already moved for a later privacy PR, then another PR
     merges first). Recorded in D428.
   - **Secrets.** `(secret, version)` pins new in the PR's `deploy/run` (literal `secretKeyRef` rows plus the
     Sentry pin `cloudrun_render.py` derives from `config.env`) → ENABLED; secret IDs new in
     `infra/gcp/secrets.tf` → the container exists.
   - **Migrations.** Numbers the PR adds → not on `origin/main`, not added by another open PR, not twice in the PR.
   - **Decisions.** `## D<n> ` headings the PR adds in `docs/DECISIONS.md` or `docs/decisions/D<n>-*.md`
     (#348's layout) → the same three rules.
3. **Production read.** The consent goes through the path the deploy preflight already uses:
   `scripts/lib/smoke_auth.py prepare` (mint a Google ID token of `ryft-smoke` with the operator's gcloud
   login, `GET /v1/me`, compare). The secrets through `gcloud secrets describe` / `versions describe`
   (metadata, never `access`), as the runbook's step 8 already does. Helpers are taken from `origin/main`, never
   from the checked-out branch or the PR.
4. **Output.** No secret value, no token, no account UUID, no long numeric ID: all printed text is redacted.
5. The preflight stays; its consent failure names the pre-merge check. OPERATIONS names the command and the
   merge script's line.

## Tickets
| # | Ticket | Owner | Acceptance |
|---|---|---|---|
| 1 | `scripts/premerge-check.sh` + `scripts/tests/premerge_check_test.sh` | Codex (draft), lead (owns) | the tests below pass in `make test-scripts` |
| 2 | PR template block | Codex | the template carries ```` ```premerge ```` / `none` and the kinds |
| 3 | Preflight message names the check (`smoke_auth.py`, `deploy.yml`) | Codex | `smoke_auth_test.sh` pins the new wording |
| 4 | OPERATIONS, STATUS, D428 | Codex, lead edits | `make lint` (decision_refs) green |
| 5 | Review | code-reviewer, security-privacy-reviewer | findings in `review.md`, blockers fixed |

Tests (one per derived check, plus the 8 December case):
- 8 Dec: PR moves the version to 2026-12-08, smoke consent is 2026-12-01 → exit 1 naming
  `consent_smoke_account.sql`; consent 2026-12-08 → exit 0.
- secret pin new and not ENABLED → refused; ENABLED → done. New `secrets.tf` ID without a container → refused.
- migration number on main → refused; held by another open PR → refused; free → done.
- decision number on main → refused; held by another open PR → refused; free → done.
- declared steps: missing block, unknown kind, `confirm` unticked/ticked, pinned SHA ≠ head, closed PR,
  redaction of a UUID and a long number.

## Risks
- `gh`/`gcloud` missing or signed out → not done (fails closed): the merge run stops, which is the intent.
- Dependabot PRs carry no block → refused until the owner adds `none`.
- #348 (decision files) merging first: D428 then moves to `docs/decisions/D428-…md` on rebase.

## Rollback
Revert the PR; delete the merge script's line. Nothing in production changes.

## Needs the owner
- The merge script's line (head architect).
- The owner's gcloud account in `var.smoke_token_creators` (roles/iam.serviceAccountOpenIdTokenCreator on
  ryft-smoke) and Secret Manager metadata read on ryftlab-prod; `gh` signed in.
