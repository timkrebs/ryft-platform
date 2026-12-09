# Privacy 2026-12-17 for the beta (draft, not in force)

Brief: head-architect, 2026-12-08. The owner's decision of 2026-12-08: the public TestFlight beta on 2027-01-01 ships
every flagged feature on for good, plus GPS recording, live Bluetooth heart rate, the AI coach note (C2) and Garmin
direct connection. "We don't let the lawyer hold us up": the text is accurate and complete now, counsel reviews later.

Branch `legal/privacy-beta` off `origin/main` (aa0c9a4e). Codex writes text and code; the lead corrects.

## Tickets

| # | What | Owner | Acceptance |
|---|---|---|---|
| 1 | A newer privacy page may exist as `status: draft`: `/privacy` and the guards read the newest *published* English page (D421, written D418 before the 2026-12-09 sync; web D29; D397–D411 belong to M12, #344, and D412–D420 to #346) | Codex, lead | `npm run check:policy` green with `en/privacy/2026-12-17.mdx` as a draft; `/privacy` still shows 2026-12-08; the draft only at its permalink, noindex, not in the sitemap |
| 2 | EN `privacy/2026-12-17.mdx` (draft): 2026-12-08 plus sections 1–9 of the brief | Codex, lead | every claim traceable to a D-entry, API.md, COACH.md, a PR or the app's docs; every assumption listed in the PR body |
| 3 | DE `privacy/2026-12-17.mdx` (draft), the same sections | Codex, lead | `tests/legal.test.ts`, german-paths tests green |
| 4 | Naming lists: 2026-12-17 in every Go list (+ `scripts/check_api.py`) | Codex, lead | `go test ./internal/model/...` and the policy-list tests green; `PRIVACY_POLICY_VERSION` unchanged |
| 5 | API.md changelog row; LEGAL_CHECKLIST §4 entry with the open items marked | Codex, lead | `make check-api-doc` |
| 6 | Web tests: lighthouserc, hosting, output list the new permalinks | Codex, lead | `make web-test web-build` |

## Risks

- Listing 2026-12-17 opens gates only once accounts consent to it; consent accepts only the version in force, so the
  lists are inert until the publish PR (checked in the code, ticket 4).
- `NamesSexInStrain` gets its first version: Strain starts using sex for accounts that consent to 2026-12-17. An
  owner-reversible call (drop it from the list before the publish PR).
- GPS, BLE, C2 (service), Garmin and M12 are not built or not merged; their sections follow the contracts or the
  brief, with assumptions in the PR body.

## Rollback

Nothing is in force: close the PR or drop the draft files. After the publish PR: forward only (a corrected version).

## Needs the owner (later, the publish PR)

1. `scripts/sql/consent_smoke_account.sql` with 2026-12-17 (OPERATIONS), right before the merge that moves
   `PRIVACY_POLICY_VERSION`.
2. That PR also moves `privacy-versions.json`, `config.env`, compose, `status: published`, and `CONNECT_MIN_POLICY_VERSION`.
3. The app's own lists (`ConsentState.profileBodyVersions`, `AnalyticsCatalog`) gain 2026-12-17 in an app PR.
