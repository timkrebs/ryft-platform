# P0 · Meals and water writable in the internal beta (D478)

Brief: head architect, 2026-12-30 (section 2 of app `docs/work/2026-12-29-platform-pilot-handoff/README.md`).
Branch `feat/p0-meals-water-writable` from origin/main 2cdc0265. One draft PR. Numbers from the brief only:
policy version **2026-12-31** (draft ID), decision **D478**, migration 0135 only if needed (not needed).

## What main already does (2cdc0265)
- Meals: `POST/PATCH /v1/nutrition/meals` behind `nutritionAccess` (flag `nutrition` or `nutrition.diary_enabled`,
  else 404) and `diaryWrite` (policy in force and the account's grant both `NamesFoodDiary`, else
  `403 consent_required`); the store re-checks the grant under `lockApply` (`RequireDiaryGrant`). No Plus, no AI.
- Water: `POST/PATCH /v1/hydration/logs` behind `hydrationAccess` (flag `hydration.enabled`, else 404; policy in
  force `NamesHydration`; grant names hydration; `gate.Consent`); the store re-checks the grant id under the lock.
- Gaps: (1) 2026-12-17 names neither purpose, so every write is `403` today; (2) the flag is **not** re-read inside
  the write transaction (class 7); (3) iOS cannot tell "read available", "consent missing" and "purpose not
  supported" apart before saving.

## Tickets
| # | Owner | Files | Acceptance |
| --- | --- | --- | --- |
| T1 | api-contract-owner | `docs/API.md` | `GET /v1/config` → `purposes` documented (below), changelog row 2026-12-30, typed examples, Swift mirror, iOS handover; `make check-api-doc` green once T2 lands |
| T2 | backend-engineer | `backend/**` | naming lists name 2026-12-31 (diary, hydration and the purposes 12-23 keeps); `policy_in_force_test.go` pins 12-17 unchanged and 12-31's scope; flag re-read in the write tx (meals create/patch, hydration log create/patch, tag put/restore); `purposes` served from the same predicates as the handlers; staging matrix as Go tests |
| T3 | web-engineer | `web/content/legal/{de,en}/privacy/2026-12-31.mdx` (+ tests if needed) | draft (status draft, effective null, draft note, noindex), = 2026-12-23 draft + manual food diary; no edit of any other version; activity summaries answered |
| T4 | lead | `docs/decisions/D478-*.md`, `docs/work/…/impact.md`, status fragment | impact of the version move, rollout and rollback |
| R | code-reviewer, security-privacy-reviewer | read-only | findings in `review.md`, blockers fixed and re-verified |

## The contract (fixed before T1/T2 start)
`GET /v1/config` gains `purposes`, always present from this server on, per account:
```json
"purposes": { "food_diary": { "read": true, "write": "consent_required" },
              "hydration":  { "read": true, "write": "open" } }
```
`write` precedence `off` > `not_supported` > `consent_required` > `open`; unknown value = not `open`.
`read` = the route's flag gate. The write-time `403 consent_required` / `404` stay authoritative.

## Risks
- Moving `PRIVACY_POLICY_VERSION` asks every account to consent again (impact note).
- 2026-12-31 carries the Garmin section of 2026-12-23; on main there is no Garmin list, so 12-31 does not name
  direct connections here; the chain's merge must add 12-31 to `garminConnectionPolicyVersions` (owner decision).
- `beta_flags.py --apply` on main sets the four pilot keys off (section 1, its own brief): a run before that fix
  closes the pilot again.

## Rollback
Draft only: nothing changes on merge except code that refuses more (flag in tx) and an additive config field.
Revert the PR. After a later switch: set `PRIVACY_POLICY_VERSION` back by a config PR; 12-31 grants then stop
admitting (fail closed), nothing is deleted.

## Needs the user
Counsel and owner approve the text; owner decides the switch date and Garmin scope; config PR to move the version;
pause `consent.grants` during the switch (OPERATIONS); the pilot account re-consents itself.
