# P0 review log (D478)

## Hand-backs (2026-12-30, ~20:45 CET)
- **T2 backend:** predicates `flags.FoodDiaryOn` / `flags.HydrationOn` (route, `purposes.read`, store in-tx);
  `(*handler).diaryWriteState` / `hydrationWriteState` (handler 403 and config `write`); store
  `requireDiaryFlags` / `requireHydrationFlag` (FOR SHARE, `ErrPurposeOff` → 404). Lists: 12-31 in diary,
  hydration, trainImport, profileBody, athleteStatus, ryftAge, sexInStrain; out elsewhere; no SQL lists versions.
  Postgres tests skipped locally (Docker / DB URL refused for the agent): CI is their first run.
  Known: meal-photo confirm path (`createNutritionMealInTx`) has no diary-flag re-check (own recognition flag check);
  energy.go / meal_photo*.go / merge.go / coach/day.go spell the diary flag check by hand.
  Main behaviour: meal repeat after delete = 409 without code (request key kept); water = 409 hydration_conflict.
  CONSENT_ENFORCE=off: water admits without consent, diary still needs a naming grant (unchanged, mirrored in config).
- **T3 web:** 12-31 EN/DE = #431's 12-23 text verbatim + manual diary (ported from 12-08, narrowed). Not in
  privacy-versions.json (policy.mjs). Banner + noindex + sitemap verified in the build. 7 OWNER notes, incl.
  **#5: a withdrawal on main erases no diary, drinks or imported training; 12-23's "erases without a request" needs
  #432 before 12-31 goes into force.** Activity summaries: covered by none of 12-17 / 12-23 / 12-31.
  web-test: 6 app-icon failures (app checkout ≠ .app-ref pin, unrelated); e2e Playwright 640 passed, Lighthouse no Chrome.
- **T1 contract:** `purposes` subsection, config rows, Nutrition/Hydration cross-refs, Swift mirror, changelog
  2026-12-30. check-api-doc / check-swift refused for the agent. Examples (b)/(c) show 2026-12-31 in force (labelled).

## Reviews (round 1, ~21:25 CET): no blockers
### code-reviewer
- S1 photo-meal confirm (`meal_photo_routes.go:159`, `nutrition_recognition_drafts.go:476`) skips `requireDiaryFlags`. → fix
- S2 custom foods / favourites / goals / submissions: grant re-checked in tx, flag not. → fix
- S3 no end-to-end test that `nutritionSnapshot` retries 40001 into `ErrPurposeOff`. → fix (test hook)
- S4 D478 decision file missing. → lead
- N: API.md `open` row vs CONSENT_ENFORCE=off → fix; legal.test.ts:128 assert version → fix; favourites export test
  now runs with the flag on (covered elsewhere) → accept; hot FOR SHARE row on `hydration.enabled` → note.
### security-privacy-reviewer
- S1 = code S2 (favourites, custom food, goals). → fix; API.md food_diary rows to list them → fix
- S2 text omits the food quality classification (meal items `quality_profile`, custom foods `nutrition.classifications`). → fix EN+DE
- O3 withdrawal erasure promised (§8), not on main (#432): owner; guard comment in policy_in_force_test → fix
- O4 custom foods / goal history only "on request" in export: owner
- O5 app must not attach 12-31 to food analytics: app (ios-lead)
- O6 #462 must not add 12-31 to the Garmin list unless the text still matches: owner/merge note
- O7 manual `POST /meals` accepts `input_method` photo_* / natural_language labels: owner (contract change)
- N8 DE draftNote names TODO(user) (a test requires it) → accept, explained; N9 = code N (API.md)

## Fix round (~22:00 CET) and re-verification
- Backend: `requireDiaryFlags` in custom food, submission, favourite put, goals, photo confirm; `photoError` maps
  `ErrPurposeOff` to 404; `afterMealSnapshot` hook + `TestP0MealSnapshotRetryEndsInPurposeOff`; guard comment in
  `policy_in_force_test.go`. Web: quality classification in §3/§9 EN+DE; legal.test.ts asserts 2026-12-31.
  API.md: route list, in-tx sentence, CONSENT_ENFORCE=off note. Lead: `output.test.ts` (draft English page pairs with
  its alias, ported from #462; new 2026-12-31 draft test); `check_api.py` accepts and checks `purposes` (smoke failed on
  the config key set first: trap 1).
- code-reviewer re-check: all six items ok, no blockers. Minor: no test for a confirmed-replay with the flag off.

## Gate (final tree)
- `make lint`: `docs_fragments: 435 decisions (400 in DECISIONS.md, 35 files), 90 status fragments, ok`
- `go vet ./...`: no output. `go test ./...`: `ok github.com/timkrebs/ryft/internal/wearables` (63 packages ok; Postgres tests skip locally)
- `make cloudrun-check`: `… App Attest's ring under warn and on hold`
- `make smoke`: `all API contract checks passed`, last `ok: direct connections closed under policy 2026-12-17 (D433, D440)`
- `make web-build web-test`: brand check ok; `Tests 6 failed | 877 passed` — the 6 are `tests/app-icon.test.ts`
  (local ../app is not at `web/.app-ref`; CI checks out the pin)
- `make check-api-doc`: ok (model, httpx, gate)

## Follow-up 1 (owner's iOS review, 2026-12-31)
- Public reachability: on main every `draft` is exported at its permalink, so #522 would have published 2026-12-31.
  Fixed by a `review` status (web-engineer): not built, not listed; tests in output/legal/german-paths/policy, e2e 404.
- iOS handover rewritten to the app branch `fix/fuel-purpose-drafts` (api-contract-owner); impact.md corrected.
- code-reviewer: no blockers. Fixed by the lead: the unknown-ID marker condition (also when eligible now); "gone"
  never deletes the local copy. Accepted nits: terms alias in output.test.ts:395 lacks the isBuilt filter (no terms
  review file exists); policy.mjs sitePolicyVersion for non-EN locales; the bare "2026-12-31" scan of out/.
- web/CLAUDE.md line for `review` refused by the web agent (its rules): owner step.
