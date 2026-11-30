# RFT-141 · reviews

## Contract PR #290 (commit 4d301b6), 2026-11-30

Reviewers: code-reviewer (no blockers; arithmetic of every example recomputed by hand and correct),
security-privacy-reviewer (2 blockers). Owners: **AC** = api-contract-owner (`docs/API.md`), **PA** = platform-architect
(`DECISIONS.md`, `RYFT_AGE.md`, `design.md`, `plan.md`, `privacy-note.md`), **IMPL** = PR A / PR B after Codex.

| # | Sev | Finding | Resolution (lead) | Owner | State |
|---|---|---|---|---|---|
| S-B1 | blocker | Per-day `heart_zone_minutes`/`hr_minutes_awake` gated on consent only: stored for 16–17-year-olds and for flag-off accounts once January's version is in force (policy §11 admits 16+; §2 "nothing until available") | Store the keys only with a birth year and **year(day) − birth_year ≥ 19** (the same "certainly 18" rule as S2), rechecked under `lockApply` with the grant. Not tied to the flag: the per-day value is a **day measure of its own for consenting adults**, served on the day routes as typed fields (S-B2), and §3 names it so; §2's "not yet available" covers RYFT Age only | PA, AC, IMPL (A) | PA docs fixed (D334, D336, design §8, privacy-note); AC, IMPL open |
| S-B2 | blocker | Per-day keys stuck after a withdrawal / non-naming grant (stored, not served, never cleared); not in the app's export (`DailyScore` has no `details`) | `RevokeConsent` and the tick's sweep strip both keys (`details - 'heart_zone_minutes' - 'hr_minutes_awake'`), needing **migration 0085: `GRANT UPDATE (details) ON daily_scores TO ryft_api`** (column grant only). Additive typed `DailyScore.heart_zone_minutes`, `hr_minutes_awake` (int?, same serving rule) so the export carries them | PA, AC, IMPL (A: fields; B: erasure, 0085) | PA docs fixed (D336, design §4/§6, plan); AC, IMPL open |
| S-S1 | should | Cleared sex/weight survive in weekly rows (`expected` + `chronological_age` solve back; digest hashes profile fields) | Profile fields leave the digest; **any `PATCH /v1/me` that changes `sex`, `weight_kg` or `birth_year` deletes all the account's rows** in its transaction (it already takes `lockApply`); rebuilt on the next read | PA, AC, IMPL (B) | PA docs fixed (D336, design §4/§6); AC, IMPL open |
| S-S2 | should | year(E) − birth_year lets a real 17-year-old get an age for up to a year | **Available from year(window.to) − birth_year ≥ 19** ("certainly 18"; the year-only birth date cannot tell 17 from 18 in the year one turns 18). `unavailable` below. CHECK stays ≥ 18. The weekly rows likewise | PA, AC, IMPL (B) | PA docs fixed (D333 status and pins, D336, RYFT_AGE §5, design §7); AC, IMPL open |
| S-S3 | should | "On request" export while the flag is off has no real path | OPERATIONS gets an operator export (one SQL producing the `history` shape for one account) in PR B; D336 names it | PA, IMPL (B) | docs fixed, IMPL open (D336; the SQL sketch in design §4) |
| S-S4 | should | Clearing `birth_year` leaves rows until the sweep | Covered by S-S1 (any birth-year change deletes all rows); `birth_year_missing` returns `history: []` and reads no table (pinned) | AC, IMPL (B) | open (D336 and design §7 carry it) |
| S-S5 | should | Privacy note gaps: §3 `hr_minutes_awake` (wear time), check-in as a sleep source, birth year always used; §8 what a row holds and the per-day retention; §9 the per-day values, digest not exported | Add all to `privacy-note.md` | PA | fixed (docs) |
| S-N1 | nit | Access log size/code marks minors and missing birth years | Accepted: the operator's access log only; noted in D336 | PA | fixed (docs) |
| S-N2 | nit | "active-zone minutes" left in DECISIONS/design | Reword to heart-zone minutes | PA | fixed (docs) |
| S-N3 | nit | `NamesRyftAge` row in `TestSensitivePolicyVersionsMatchPublishedPrivacy` | In PR A/B | IMPL | open |
| C-1 | should | Two seeds: D335 (FNV over id, `ryft-age`, E) vs D336 (`user_id, week_end, model_version`) | **D335's layout** everywhere | PA | fixed (docs) |
| C-2 | should | Day keys' consent rule contradicts itself ("always present from 2026.11.3" vs consent-gated); "stored and served alike" | Reword: stored only under a naming grant for an adult (S-B1); served only while the current consent names it; stripped at a withdrawal (S-B2) | PA, AC | PA docs fixed (D334 keys and gate, D336); AC open |
| C-3 | should | Rescore note says PR A's rescore fills the days | The rescore that fills them runs **after the January version is in force**; PR A's rescore is the routine one | PA | fixed (docs) |
| C-4 | should | Brand: `plan.md` PR A title "active-zone minutes"; D336 wording | "heart-zone minutes" | PA | fixed (docs) |
| C-5 | should | A check-in completes a day only while `recovery.checkin` is on | Add the condition to API.md | AC | open |
| C-n1 | nit | D336 "90 days" | 91 | PA | fixed (docs) |
| C-n2 | nit | D336 "plus the shown years" vs API "minus `years_gained`" | Align on the API's | PA | fixed (docs) |
| C-n3 | nit | D336's `400` step not in the API table; API ignores unknown params | Drop the 400 step from D336 | PA | fixed (docs) |
| C-n4 | nit | RYFT_AGE.md "50th and 950th" | `sorted[50]`, `sorted[949]` | PA | fixed (docs) |
| C-n5 | nit | Ex3's headline equals the Sunday row though E and seed differ | Make ex3's `to` the Sunday (a Monday read) | AC | open |
| C-n6 | nit | Examples don't state the weekly spreads behind targets (ex1's target 480 vs 450 at the floor) | State each example's spreads | AC | open |
| C-n7 | nit | "before its 18th year" unclear | Write the rule as arithmetic | AC | open |
| C-n8 | nit | Swift `RyftAge.init(from:)` inside the struct removes the memberwise init | Move to an extension | AC | open |

PA's pass (2026-11-30) added, beyond the rows: a week is also due when its fitness component, recomputed from the
current profile, differs from the stored one (a HealthKit weight or `sync.fitness_types` that changes without a
`PATCH`, now that the digest holds no profile field); a birth-year `PATCH` also strips the day keys of the days the
new year fails; D334's changelog summaries say the day value needs the consent (adults only); the January privacy
lines live only in `privacy-note.md`, and design.md no longer carries a copy of D336.
