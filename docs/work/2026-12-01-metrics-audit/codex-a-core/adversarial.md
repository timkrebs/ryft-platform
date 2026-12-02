# Part A: Codex adversarial read (docs against code), triaged

Codex (`task --fresh --effort high`, one round, read-only, from the worktree at `a629381`) read the ARCHITECTURE,
SCORING, API and science-page sections of part A against the code and returned 70 numbered hits with its own
severity labels. Copying its raw output into this folder was refused (the output file is outside the session's
directories); the hits are condensed below. A hit counts only once reproduced (a synthetic vector run against the
production function, or, where the path is not a pure function, the code read line by line). Codex's severities are
its own; the verdicts are the scoring-scientist's (findings-a-core.md).

Status: **dup** = already a finding; **repro** = reproduced, becomes a finding; **no** = not reproduced or not a
defect; **doc** = the doc already says it; **out** = outside part A, handed to the part that owns it; **open** =
pending reproduction.

The 48 open rows were reproduced by the scoring-scientist on 1 December 2026: vectors in scratch tests in
`internal/scoring` and `internal/insights` (deleted after the run), or the code read line by line ("code read").
Result: **25 repro, 16 no (4 of them documented as forthcoming), 7 doc**; none is left open.

| # | Codex's claim (condensed) | Codex sev | Status | Finding |
| --- | --- | --- | --- | --- |
| 1 | `DedupSources` buckets by sample start hour; a phone sample 09:55–10:05 and a watch sample from 10:00 both win → steps/energy double-counted | S1 | repro | A-22 · vector: phone 09:55–10:05 500 (+ 09:10 10) and watch 10:00–10:10 500 (+ 10:10 10): each source wins its own hour → `DayTotal` 1020 for one walk of 500 |
| 2 | Workout and day HR can take different sources per hour (UTC-hour buckets, day gets local-date samples, workout the bucket) | S1 | repro | A-22 · vector (Asia/Kolkata, +05:30): the day's first bucket is half an hour; day strain picks the ring (30 samples), the workout over the same minutes the watch (13) |
| 3 | Steps/energy sum whatever unit and sign ingest accepted (kJ as kcal, negative steps) | S1 | no | `value` units are fixed by the contract (API.md:849-859, `unit` informational); the app converts. Ingest hardening, not a scoring defect |
| 4 | "The denser source is the one that was worn": density ≠ wear | S3 | dup | A-19 |
| 5 | Workout changelog promises broader dedup than the 80 % overlap rule | S2 | no | the 2026.10.3 line summarises the documented 80 % overlap rule (SCORING.md:77-84) |
| 6 | The 48 h duplicate limit is a lookback, not a duration cutoff | S2 | no | the read starts dayStart − 48 h (`workout_dups.go:46-47`): every recording ≤ 48 h that overlaps a day's row is seen |
| 7 | Recovery/readiness without heart rate (sleep alone) | S1 | dup | A-07 |
| 8 | API's 60-min sleep floor for `sleep_performance` absent | S1 | no | no (documented as forthcoming): `coverage` and its floors come with `connect/scoring` (API.md:2314-2316, SCORING.md:1329-1330); doc nit: the floors table (API.md:2337-2346) carries no marker of its own |
| 9 | API's 120-min sleep-HR floor for RHR absent | S1 | no | no (documented as forthcoming), as #8 |
| 10 | Coverage/finality described as functioning; no `coverage` key | S2 | no | no (documented as forthcoming), as #8; MORNING_SCORE waiting for `final` is notify's |
| 11 | RMSSD/Connections HRV model in API.md is prospective | S2 | no | no (documented as forthcoming): RMSSD "from the platform PR `connect/scoring`" (API.md:2209, 6281) |
| 12 | "Overnight" readings: HRV −1 h/+2 h around sleep; RHR is the day's latest reading | S2 | repro | A-29 · code read: HRV/resp/SpO₂ averaged sleep −1 h…+2 h (`compute_steps.go:116-125`), RHR the day's last reading else yesterday's (`:95-106`); ARCHITECTURE:334 "overnight" states neither |
| 13 | A second source moves averages "slightly": equal weighting can move it a lot | S3 | repro | A-23 · code read + arithmetic: watch 3 × 42 ms + ring 24 × 70 ms `hrv_sdnn` → mean 66.9 (+59 %), HRV sub-score 96 instead of 50 against a watch-only baseline |
| 14 | No-history z = 0, flat history fallback, n−1 SD, baseline display rounding | S2 | dup (part) | A-06 |
| 15 | Fallback spreads 0.18/3.5/1.0 have no cited population | S4 | repro | A-27 · 0.18 / 3.5 / 1.0 (`algorithms.go:13-18`) called "typical population spreads", no source; a between-person spread stands in for a within-person SD |
| 16 | Calibration counts stored rows incl. empty ones and `resting_kcal`; a pair can drop out of the 30 | S2 | repro | A-24 · code read: `persist` always upserts (`compute_steps.go:555-559`), rescore walks every calendar day (`cmd/scoring/rescore.go:58-60`), `ScoreHistory` LIMIT 30 over all rows → after a rescore a 10-day gap takes 10 of the 30 slots; `W` also counts `resting_kcal` (`store.go:1037`) |
| 17 | A stored zero HRV/RHR next to `no_hrv` | S2 | repro | A-30 · vector: a stored resting HR of 0 → `strainRHR` uses 0, 16 h at 70 bpm → strain 16.9 instead of 0.0; `hrv_ms` 0 served next to `no_hrv`. No realistic source writes 0 |
| 18 | Readiness without sleep still takes the penalty; penalty rounded separately, result clamped | S2 | no | vector: recovery 40, no sleep, strain 21 → readiness 30 (penalty 10, documented); "recovery alone" is about the blend |
| 19 | Gap > 5 min credits 5 min | S1 | dup | A-03 |
| 20 | Strain is a Banister-derived heuristic, male coefficients | S2 | dup | A-01, A-02 |
| 21 | Science page omits HRR clamp, rounding, RHR fallback chain | S2 | repro | A-29 · code read: HRR clamp and RHR fallback chain are in SCORING:1078-1079 for crossing workouts only, not in ARCHITECTURE:376 or the science page :74-76 |
| 22 | HR readings or a completed session do not guarantee a non-null strain | S1 | repro | A-29 · vector: one HR sample, or two with the same timestamp → 0 credited min, strain `null` (API.md:2193: `null` only without HR data); a session with zero load also `null` |
| 23 | One HR sample → average fallback | S2 | dup | A-04 |
| 24 | Wire TRIMP components cannot reproduce `score.strain`; zone minutes rounded twice | S1 | repro | A-29 · vector: trimp 10.4 + muscular 10.4 → stored strain 4.8; from the wire's 10 + 10 → 4.6 (API.md:2662); zone 12.46 → 12.5 stored → 13 served |
| 25 | Heart-zone fallback eligibility is per date | S2 | doc | SCORING.md:327-329, 333-334 |
| 26 | Average-only workout and sampled intervals can count the same minutes (16 weighted min in 5 clock min) | S1 | repro | A-25 · vector: points 09:58 and 10:40 at 70 % HRR + an average-only workout 10:00–10:03 at 70 % → 16 weighted minutes in 5 clock minutes (max 10); without the workout 10 |
| 27 | Awake HR classifies a whole interval by its start | S1 | doc (SCORING:336) | |
| 28 | Heart-zone availability and stored zero on empty eligible days | S2 | no | a 0 on an eligible empty day is the contract (API.md:2223); RYFT Age counts complete days only (SCORING:297) |
| 29 | Active time: 48 h lookback, two-point minimum | S2 | doc | SCORING.md:238-243, 248-249; nit: API.md:2236 omits the one-point case |
| 30 | Tanaka matches; UTC year; ages from 16 | S2 | dup (part) | A-11 |
| 31 | Observed max-HR card says "up to" the second-highest day; groups by workout start date | S2 | repro | A-26 · vector: peaks 205 and 195, current 185 → body "… up to 195 bpm" though the peak was 205 (`insights/rules.go:357-359`) |
| 32 | DST moves night and nap cutoffs | S1 | dup | A-09 |
| 33 | Late sleep segment queued by its end date can leave the next day stale | S1 | repro | A-32 · code read: a segment ending 20:00–24:00 queues its end date (`cmd/ingest/main.go:582-584`), not D+1; stale only if it arrives ≥ 2 days late with nothing else for D+1 |
| 34 | Skipped-midnight zones (Santiago) misassign day-start samples | S1 | repro | A-09 · vector (America/Santiago): 2026-09-06 is [09-05 23:00−04, 09-06 23:00−03), 09-07 starts 00:00−03 → 09-06 23:00–24:00 belongs to no day; that night window opens 19:00 |
| 35 | Main sleep summary can include several blocks before 10:00 | S2 | doc (SCORING:669–672) | |
| 36 | Per-segment rounding; 90 % fallback also when awake stages exist | S2 | dup | A-08 |
| 37 | Hypnogram merges overlapping same-stage segments, the summary sums them | S1 | repro | A-33 · vector: same-source core 0–60 and 30–90 → summary core 120, hypnogram 90; needs re-written copies HealthKit does not produce |
| 38 | Nap credit recomputed from raw can disagree with yesterday's stored `nap_min` | S2 | no | both passes read and filter the full `DaySleepWindow(d−1)` the same way (`compute_steps.go:80-113`, `sleep.go:306-321`); a changed row re-scores the days after it |
| 39 | Sleep debt over rows, missing nights compressed | S1 | dup | A-05 |
| 40 | Planner efficiency: 7 rows, not 7 nights | S2 | repro | A-05 · vector: today's row 95 + a row 60 days old at 70 → mean 82.5 → time in bed 565 instead of 505, the 100 % bedtime an hour early (`cmd/api/days.go:520`, `sleep.go:516-518`) |
| 41 | Planner rounding and DST wake | S2 | dup (part) | A-15 |
| 42 | Consistency "±15 min gives 85" vs population SD (−15,0,0,0,+15 → 91) | S2 | no | vector: alternating ±15 gives 85 as pinned; −15, 0, 0, 0, +15 is a different spread (91) |
| 43 | Learned base: proxy sleep, missing prior strain counts as easy, window edge | S2 | repro | A-34 · vector, the window edge only: the oldest of 30 rows cannot see its previous day (not loaded) and counts as easy; 6 qualifying nights + the edge night → 480 instead of no estimate. In-bed part: A-07; a missing strain counting as easy is documented (SCORING:715) |
| 44 | Restorative 40 % target unsourced; double rounding | S4 | repro | A-28 · the 40 % target (`sleep.go:434-440`) has D65's rationale, no source; SCORING:694 none. "Double rounding": no, the doc's formula takes the stored integer parts |
| 45 | Check-in regularity searches D−1…D−7, not the newest 7 prior nights | S1 | repro | A-35 · code read: priors from calendar days D−1…D−7 (`store/recovery.go:444-452`); check-ins on D−2, D−9, D−10 → 1 prior night, regularity `null`; SCORING:965 "newest ≤ 7 prior nights" reads 3 |
| 46 | Check-in midpoint vs wearable midpoint DST conventions | S2 | no | both conventions documented (`checkin.go:228-230`); one night a year, moves a 7-night circular mean by ≤ 9 min at weight 0.10 |
| 47 | Caffeine after bedtime counts as "late caffeine" (`bedtime − caffeine ≤ 8 h` with no lower bound) | S1 | doc | API.md:6277 and D298 item 6: "and also when it is after `bedtime`" |
| 48 | Foster session RPE: minutes rounded before multiplying | S2 | dup (part) | A-13 |
| 49 | "Measured data always wins" means different things in coaching and Fitness | S2 | doc | coaching SCORING:1033-1036 and API.md:6277, Fitness SCORING:1043-1049; API.md:4218 is about check-in vs wearable recovery |
| 50 | Fitness "average" fallback can reuse a stored sampled curve | S1 | repro | A-36 · vector: 90-min workout, avg 150, one HR sample each side of midnight → stored `workouts.trimp` is the two-sample curve (5 min, TRIMP 5.9), not the average's 105.4; Fitness adds 5.9 |
| 51 | Fitness load can dip on late upload / differ across reads | S1 | no | documented: the fallback counts until the rescore (SCORING:1066-1070); each date judges its own samples |
| 52 | Cross-midnight workout load stale after a late sample | S1 | no | `crossingLoads` (`compute_steps.go:320-340`) re-stores the load when the next date is rescored (SCORING:1071-1078) |
| 53 | Train workout's sampled HR still counts in cardio | S2 | doc | API.md:2412 (cardio is the day TRIMP of the day's HR samples); SCORING:355-356 |
| 54 | Fitness does not inherit ratings when another copy becomes primary | S2 | repro | A-37 · code read: Fitness reads visible workouts only (`store.go:836`) and the rating from that row (`:855`); ratings move only on the same-source fold (`store/recovery.go:838-850`) |
| 55 | API.md "following 28 days"; flag-off cardio still adds average-HR workouts | S2 | no | flag-off average-HR workouts documented (API.md:2416, SCORING:1052-1054); "following 28 days" loose but right (X moves X…X+27) |
| 56 | Gabbett band correctly labelled a heuristic | S5 | dup | A-21 |
| 57 | Strain target uses a non-wearable recovery as `wearable` | S1 | dup | A-07 |
| 58 | Form labels and green-range rationale overstate | S2 | no | the rationale's numbers check out (34 → 9.4, 67 → 12.7, ranges as stated); `fresh`/`fatigued` are closed v1 enum names defined as load arithmetic (API.md:2545) |
| 59 | Awake-only records give sleep windows for regularity and jetlag | S1 | repro | A-31 · vector: awake-only 23:00–07:00 → `SummarizeSleep` start/end set, asleep 0 → `details.sleep_start/end` written (`compute_steps.go:482-485`); regularity and jetlag count it |
| 60 | SRI approximation: wake inside window, negative values | S2 | doc | SCORING.md:1217 (naps and wake inside the window not read), :1224-1225 (the clamp drops the negative half) |
| 61 | Wittmann: unsigned distance; 4 h 30 example; null despite counts | S2 | doc | SCORING.md:1243-1254 (unsigned distance, `null` without a mean); nit: ":1251 … 04:30 earlier" means midpoints 04:30 vs 06:00 |
| 62 | Model-version mismatch does not imply a number moves | S2 | out (versioning) | |
| 63 | Changelog order check by string vs numeric | S2 | out (versioning) | |
| 64 | Strength copy omits set formulas | S2 | out (muscular load) | |
| 65 | HRV/RHR cards infer causes | S3 | dup | A-16 |
| 66 | HRV streak card quotes one baseline while testing several; ties suppress the record | S2 | repro | A-26 · vectors: nights 49.4/50, 48/49, 47/47.5 → "under your 30-day baseline of 48 ms for 3 nights" though night 1 was 49.4; a tie suppresses "Best HRV in 30 days" |
| 67 | Hard-days card: risk claim, "67 %", missing recovery triggers it | S3 | dup (part) | A-16 |
| 68 | Bedtime/readiness/behaviour cards imply causes | S3 | dup | A-16 |
| 69 | Debt card "added to tonight's need" period; nap card tests the day's total | S2 | repro | A-26 · code read: debt card "added to tonight's" for the debt that fed last night's need (`rules.go:69-70`); nap card tests the day's total vs API.md:2917 "A nap of ≥ 45 min" |
| 70 | Learned-baseline card titled "Your sleep need" | S3 | repro | A-26 · code read: title "Your sleep need: " + the learned baseline (`rules.go:309`) |
