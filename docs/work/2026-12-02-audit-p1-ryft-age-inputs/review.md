# Review: audit P1, RYFT Age inputs (RFT-173, D339)

2 December 2026. Codex drafted (one run); the lead checked behaviour; code-reviewer and scoring-scientist read it.

## Lead (behaviour)

- Codex removed the `daytime_heart_rate` need for a zone component without heart rate: an iPhone-only window would
  have said `more_days` (API.md's no-watch example says `daytime_heart_rate`). **Fixed:** `summary.hrDays`; fewer than
  4 days with any heart rate → `daytime_heart_rate`, else `more_days`; pinned in `TestInputQualityPins`; API.md needs
  table updated.
- Hand-recomputed: B-15 (rhr 60, max 190; 150 bpm = 69 % HRR, weight 2; 100 bpm = 31 %, weight 0): 1,438 × 2 + 1 × 2
  = 2,878; inside-start 3 × 2 = 6; overlapping 0 + 2 + 2 + 2 × 2 = 8 — all as the tests pin. B-14: 210 → −1.394,
  420 → −2.388. B-3: 70/·/62/· → 2 own days → `missing` (before 66 bpm, +0.326). B-4: 5.85 h → +0.240; 6.5 h → 0.

## code-reviewer: no blocker

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | should-fix | API.md `details` row lost the D20 "keys stay as they are" promise; `heart_zone_minutes` row lost "3,000 on a 25-hour day", "not tied to `age.enabled`", "Not `zone_minutes` …" | fixed |
| 2 | should-fix | D339 rollback: deploying forward again after a rollback leaves 2026.11.3 rows; stored weeks recompute to locked and are deleted, weeks 13–52 not rebuilt → the 400-day rescore is needed again before anyone reads RYFT Age | fixed (D339, RYFT_AGE §12) |
| 3 | nit | `TestHeartZoneExcludesDaysWithoutHeartRate` passes on the unfixed code (it feeds absent keys directly) | comment says so; the fail-before proofs are named |
| 4 | nit | STATUS.md pointed at the untracked CODEX_NOTES.md | fixed |
| — | golden | user-a 2026-10-21 needs `rhr_carried` and `sleep_in_bed_only`; user-b 2026-10-14 and 2026-11-02 need `rhr_carried` | applied by hand; CI's TestGoldenScores confirms |

## scoring-scientist

- B-4 as implemented matches the rule; no paper constant moved; the `limited`-at-0 / `missing` logic is OK.
- Changelog text replaced with the scientist's EN/DE wording (whose average; "Herzzonen-Minuten"; time in bed).
- §10 and D339 gain the regularity remark (in-bed nights from a fixed schedule can make regularity look better).

## Architect's Codex review (adversarial, against `origin/main`, head `5d231422`): blocked

| # | Severity | Finding | Outcome |
|---|---|---|---|
| A1 | high | `heart_zone.go`: `avg_hr=0` and zero/omitted-value heart-rate samples count as measurements → stored zero days, RYFT Age mean halved (B-14 again) | reproduced (`TestHeartZoneMissingIsNotMeasured`: 0/60, heart rate true); fixed: `heartRateInterval` (BPM > 0, positive length); an average needs `avg_hr > 0` |
| A2 | high | `store/ryft_age.go`: in-bed-only nights sum overlapping same-source in-bed segments (23:00–05:00 + 00:00–06:00 = 720 for 420) | reproduced (`TestSummarizeSleepInBedUnion`, `TestAgeInBedOnlyNightUsesTheStoredUnion`: 720); fixed: `details.sleep_in_bed_union_min`, the Age read uses only it; `TestEngineAgeInBedUnion` (CI) |
| A3 | high | 400-day rescore leaves up to 55 input days of the 52-week history unrescored; a read rewrites or deletes stored weeks from partial data | reproduced (`TestAgeKeepsStoredWeeksUntilTheirWindowIsRescored`: 52 deletes); fixed: `ryftage.RescoreDays` 455, rescore in ≤ 400-day chunks, a stored week is served as stored until its window is rescored |
| A4 | medium | `heart_zone.go`: two samples at one instant count as coverage, the workout average is dropped, no interval remains | reproduced (same test: 0 for 60); fixed: `sampledWorkout` needs a usable interval |
| — | text | changelog EN/DE: the heart-zone average leaves out days without heart rate; steps and sleep still use them | fixed |

## code-reviewer on the fix round: no blocker

| # | Severity | Finding | Outcome |
|---|---|---|---|
| R1 | should-fix | SCORING.md (2026.12.1 row and its rescore note) and `scripts/rescore_all.sh` still say 400 days | fixed |
| R2 | nit | `ryftage/window.go` `hrDays` counts `AllHR > 0` (Strain's `hr_minutes` still counts 0 readings): a zero-only day hints `more_days`, not `daytime_heart_rate` | left (a hint only; Strain unchanged by rule) → owner |
| R3 | nit | before the rescore, a Sunday `end` whose stored week is held can show a locked headline next to that week's stored age | left (pre-rescore only, flag off) → owner |
| R4 | nit | API.md `heart_zone_minutes` row still defines "no heart rate" without the reading-above-0 rule | fixed |
| R5 | nit | accounts the job skips (no consent) keep weeks whose window reaches days 401–455 until they age out (≤ 8 weeks) or the job reruns | left, bounded → owner |
