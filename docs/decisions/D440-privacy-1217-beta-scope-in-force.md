## D440 — Privacy 2026-12-17, the beta-scope text, in force (2026-12-16)

The owner chose on 2026-12-16 to put **text A** in force: the 2026-12-17 text on `main`, narrowed to the beta's
scope by #376 (D433) and extended by #381. He approved the English text for publication. The German translation
stays a draft (counsel, RFT-156). Scope row 4 (the morning check-in) and the launch plan's §9.4 need it before G4.

- **Mechanics only.** No word of any legal or privacy text changes. English 2026-12-17 gets `status: published`,
  `effective: '2026-12-16'` and the `versionNote` every published version carries, and becomes `/privacy`.
  `privacy-versions.json` lists it. `PRIVACY_POLICY_VERSION=2026-12-17` in `deploy/run/config.env` and in
  both compose copies. 2026-12-08 and every older page stay at their permalinks. German keeps its draft banner,
  `noindex` and the 301 from `/de/privacy`.
- **Site copy (the owner's option A, 2026-12-16).** The homepage answer "What happens if I withdraw my consent?"
  follows text A §8: what is stored stays "except what the privacy policy deletes earlier", and one sentence
  names the further deletions at withdrawal (correction memory, weekly correction counts, coach decisions,
  pending decisions, guardrail periods and their notification records). The other copy already agreed with
  text A; only the tests' patterns moved to text A's sentences. The owner's merge is his final approval.
- **Effective date.** The owner chose on 2026-12-16 ("B") to go live the same day: `effective` is 2026-12-16,
  while the version ID stays 2026-12-17 (an ID, not a date the text takes effect). The Sentry policy gate
  (`web/scripts/check-hosting.mjs`, run by `deploy.yml` before the rollout) reads the live page's "In force
  since" date and requires it to be no later than the UTC date; it never compares it with the version. So the
  merge may happen any time on 16 December, and on the 17th unchanged. The beta flag script reads the
  same `effective` field from the English privacy page in the checkout for the check-in calendar veto.
- **Naming lists unchanged.** D433 already cut the lists to text A. Named, so a 2026-12-17 grant opens them:
  profile body, athlete status, RYFT Age with the heart-zone minutes, sex in Strain. The check-in and RPE need
  a current grant only (`recovery.checkin` stays a flag; `beta_flags.py --policy-in-force 2026-12-17`). Not
  named, so closed for a 2026-12-17 grant: training import, the food diary, hydration, meal photos (both
  lists), direct connections, the coach brief, the decision log, the nutrition pilot, sex in coaching.
  `policy_in_force_test.go` pins each answer against `config.env`, so a later change needs a new version.
- **Athlete status.** The list names 2026-12-17 because a stored status hides the Strain target (D433); the
  text says no status can be set in the beta. Setting one stays behind `today.recommendation` (0 %, empty
  allow-list). Widening that flag needs its own decision.
- **`CONNECT_MIN_POLICY_VERSION` stays 2026-12-01.** It is inert: `CONNECT_PROVIDERS` is empty, and ingest
  refuses every push while the policy in force doesn't name direct connections, which 2026-12-17 doesn't.
  `check_cloudrun.py` accepts it (not after the version in force).
- **The smoke follows the text.** `check_api.py` (training import) and `smoke.sh` (the fake connection) read
  their naming lists from the Go source and check the refusal under a policy that doesn't name the feature.
  Under 2026-12-17 the full round trips no longer run in `make smoke`; the Go tests keep covering them.
- **Order.** #364 (the grant pause) → #365 (heart-zone minutes within 400 days, the Strain sex rechecked at
  write) → this PR. #365 is a prerequisite: text A promises the heart-zone minutes "up to 400 days back" and
  names sex for Strain, and the go-live rescore covers 455 days (D339). #366 (sex-adjusted coaching seeds) and
  #367 (nutrition-pilot evaluation cohorts) serve features text A doesn't name; they are not needed.
- **Why not #363.** It carries an older, wider 2026-12-17 (the nutrition pilot, sex in coaching, the coach
  decision log) that the owner did not choose. #363, #366 and #367 stay open for after the beta.
- **Rollback.** A policy in force is not reverted (OPERATIONS → privacy rollback). Before the merge: close the
  PR. After it: fix forward with grants paused (#364's runbook, step 7).
