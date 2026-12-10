# Privacy 2026-12-17 in force before the beta (D432) — plan

The owner (2026-12-10): "vor dem Beta-Start selbst nutzen". `GET /v1/coaching/daily-briefing` answers
`403 consent_required` (request `01a25f32-3b3d-7a00-981a-ef37cebdf789`) because `NutritionPilotGrant` needs a
current grant to a version in `nutritionPilotPolicyVersions` (`2026-12-17` only), and `POST /v1/me/consent`
refuses any version but `PRIVACY_POLICY_VERSION` (2026-12-08). One PR publishes 2026-12-17; the owner merges.

## Readiness findings (EN and DE)

- §2 "The public TestFlight beta is planned for 1 January 2027." In force from today, the text describes
  the beta's features as what the beta includes, while today only testers switched on per account get them.
  The sentence is replaced so it stays true before and after 1 January (EN and DE).
- GPS recording, live Bluetooth heart rate, Garmin direct and the AI coach note: every mention is already
  conditional ("once activity recording is available in your app", "where available in your app version").
  Checked: the app has no location or Bluetooth recording code, `CONNECT_PROVIDERS` is empty, no coach-note
  service runs. Nothing is described as live; no change (D421 keeps the server storage wording).
- Hosted coaching relays: §4c and §8 already say disabled (D272/D274/D275). No change.
- Processors and routes: meal photo direct Anthropic, coach note Vertex `eu` (conditional), PostHog, Sentry,
  Supabase, Google — as configured. No change.
- Version ID: the body never states its own effective date (§13 names "the version of 2026-12-17", an ID).
  The page metadata carries `effective`. Keep the ID 2026-12-17; set `effective` to the merge day.

## Tickets (one PR, branch `legal/privacy-1217-publish`)

| # | Change | Owner |
|---|---|---|
| T1 | EN 2026-12-17: `status: published`, `effective: '2026-12-10'`, `versionNote`, no `draftNote`; §2 sentence | Codex (web) |
| T2 | DE 2026-12-17: §2 sentence; banner text (the version is in force in English; the German text stays a draft, RFT-156) | Codex (web) |
| T3 | `privacy-versions.json` + `2026-12-17`; web tests, Lighthouse list, sitemap/link expectations follow the published alias | Codex (web) |
| T4 | `PRIVACY_POLICY_VERSION=2026-12-17` (config.env, compose x2); `CONNECT_MIN_POLICY_VERSION=2026-12-17` | Codex (deploy) |
| T5 | Go and script tests that pin 12-08 as in force; comments that call 12-17 a draft | Codex (backend) |
| T6 | Docs: D432, API.md changelog, status fragment, OPERATIONS go-live, LEGAL_CHECKLIST | Codex, lead edits |

Acceptance: `make lint`, `go vet ./...`, `go test ./...`, `make cloudrun-check`, `make smoke` (or CI's smoke when no
container runtime), `make web-test web-build web-e2e` green; `check_policy_in_force.sh origin/main` and
`check-policy-version.mjs --strict` green; `/privacy` builds as 2026-12-17 published, in the sitemap; the
`/privacy/2026-12-08` page remains; `/de/privacy` keeps its 301 to `/privacy`.

## Risks and rollback

- Never a revert (append-only list; a published page can't go back to draft). A correction is a new version.
- The Sentry gate in `deploy.yml` refuses an `effective` date after the deploy day: `effective` must be ≤ merge day.
- Sex in Strain (D310, D421) applies to accounts that consent to 12-17: their Strain moves.

## Needs the owner

The smoke account's consent to 2026-12-17 before the merge; the merge; consent in the app; legal sign-off.
