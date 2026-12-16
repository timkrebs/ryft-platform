# RFT-220 · review findings

## PR 1 (#374), code-reviewer, round 1

1. **Should fix, fixed in 6f414b71.** `today.go`: a day the user marked sick showed a target again once
   `today.recommendation` was off, because only `withTodayRecommendation` set `athlete_status`. Now
   `withStrainTarget` reads the consented periods itself to hide the target (class 7). D433 and API.md say so.
2. Nit, kept. `store.StrainTargetEnabled` is used only by the test, which uses it to assert the stored state.
3. Nit, fixed in 6f414b71. The test now pins the `enabled=false` kill switch.
