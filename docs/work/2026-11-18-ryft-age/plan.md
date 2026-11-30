# RYFT Age (M8) in App Store 1.0 (2026-11-18)

(Copied verbatim into `plattform/` from the head-architect's brief of 2026-11-30; the paths are in the RYFT root.)

The research behind this: `docs/research/2026-11-18-analytics-research.md` (sections 3, 8, 9). The paper:
`docs/research/2611.08568v1.pdf` (Coachable Health Age; Methods 4.1 and Supplementary Table 1 hold every number).

## The user's decisions (2026-11-18)
1. v1 is the paper's formula **unchanged**: four core inputs, VO₂max and sleep regularity when available. No strength term, no weights
   of our own.
2. RYFT Age moves from May–June 2027 **to the App Store launch in February 2027**.
3. Resting HR is HealthKit's daily value. That is `daily_scores`' resting HR today (`loadNight`), so nothing changes.
4. Sex and body weight are asked **at onboarding** ("About you", next to birth year).

## Goal
An age-equivalent from habits and fitness. Every year is traceable to one input, there is a what-if, the formula is documented openly,
and it ships in 1.0 behind `age.enabled`.

## What each fleet does
| Fleet | Work | PRs |
|---|---|---|
| Platform | daily inputs (active-zone minutes, sleep midpoint) with a model bump; profile fields and the body-mass sample type; the model, weekly rows, `GET /v1/age`, the flag, `docs/RYFT_AGE.md` | P1, P2, P3 |
| App | onboarding and Profile fields, body mass from Apple Health; the RYFT Age screen behind the flag | A1, A2 |

Briefs: `docs/briefs/2026-11-18-ryft-age-plattform.md`, `docs/briefs/2026-11-18-ryft-age-app.md`.

## The contract (platform first, additive)
- `PATCH /v1/me`: `sex` (closed enum, nullable), `weight_kg` (nullable). `User` carries both.
- `POST /v1/sync`: sample type `body_mass` (kg).
- `GET /v1/age`: status, age, delta, interval, trend, components, options, history, model version.
- `GET /v1/config`: flag `age.enabled`.
- `details` on a day: the day's active-zone minutes and sleep midpoint (new keys; `zone_minutes` keeps its five zones).

## Order
1. **P1** platform: daily inputs + model bump + rescore. Touches scoring only; can run in December next to M3.
2. **P2** platform: profile fields + `body_mass` + the privacy text (see Needs you). Its API.md changelog entry unblocks **A1**.
3. **P3** platform: the model, the weekly rows, `GET /v1/age`, the flag, the doc. Its changelog entry unblocks **A2**.
4. **A1** app, after P2 is merged. **A2** app, after P3 is merged and after the Nocturne redesign PRs it would collide with.
5. Flag on for the user's own account → two weeks of his own numbers next to the paper's worked examples → flag on for testers →
   on for everyone with 1.0.

Neither brief is delegated yet. The platform is mid-way through beta readiness (`docs/work/2026-11-18-beta-readiness/plan.md`), and the
app is on `chore/domain-ryftlab` with #109 on hold.

## Acceptance
- Platform: the pinned vectors in the brief pass; a synthetic 90 days gives components that sum to the delta; a user without sex or
  weight gets an age without the fitness component; under 18 gets `unavailable`; two valid weeks give a `preliminary` age; `make smoke`
  covers `GET /v1/age`.
- App: fixture-decoding tests for every new shape; the screen renders locked, preliminary, partial and full from mock data; the flag off
  or `unavailable` shows nothing at all.
- Both: no disease, risk or diagnosis wording anywhere; no competitor's feature name in code, API, strings or commits.

## What gives way
January already holds M4b, M6a and M12; February holds M11 and the launch. Proposed: the load model and Behavior Impact v2 (research
note, section 4, #1 and #4) wait until after the launch. Nothing on the roadmap itself moves yet. If January gets tight, M6a is the
milestone with the least launch value.

## Needs you
- **C2 privacy text:** decided 2026-11-18, C2 carries sex, body weight and RYFT Age. The draft for legal review is in
  `docs/work/2026-11-18-privacy-c2/`. If C2 is in force when P2 starts, P2 changes no privacy text.
- Merges of P1–P3 and A1–A2; the rescore after P1's deploy (the model bump rule, SCORING.md → Model version).
- A device test of onboarding with and without a weight in Apple Health.
- The flag: on for your account first, then testers, then everyone.
- Before launch: one read of the screen's wording against App Store review guideline 1.4.1 and the "no medical claims" rule.

## Decided 2026-11-18 (second round)
- **Under 18: nothing.** No card, no entry, no explanation. The API answers `unavailable`.
- **Everyone with data sees an age.** Thin heart-rate coverage never hides or locks it. Zone minutes can only earn years (0 to −2.68),
  so the measured minutes count and the component is marked `limited`, with the hint that recorded workouts count in full. The
  threshold for the label is the platform's choice (a D-entry); it no longer needs the user.
- **Preliminary age** (head-architect's proposal from that principle, the user can veto): from 2 valid weeks the age is shown as
  `preliminary` with its wider range; from 5 valid weeks it is the full one. A complete day needs steps and a night; heart rate is
  not required. Only an account without a birth year, or with less than 2 valid weeks, sees the locked card.

## 2026-11-30: what changed, and the briefs to delegate
- **New briefs** in today's format (Codex drafts, the lead owns): `docs/briefs/2026-11-30-ryft-age-plattform.md` (RFT-141) and
  `docs/briefs/2026-11-30-ryft-age-app.md` (RFT-142). The two briefs of 2026-11-18 are superseded.
- **The reference for every number** is now `science-and-data.md` in this folder (project doc `docs/RYFT_AGE.md`): the evidence per
  input, the formula, the data each input is computed from, where RYFT differs from the paper, the confidence, the test vectors.
  Checked against the PDF and recomputed on 2026-11-30.
- **P2 is done:** `sex`, `weight_kg` and the `body_mass` type are on `main` (D306, D315). The platform's work is now the contract,
  the active-zone minutes per day, then the model and `GET /v1/age`.
- **New in the contract:** a `quality` per input (measured, estimated, missing) and a `confidence` for the age. A night from the
  morning check-in counts as estimated sleep.
- **Dates:** platform by 23 December, visible to testers with the beta update on 18 January, App Store 1.0 in February.
- **Free:** all of `GET /v1/age`. Nothing depends on RYFT Plus.
- **Needs you, added:** the January privacy version must name RYFT Age before `age.enabled` goes on for anyone; the rescore after
  the active-zone-minute PR is deployed.
