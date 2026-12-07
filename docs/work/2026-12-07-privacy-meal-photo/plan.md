# Privacy 2026-12-08: meal photos, and the calls on (the owner's PR, D386)

Brief: the owner's request of 2026-12-07. Stacked on #337 (`feat/meal-recognition-d2`); PR base `main`, draft,
"Merge after #337". Never merged by an agent.

## Tickets

| # | What | Owner | Acceptance |
|---|---|---|---|
| 1 | EN `privacy/2026-12-08.mdx` (published): 2026-12-01 + §4a and pointers | lead | every claim traceable to D370–D374, D384, D385 or the code; Anthropic's terms only as read or excerpted, flagged |
| 2 | DE draft moved to 2026-12-08 with the same section | lead | `tests/legal.test.ts` (newest English version only, §8 anchor) green |
| 3 | `privacy-versions.json`, `PRIVACY_POLICY_VERSION` (config.env, compose) | lead | `check-policy-version --strict`, `make cloudrun-check` green |
| 4 | `NamesMealPhotoAI` = 2026-12-08; `NamesProfileBody`, `NamesRyftAge` keep it | lead | `TestSensitivePolicyVersionsMatchPublishedPrivacy` covers the meal-photo list |
| 5 | `MEAL_PHOTO_MODEL_CALLS=on`, `MEAL_PHOTO_MONTHLY_CEILING_USD=10` | lead | `TestMealPhotoD2_Gates` "allow list": zero outbound requests with G1 on |
| 6 | Review | code-reviewer, security-privacy-reviewer | findings in `review.md`, blockers fixed and re-verified |

## Risks

- Anthropic's DPA, Commercial Terms and retention article could not be fetched (WebFetch refused); two statements
  rest on search excerpts. The owner reads the PDFs before the PR leaves draft.
- Every account must consent again; uploads are refused until it does (as for every version).
- The smoke account must move to 2026-12-08 right before the merge, or `deploy.yml`'s smoke fails.

## Rollback

Forward only (OPERATIONS → Withdrawing a version): the allow-list, then G1 `off` for the calls; a corrected new
version for the text. Never a revert (it would drop 2026-12-08 from the RYFT Age list and the sweep would delete weeks).

## Needs the owner

1. Merge #337 first (its secret, import and targeted apply).
2. Read Anthropic's DPA and retention article; confirm or correct the two flagged sentences.
3. Right before the merge: `scripts/sql/consent_smoke_account.sql` with `2026-12-08`.
4. Merge; consent in the app; then the allow-list.
