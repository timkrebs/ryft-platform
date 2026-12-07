You work in the git worktree you were started in (branch `feat/hydration`, PR #342). Read `CLAUDE.md`, `AGENTS.md`,
`web/CLAUDE.md` and `docs/work/2026-12-07-hydration-a/plan.md` (the binding design), then the contract this branch
already committed: `docs/API.md` → "Hydration — tags, logs and the daily guide value", D390–D395 in
`docs/DECISIONS.md`, and "Hydration guide value (1.0.0)" in `docs/SCORING.md`. **Implement exactly that contract.**
If the code forces a change to it, change the contract text too (additively) and say why in D395.

Rules:
- **Tests first**: write each failing test, then the code. Never write AI attribution text anywhere (no "generated
  with", no Co-Authored-By, no assistant or model names). Do not commit, push or create branches.
- Do not touch `deploy/run/config.env`, `web/content/legal`, any Sentry or meal-photo file, `infra/`, or `../app`.
- Migration number **0104** (`backend/internal/db/migrations/0104_hydration.sql`); decisions only D395 (fill in its
  placeholder list with your build calls) and web **D28** in `web/docs/DECISIONS.md`. Brand rule applies.
- No health values, tag names, volumes or caffeine in logs (GDPR Art. 9). Stdlib + pgx only; no new dependency.

Build:
1. **Migration 0104**: `hydration_tags`, `hydration_logs`, `hydration_sync_state` as in the plan; CHECK constraints for
   live rows vs tombstones; indexes; RLS on and policies and grants per service role exactly as the most recent
   user-keyed tables do (read 0101, 0103 and the nutrition diary's tables); seed `hydration.enabled` (enabled, 0 %,
   empty allow-list, `ON CONFLICT (key) DO NOTHING`), like `0099_plus_flag.sql`. Make sure whatever the repo uses to
   check migrations, grants and RLS (store tests, `scripts/`) passes.
2. **`internal/model/hydration.go`**: the ten types named in API.md, the flag key constant, the drink types, modes,
   sources. Register them wherever `make check-api-doc` needs them; it must go green. Move the three planned `409`
   codes into the served error tables and `APIErrorCode`/whatever the validator compares (the R1 note in API.md said
   it would happen here), and drop the "planned"/"not served yet" wording only where the contract's own conventions
   say so (keep "not served yet" for the feature while the flag is dark, like `age.enabled`).
3. **`internal/hydration`** (pure, no I/O): `Factor(drinkType)`, `EffectiveML(volume, drinkType)`, `Goal(bodyMassKG
   *float64, sweatML int) model.HydrationGoal` (or similar), `SweatML(...)` wrapping the shared N2R function,
   `FormulaVersion = "1.0.0"`. Test vectors in `testdata/goal_vectors.json` (the eight from API.md, same values) read by
   a table test; factor table pinned by a test.
4. **N2R sweat extraction** in `internal/nutrition/score/strain_budget.go`: one exported pure function for sweat loss
   from rate × minutes (default 0.8 L/h), used by `b.SweatSodium` and by hydration. N2R's numbers and every existing
   N2R test and golden must stay identical. Find the cheapest existing store path that yields N2R's budget
   `workout_minutes` for an account's local date (read `internal/store/n2r.go`, `n2r_guidance.go`, the daily nutrition
   handler) and reuse it; do not compute workout minutes a second way. Sweat applies only when the account has an
   N2R profile, the `nutrition.enabled` pilot and current consent; otherwise 0 and `sweat_source: "none"`.
5. **Store** (`internal/store/hydration.go`): every write in one transaction that bumps `hydration_sync_state` first
   (the row lock serialises the account's writes) and stamps `change_seq`; tag PUT (create/revive/replay/update/409,
   100-tag cap), tag GET/list/DELETE; log POST (fingerprint of the create fields for replay detection; replay returns
   the row as stored now), PATCH (revision, explicit-null semantics), DELETE (unknown id writes a tombstone), the
   changes feed (opaque cursor, both kinds merged by `change_seq`, `limit` counting both, `has_more`), daily and range
   totals, the export pages. `local_date` from `logged_at` in the IANA `timezone` exactly as meals derive it; keep and
   echo the device's offset. Tombstones null every value. Account deletion covers all three tables
   (`delete_coverage_test.go` must pass). Tests: replay, conflicting replay, tombstone create 409, stale revision,
   another account's tag and log are a 404 indistinguishable from unknown, changes feed with tombstones and paging,
   **two concurrent writers for one account and a reader that never skips a row**, deletion coverage, export paging.
6. **Handlers** (`cmd/api/hydration.go`, routes registered where the others are): the gate order from API.md, matching
   `nutritionAccess` (beta gate as the diary's routes get it, flag → 404, writes need consent with `warn` as `on`,
   both DELETEs without flag and consent), 64 KiB bodies, `no-store` reads, the error codes. The goal's body mass from
   the same resolver `GET /v1/me` uses (`cmd/api/profile.go` → `currentWeighIn`). `GET /v1/me/hydration-export` like
   `nutrition_export.go`. `GET /v1/config` lists `hydration.enabled` (default false). Handler tests for every gate and
   answer, including that a scan of another account's tag is the same 404 as an unknown one, and that logs written by
   the handlers contain no volumes or names.
7. **Smoke**: add a short hydration step to the local smoke (read `scripts/smoke*` and `make smoke`): turn the flag on
   for the smoke account the way other dark features are exercised there (if none are, say so and skip), PUT a tag,
   POST a log, replay it, GET daily, DELETE it, read changes.
8. **Web** (read `web/CLAUDE.md` first): AASA component `/h/*` after `/auth/*` with a comment; `web/tests/aasa.test.ts`
   fallback list gains `/h/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33`; the static page `src/app/(en)/sticker/page.tsx` + a
   view (style like `src/views/Open.tsx`, no client component, no script reading the URL, no analytics, `noindex`,
   `referrer: no-referrer`), English and German blocks on the one page (German `lang="de"`), texts from the plan, a
   link to `/` and the TestFlight button only while `BETA_OPEN` as in `Open.tsx`; the Hosting rewrite `^/h(/.*)?$` →
   `/sticker.html` and cache `never` in `scripts/lib/hosting.mjs` (its own rule, not `APP_LINKS`), and whatever tests,
   output checks, link checks, Lighthouse/axe and e2e lists cover app-link paths and pages; web D28 amending web D27
   for this one page. Strings in `messages/` per the i18n rules (key parity).
9. **Docs**: `docs/ARCHITECTURE.md` (the new package and tables; run `scripts/pkgmap.sh` so its counts match),
   `docs/STATUS.md` (a dated entry: done, dark, what turning it on needs: the privacy text in #338 and the flag),
   `docs/OPERATIONS.md` feature-flag section if it lists flags, D395 filled in.

Verify and report each result: `cd backend && go vet ./... && go test ./...` (store tests need the test Postgres the
repo's tests use; say if it was unavailable), `make lint`, `make cloudrun-check`, `make check-api-doc`,
`bash scripts/pkgmap.sh --check`, `make web-test`, `make web-build`, web lint (`cd web && npm run lint` or the make
target). Return: files changed, the D395 list, every check's result, and anything you could not do.
