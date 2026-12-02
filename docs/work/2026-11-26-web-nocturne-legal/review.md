# Review — PR #251 (code-reviewer, one pass, 2026-11-26)

Nothing blocks. The reviewer opened all 8 distinct legal-page images under `shots/` and could read no personal details in any of them. AASA `/journal/*`, CSP,
storage, dark-only, fonts, tokens, budgets and tests were checked and are sound.

| # | Sev | Where | Finding | Fix | State |
|---|---|---|---|---|---|
| A1 | should | `web/src/components/insight.module.css:18` | On the glow card the severity word is text-secondary, about 4.1:1; the app uses ink (`InsightTile.swift:44`). `contrast.test.ts` doesn't check glow tiles | `.glowWord { color: var(--text-primary) }` | fixed |
| A2 | should | `instruments.module.css:35, 44-52`; `Home.module.css:351-367`; `ui.module.css:136` | Opacities sit outside `nocturne.css`, so nothing tests them against the app | Move them into `nocturne.css` with test rows | open, follow-up |
| A3 | should | `e2e/visual.spec.ts:76` | The mask is chosen by pattern, and nothing checks that it hit | Mask the whole first section on `/terms` and `/privacy*`, and check that at least one element was masked | open, follow-up |
| N | nit | `nocturne.test.ts:835, 838, 851`; `nocturne.css:20` (an unused variable); `Home.module.css:95` (tracking); `admin.css:56, 158, 182` (teal); NOCTURNE P1 "byte-identical" (untested) | — | — | open, follow-up |
| D | follow-up | `Screenshot.tsx` (move `DeviceFrame` out), `src/data/screenshots.json`, `scripts/screenshots.mjs`, `public/screenshots/` (70 files, deployed, nothing links to them) | Dead code | A cleanup PR | open |
| X | outside this PR | The live privacy 2026-10-26 names AWS and browser storage | — | PR #252 (privacy 2026-11-26) | in #252 |

# Review: the merge of main (`985088a4`, code-reviewer, 2026-12-02)

Nothing blocks. Legal texts, `config.env` and `docker-compose.yml` are identical to main. Every class the legal header
uses exists, with no leftover `.shot`, `Todo` or `Screenshot`. Nothing references a removed token. The site's copy matches
privacy 2026-12-01 and never mentions RYFT Age. CI is green on `985088a4`: web-checks, and web-e2e with Playwright,
axe, check-hosting, links and Lighthouse. The new images come from that run. The current privacy and terms texts name
no person, and the Impressum image is fully masked.

| # | Sev | Where | Finding | Fix | State |
|---|---|---|---|---|---|
| B1 | should | `web/src/views/Home.tsx:195`, `Styleguide.tsx:181` | The sample Recovery tile shows "%". Recovery is a 1–100 score (the metrics audit says no % on recovery), but the app's `TodayTiles.swift:249` shows % too | Decide app-wide: drop the % in the app first, then here | open, owner |
| B2 | should | `Styleguide.tsx:29` | The type sample `82 %` reads as a recovery value | Use a sleep value | open, follow-up |
| B3 | nit | `messages/en.json` | `legal.steps.alt`, `home.today.strainScale`, `features.*.alt` and `scores.shots` are unused | Delete them | open, follow-up |
| B4 | nit | `Legal.tsx:107` | A comment still names the app's Account card | Reword it | open, follow-up |
| B5 | nit | `Styleguide.tsx:33` | The caption sample says model 2026.10.1, but the current model is 2026.11.3 | Update it | open, follow-up |
