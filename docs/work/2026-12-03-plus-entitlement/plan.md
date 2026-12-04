# B2 · RYFT Plus on the server: entitlement, verification, Apple's notifications (RFT-144)

Package B2 of the owner's build brief of 2026-12-03 and Deliverable 2 of the 30 November Plus brief. The contract is
merged (#317, `f13eaeb`): `docs/API.md` → RYFT Plus, Errors → RYFT Plus, Admin → RYFT Plus for an account; D362–D365;
`docs/work/2026-12-03-plus-contract/` (review, privacy lines). Contract changes are out of scope: gaps go into the PR
body as questions.

**Numbers:** migrations 0098–0099 (0097 is held for A2); decisions D377–D378, plus the amendment D363 asks for (the
pinned root and OIDs). No scoring-version bump. Branch `feat/plus-entitlement`, worktree `.claude/worktrees/plus`
from `origin/main` at `f13eaeb`.

## Pinned before the draft (lead)

- **Apple Root CA - G3.** WebFetch and `security` were refused this session. The PEM (now `backend/internal/storekit/apple_root_g3.pem`) parses to
  `CN=Apple Root CA - G3`, serial `2DC5FC88D2C54B95`, not after 2039-04-30, self-signature valid, SHA-256
  `63343ABFB89A6A03EBB57E9B3F5FA7BE7C4F5C756F3017B3A8C488C3653E9179`, which equals the fingerprint Apple publishes in
  its root list (support.apple.com 121672, via search). A wrong copy cannot pass the pin test.
- **Marker OIDs.** Leaf `1.2.840.113635.100.6.11.1` (seen in the Node library's verifier via search; Apple's library
  checks it), intermediate `1.2.840.113635.100.6.2.1` (Apple's page, D363). Recorded in D363's amendment.

## Tickets

| # | Ticket | Owner | Done when |
| --- | --- | --- | --- |
| 1 | `.codex-prompt.md` from the 3.2 template: the contract, every B2 test of D362–D365, the numbers, invariants 5, 6, 9 | lead | Written; Codex run once |
| 2 | Draft: `internal/storekit` (JWS verification, pinned root), `internal/plus` (Entitlement, May, feature map), `internal/appstoreapi` (Apple's server API client), migrations 0098–0099, store, routes, webhook, admin, tick steps, event, metrics, deploy/run, check_cloudrun, infra/gcp, docs | Codex | Tests first; `codex-notes.md` left; vet/test/lint/cloudrun-check/check-api-doc green |
| 3 | Behaviour review against D362–D365 (invariants that compile and are wrong) | lead | `review.md` → Behaviour; each finding verified before fixing |
| 4 | Security and privacy review: verification, the webhook, the link route, logs, retention | `security-privacy-reviewer` | Findings in `review.md`, verified, fixed, re-checked |
| 5 | Code review | `code-reviewer` | As above |
| 6 | Store tests against a throwaway Postgres (port 54329) | lead | `RYFT_TEST_POSTGRES_URL` run green |
| 7 | PR, CI in the foreground, prompt and notes files deleted | lead | One ready PR, `RFT-144` in the body, CI green |

## Risks

- **Size.** About four packages, two migrations, a dozen routes. Codex may leave gaps; the behaviour review is
  against the test list in the prompt, row by row.
- **A new topic** (`ryft-plus-changed`) and an api DLQ need `terraform apply` before the merge's deploy publishes to
  them; until then the outbox retries. Owner order below.
- **The in-app purchase key is absent**: step 4, the reconcile and the link route answer 503/skip/501 until it is
  pinned. The secret is optional in `check_cloudrun.py` until the owner adds the version pin.
- **No local smoke** if docker/podman is refused; CI's smoke job is the test then.

## Rollback

Revert the merge commit. The migrations are additive (new tables and a flag row); the tables stay unused after a
revert. `plus.enabled` stays at 0 % with an empty allow-list throughout; nothing is switched.

## Needs the owner (after review, in order)

Listed in the PR body: Terraform plan/apply for the secret, topic and DLQ; App Store Connect (products, subscription
group, Server Notifications V2 URLs, in-app purchase key); Secret Manager version; the pin PR; the privacy text.

## Codex r1 round (2026-12-04)

Round 1 of at most 2. One push, CI in the foreground, no merge, flag, deploy or apply.

| Ticket | Owner | Acceptance |
| --- | --- | --- |
| R1 red tests X1-X5 | test-engineer | compile on `7e7acbf`, fail there (draft-PR CI run), no production code touched |
| R2 contract | api-contract-owner | `plus_purchase_not_found` (`409`) in API.md (tables, literal block, route table, Swift enum, changelog); deletion keyed hash, per-period renewal, reconcile, link and audit amendments in D362/D363/D365/D377/D378; `make check-api-doc` |
| R3 config | gitops-engineer, infra-engineer | `plus-erasure-key` container (API only), optional pinned `PLUS_ERASURE_KEY`, required with the App Store key pin; script and Terraform tests |
| R4 fixes | backend-engineer | X1-X5 fixed, R1 green, erasure hash and the new code implemented with tests, coverage gate untouched |
| R5 verify | code-reviewer, security-privacy-reviewer | findings in review.md, blockers fixed and re-checked |

## Codex r2 round (2026-12-04), the last

No Codex r3: the architect reads the diff. One push, CI in the foreground, no merge, flag, deploy or apply. The owner
replaced r1's erasure hash with plain erasure (nothing kept). Done by the lead (small, one file set), then reviewed.

| Ticket | Acceptance |
| --- | --- |
| S1 red tests (3, 5, 7, 8) | one commit on `e169c05`, CI red on exactly those tests (draft #327, closed after) |
| S2 remove the hash | `plus_erased`, the HMAC, `PLUS_ERASURE_KEY`, `plus-erasure-key` (Terraform, manifests, check) gone; 0098 edited in place; D362/D365/D377/D378 amended; API changelog additive |
| S3 fixes | 3: token mapping locked first by deletion and by every purchase write; 5: `plusLaterOwner` at begin and finish, anchored on Apple's transaction; 7: `apple_answered_at` only for the latest stored period or newer; 8: only 4040005/4040010 are not found |
| S4 verify | code-reviewer and security-privacy-reviewer, read-only; findings in review.md; CI green, coverage threshold untouched |
