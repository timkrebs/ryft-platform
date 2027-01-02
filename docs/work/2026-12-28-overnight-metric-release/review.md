# #497 model 2026.12.5: review (2026-12-28)

code-reviewer on 7e39defa (read-only). No blocker.

1. **should-fix**: insights `bestHRV30d` (`internal/insights/insights.go:132`, `rules.go:149-170`) and behavior
   `HRVPct` (`cmd/api/journal.go:269`, `behavior.go:149`) compare hrv_ms across methods. After a switch (SDNN ~40 →
   RMSSD ~60), "Best HRV in 30 days" fires on a method change. Fix: carry the metric, compare one method.
2. **should-fix**: OPERATIONS rollback paragraph: "once 2026.12.4 serves" should be once the 2026.12.5 revision is
   drained (a late push to the old revision writes an rmssd label again); N2R's stored baselines
   (`nutrition.daily_biometric_baselines`) are not rebuilt by the rescore. (#499 does exist: the reviewer could not
   see it from git.)
3. nit: a missing night uses the newest method, so one RMSSD-only night then a night without HRV shows calibrating
   for that day (documented, SCORING.md).
4. nit: the late-delivery test should assert days 14–16 were rescored (computed_at moved).
5. nit: hrvTrend's baseline is the last returned row's (nil on a method's first night).
6. nit: changelog date to be the merge day.

Sound: chooseHRV, points dropped, late summary rescoring the wake day, metricBaselines, BehindHistoryDays,
historyInputs, NULL for SDNN, $53, the merge of #498, the legacy harness.

## Outcome
- 1 fixed in db0b156d (insights and behavior compare one method; both tests fail with the filter removed).
- 2 fixed in d99ec164 (drain before the clear, N2R caveat); api named in the drain check afterwards.
- 4 fixed in d99ec164 (computed_at asserted).
- 3, 5, 6 left as documented (6 is a premerge confirm).
- Re-verified by the same reviewer: 1, 2, 4 resolved, no new bug.
