# RFT-238 · Privacy 2026-12-23, the Garmin connection (2026-12-22)

Garmin approved RYFT in its Connect Developer Program on 22 December. Its terms require the privacy policy to state
five things (use, recipients, no sale, AI, rights). The text in force, 2026-12-17, dropped §4 and no longer names
Garmin. This PR drafts 2026-12-23 (head architect's version date) on top of 2026-12-17, English and German,
`status: draft`, and adds the code's naming list for the Garmin connection.

## Tickets
| # | What | Owner | Done when |
|---|---|---|---|
| 1 | 2026-12-23 EN + DE: §4 Garmin (ported, Suunto out, still "not yet available"), use, §5 basis, §6 Garmin + no sale, AI part, §8 retention, §9 rights | Codex, lead verifies | every sentence either word for word from 12-17/11-26/12-08 or listed in `new-sentences.md` |
| 2 | Naming lists: 12-23 joins profile body, athlete status, RYFT Age, sex in Strain; new `garminConnectionPolicyVersions`; provider-aware connection gates (Go + SQL) | Codex, lead verifies | tests both sides: 12-23 admitted, 12-17 refused; Suunto not named by 12-23; no AI list has 12-23 |
| 3 | Claims vs code | Codex, lead verifies | `code-check.md`: file:line per claim, differences listed in the PR |
| 4 | Gate, PR, CI | lead | `make lint`, vet, test, `make cloudrun-check`, `make smoke` (or CI), web targets; `ci-ok` green |

## Not in this PR
- `PRIVACY_POLICY_VERSION`, `deploy/run/config.env`, `privacy-versions.json`: `web/scripts/lib/policy.mjs:127`
  requires the list's last entry to equal the constant, so 2026-12-23 joins the list with the owner's publication.
- The 2026-12-22 chain (#430, #431, #432, #435, #437): untouched.
- Routes, flags, jobs.

## Before merge (publication, owner)
1. The 2026-12-22 chain is on `main`; take 2026-12-22's additions (the training import, drinks by NFC) into
   2026-12-23, and add 2026-12-23 to the lists #432, #435 and #437 extend.
2. The owner approves each new sentence (PR body).
3. The publication PR: `status: published`, `effective`, `PRIVACY_POLICY_VERSION=2026-12-23` in config.env and
   compose, privacy-versions.json, the site copy tests; its `premerge` block carries `smoke-consent 2026-12-23`
   (run `scripts/sql/consent_smoke_account.sql` with 2026-12-23 in the production Supabase SQL editor as postgres,
   right before that merge, not before).

## Risks / rollback
- Text only plus gates that cannot open while the constant is 2026-12-17: rollback is a revert.
- Legal wording is the owner's; nothing new is slipped in unlisted.
