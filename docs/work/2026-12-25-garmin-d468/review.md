# D468 reviews

## Step 2, decoder (fix/garmin-decoder @ 74eeab64), code-reviewer, 25 Dec

No blockers. Hold mode unchanged.

Should-fix
1. `push.go` in_bed fallback hides a complete decode miss: if A3 is wrong uniformly (every interval dropped, or all
   outside the window) the night is accepted as one in_bed segment, final if `validation` allows. Fix: fallback only
   when the map is absent/empty or holds only non-stage levels; stage intervals present and none survived → `levels`.
   → **fix in step 2.**
2. New shapes carry no `changeTimeInSeconds` → version 0; the inbox upsert keeps the last arrival, so a late
   tentative copy can overwrite a final one. Not relevant while held. → **open for step 3** (version/rank before apply).

Nits
3. `"deep":[null]` / `[1]` rejects the night, `[{}]` only drops. → drop, one rule. **fix.**
4. An interval inside an earlier one is dropped (light 0–100, deep 10–20 → deep lost). → documented tie-break. **doc.**
5. Integer regex accepts `-0`. → **fix.**
6. "order independent" test name overstates (map order covered by `TestParseRepeatable`). → **rename.**
