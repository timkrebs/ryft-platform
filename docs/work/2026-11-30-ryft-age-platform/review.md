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

## PR A #292 and PR B #293, review round 1 (2026-11-30)

Reviewers: code-reviewer (A), code-reviewer (B), security-privacy-reviewer (A+B; confirms S-B1, S-B2, S-S2, S-S3,
S-S4, S-N3 closed; S-S1 closed but for I-B2), sre (B). Owners: **SC** scoring-scientist (A worktree), **BE**
backend-engineer (B), **L** lead, **AC** contract.

| # | Sev | PR | Finding | Fix | Owner | State |
|---|---|---|---|---|---|---|
| I-A1 | blocker | A | `web/content/science/en.mdx` pins model 2026.11.2 (`web/tests/science.test.ts:23` red) | bump the page to 2026.11.3 with a line for the change | L | open |
| I-A2 | should | A | No engine test with a naming grant: the wiring (`compute_steps.go:282-296`: night, `visibleOverlappingWorkouts`, dups, rhr/maxHR) is untested | Engine test with `namesRyftAge` injected, a birth year, a hidden average-only duplicate, a workout from the day before across midnight, a measured night; assert stored `details` | SC | open |
| I-A3 | should | A+B | `adultOnDay` reads `birth_year` under `lockApply`, but a birth-year-only PATCH takes no lock in A | `SELECT birth_year … FOR SHARE` (identical hunk in both) | L | open |
| I-A4 | nit→fix | A+B | `ageStoreError` wraps every `UpsertDailyScore` failure once keys are admitted (hides unrelated scoring failures) | wrap only the `adultOnDay` error (identical hunk) | L | open |
| I-A5 | nit | A | `SCORING.md` documents PR B's code (RYFT Age section) | move the section to PR B | SC (A), BE (B) | open |
| I-A6 | nit | #290 | Bounds wrong on a 25-hour day (≤ 2,880 / 1,440) | "the day's length" in API.md | AC/L | open |
| I-A7 | nit | A | changelog `date` = merge day | Needs you: update if the merge slips | L | noted |
| I-B1 | blocker | B | Upsert `WHERE` ignores a fitness-only change (`ryft_age.go:342`): every read recomputes, writes nothing, stale `expected` survives a cleared weight | `OR w.components IS DISTINCT FROM EXCLUDED.components` (or drop the condition); store test with only the fitness part changed | BE | open |
| I-B2 | should | B | Save rechecks grant and birth year, not sex/weight: a PATCH clear between snapshot and save is re-inserted (S-S1 not fully closed) | pass the snapshot's `ageProfile`, compare under `lockApply`, new closed reason `profile_changed`; test | BE | open |
| I-B3 | should | B | Sweep: full scan of `daily_scores` per tick, correlated consent probe per row, one unbatched UPDATE, no deadline of its own (45 s tick budget) | select failing accounts from `users` first, strip per `user_id` (PK range), adult rule as `d.day < make_date(u.birth_year + 19, 1, 1)`, own `context.WithTimeout` (8 s), after coaching or bounded | BE | open |
| I-B4 | should | B | Smoke hard-codes 403 with the flag on: breaks (and rolls back a good deploy) once January's version names RYFT Age | Go: 403 only while `!model.NamesRyftAge(conf.PrivacyPolicyVersion)`, else 200 with a `status`; bash likewise | BE | open |
| I-B5 | should | B | Save on `r.Context()`: a client disconnect logs `reason=error` at ERROR (`ryft_errors` noise); a slow statement holds the response | `httpx.Detach(ctx, 3s)` around the save; context errors → reason `canceled` at WARN; OBSERVABILITY | BE | open |
| I-B6 | should | B | `lockApply` held across ~19–60 sequential round trips on a first read | one `pgx.Batch` (or `INSERT … SELECT unnest`) for the upserts | BE | open |
| I-B7 | note | B | Due-ness compares the global scoring model: every scoring bump recomputes all stored weeks on next read | accepted: a scoring bump can move day inputs; ~0.2 s CPU once per account | L | accepted |
| I-B8 | nit | B | `strings.Replace(currentConsentSQL, "$1", …)` fragile | test that the SQL holds `$1` exactly once | BE | open |
| I-B9 | nit | B | OPERATIONS "a clear included" for birth year (cannot be cleared; the strip-all branch is dead) | fix the doc; drop or comment the dead branch | BE | open |
| I-B10 | nit | B | Rollback SQL lacks the sweep's no-birth-year/adult conditions; a failed read (503) logs nothing; runbook: alert mapping (`step="ryft age sweep"`), the grant check and the canary after deploy | OPERATIONS/OBSERVABILITY lines; one fixed line for a failed read with a closed reason | BE | open |

**State after round 1 fixes (2026-11-30):**
- PR A, commit 8fa7a3f: I-A1, I-A2 and I-A5 fixed (the A side). I-A3 is resolved by a comment rather than `FOR SHARE`, which would need UPDATE on `users` for the scoring role: the serialization relies on PR B's `lockApply` for a birth-year PATCH, and on the rule that no naming version ships before PR B (privacy-note.md). I-A4 is fixed: only the birth-year read is wrapped, identically in both PRs.
- PR B, commit 774562e: I-B1 to I-B6 and I-B8 to I-B10 fixed, plus I-A5 (the B side). I-B7 is accepted.
- #290: I-A6 fixed (the bounds on a 25-hour day). I-A7 is in Needs you.
- The Postgres-backed suites run in CI only. Neither an agent nor the lead could start a scratch server in this headless run.
