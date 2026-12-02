# Review — contract PR #281 (2026-11-30)

## code-reviewer (read-only)
All SCORING.md vectors recomputed by hand: hold. Swift compiles, additive.
- **B1 blocker** muscular added to the form without its own 21-day gate: a new lifter's first week reads `fatigued`;
  D331's "never contradict" is false (cardio above + muscular below can sum to fresh). → add muscular only while its
  `state` is not null; reword D331; vector. **Fixed.**
- S2 `DailyScore.status` next to `state`/`scoring_state`/`coverage.status` → rename `athlete_status`. **Fixed.**
- S3 load of D − 1 when D − 1 has no row → computed regardless of a row. **Fixed.**
- S4 `PUT normal` underspecified (from? future remainder? correcting one past period) → `normal` paints `[from, until]`
  like the others. **Fixed.**
- S5 order of checks; consent `warn`. **Fixed** (400 → 422 → 404 → 403; mode always on).
- S6 merge moves Art. 9 data into an account without that consent → dropped. **Fixed.**
- S7 coaching: today vs the briefing's `local_date` → the briefing's `local_date`. **Fixed.**
- S8 check-in recovery is 0–100. **Fixed.**
- S9 `no_hrv` watch users never get a target → only `short_history` (or an unknown reason) withholds it. **Fixed.**
- Nits: "always 4.0 apart"; "overlaps"; one ordering (newest first); non-negative modulo; `updated_at` of changed
  neighbours. **Fixed.**

## security-privacy-reviewer (read-only)
- **B1 blocker** periods older than 365 days stored but not returned (Art. 15/20, 5(1)(e)) → `GET` returns every
  period. **Fixed.**
- S2 D331 "no privacy change": §3 itemises computed values → the January text names the three. **Fixed (D331, D332 lines).**
- S3 sick mode uses the coaching plan, which §3 says is not in the policy → the January text describes it; a stored
  status already implies consent to that version, so no earlier effect is possible. **Fixed (D332).**
- S4 spell out the gate: ignores `CONSENT_ENFORCE`, re-checked in the writing transaction, one list, order. **Fixed.**
- S5 merge consent. **Fixed** (as code-reviewer S6).
- S6 `owned()` in delete_test is by hand → in the implementation brief. **Implementation.**
- S7 no status/date in logs, metric labels, traces, push, admin tools, PostHog; a log test. **D332 + implementation brief.**
- S8 January text: §2, §8 retention line, §8 erase list, §9 the app's export. **Fixed (D332)**; the export is the app's → app note.
- S9 a test that every privacy version from the first naming one is in both lists. **Implementation brief.**
- Nit §12 "a suggested strain range". **Fixed (D332 lines).**

## Re-verify at 64d75e5
- code-reviewer: every item fixed, vectors recomputed; nit: no environment can store a status before January →
  tests inject the list, the smoke asserts 403. **Fixed (D332).**
- security-privacy-reviewer: every item fixed. New should-fix: stored periods still take effect after a consent
  withdrawal (Art. 7(3)) → effects need the flag **and** a naming consent. **Fixed (API.md, D332).** Nits: §13
  changelog line (D332), the log test covers all output incl. 422 (implementation brief).

# Review — implementation PR #287 (2026-11-30)

## security-privacy-reviewer: no blockers
- S1 the log test never reaches the store's error path → a store test that statusStoreError hides the cause.
- N2 exported `policyOverride` → documented test-only. N3 the write re-checks consent, not the flag: harmless (every
  read checks the flag) → D332. N4 a 403/404 on PUT reveals "tried a non-normal status" → accepted in D332.
## code-reviewer
- B1 Postgres tests never ran → CI test/smoke must be green (they run there).
- S2 `N2RGuidance` misses the sick mode. S3 the 2-hourly freeze captures a sick day's deficit plan, which then feeds
  adherence and tuning. S4 the n2r.budget sick path is untestable (hard-coded list). S5 the status routes are not in
  the beta gate's open list (GET/DELETE must always work).
- Nits: merge drops whole overlapping periods (reword), destination grant before copy (D332), `status_sick` only with
  a plan, stale codex-notes line, no target on a day without a score row (accepted: Today reads scored days).

## Outcomes (fix commit after 1ee7249)
- B1: config_test (flag in want), roles_test (0081 table), the merge test on the default store (exec mode cannot
  encode uuid[]); CI decides.
- S1 TestStatusStoreErrorsHideTheCause. N2 comments. N3/N4 D332.
- S2 N2RGuidance runs sickForBriefing (coachingBriefing takes the policy and a separate briefing bool). S3 the freeze
  stores the shown sick plan (RecoveryOff keeps it). S4 package var namesAthleteStatus;
  TestSickModeReachesGuidanceBudgetAndFreeze covers briefing, guidance, n2r.budget and the freeze, flag off/on and
  the published list. S5 GET/DELETE /v1/me/status in gateOpen; API.md and D332.
- Nits: merge wording (API.md, D332), destination grant (D332), status_sick only with a plan, codex-notes marked.

## Codex round 1 (3be8872, 2026-11-30)
- [high] Frozen sick-mode plans bypassed the flag and consent (S3's freeze stored the sick plan). Fixed: the freeze
  stores the status-independent plan plus a `protective` variant for every day; loadCoaching applies it per date via
  sickStatusDays (flag, current naming grant, sick period), frozen or live. TestFrozenSickDayFollowsTheStatusGate:
  the row is identical with and without the status; a later read across flag off, withdrawal, a non-naming grant,
  regrant and status deletion.
- [medium] PutStatus under a replacement grant. Fixed: the handler passes `u.Consent`; under lockApply `sameGrant`
  plus naming for non-normal writes. TestStatusWriteRequiresTheAdmittingGrant (withdraw + regrant same version).
- Also: the protective plan set `train_low` on a sick day with optimal readiness; `!protective` added,
  TestStatusSickNeverTrainsLow.
- Migrations renumbered 0080/0081 → 0081/0082 (#283 holds 0079 and 0080).
