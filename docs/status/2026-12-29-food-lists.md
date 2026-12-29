## Account food lists for the food picker (2026-12-29)

- **PR.** `feat/food-lists` (D476, migration 0133).
- **Done.** `GET /v1/nutrition/food-lists/{kind}` (`recent`, `favorites`, `custom`) with opaque, account-bound cursors, the same selection fields as search, the diary gate and no cache; index 0133 for the Recent window; API.md section, changelog, Swift mirror; app handover in `docs/work/2026-12-29-food-lists/handover.md`.
- **Open.** The app builds the picker tabs against it (app request "Food picker shortcuts" answered). p50/p95 from CI's `TestFoodListsMeasured` are in the PR.
- **Deploy.** Merge after the required checks pass. `deploy.yml`'s migrate job applies 0133 (a plain index on `meal_items`, a short SHARE lock with a 2 s lock timeout), then `api` rolls. Nothing for the user to run.
