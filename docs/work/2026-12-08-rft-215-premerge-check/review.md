# RFT-215 review

## Lead, before the reviews
- Redaction of 9+ digit runs mangled commit SHAs (~1 in 3 heads). Fixed: only runs not touching hex. Test added.
- An unreadable other open PR blocked every PR, also those adding no number. Fixed: only when the PR adds one. Test added.
- One `git fetch` of all open PR refs failed as a whole when one ref was gone, so the PR under check was not
  fetched either. Fixed: own PR alone first, then the others, falling back to one fetch per PR.
- The list/PR-view head mismatch is now a hard refusal (stale state), whatever the PR adds.

## security-privacy-reviewer (no blocker)
Should-fix:
1. PR-supplied `run:` text printed like the script's own hints (prompt-injection shape for an agent reading the log).
2. `confirm [x]` can be ticked by whoever edits the body (author-asserted, fails open).
3. A `secretKeyRef` in another YAML layout is skipped → "none new" (fails open).
4. Generic env names (`GCP_PROJECT`, `API_URL`, `SMOKE_TOKEN`) in the owner's shell could point the probes at another
   project / a staging API and pass.
5. The consent read is not strictly read-only: `GET /v1/me` → `EnsureUser` updates `users.last_seen_at` (≤ once per
   5 min) and the mint leaves an IAM audit entry; same as the deploy preflight. Say so in D428.
Nits: deploy.yml's `exit 1` inside `if !` not pinned by check_workflows; no cap on declared steps; first stderr line
may be a gcloud WARNING with the account email; tool lookup after `chdir` could hit a relative PATH entry.

## code-reviewer
Blocker:
1. `API_URL`/`INGEST_URL`/`GCP_PROJECT`/`SMOKE_TOKEN` from the owner's shell (`make smoke-supabase` exports
   the first two): the consent check could read a stack's account and pass — the 8 December case passing.
Should-fix:
2. Stacked PRs: #9 cut from #8 "holds" #8's numbers → #8 refused until #9 closes.
3. Test gap: the "head's version when the PR moves it" branch is never decisive (fixture main already at it).
4. Containers outside `secret_accessors` (`infra/gcp/nutrition.tf` creates one) are reported "none new".
5. A merge base before #339 lacks SENTRY_* → "secret pins" fails with a misleading message.
Nits: #348 layout assumptions and `D0428` vs `D428` (compare as int); tests for CRLF bodies, `/bin/bash` 3.2 and the
own ref failing to fetch; dead code (`open_heads`' own-head check, the test's `have_check=false` path).

## Disposition
- CR1 / SEC4 (blocker): fixed. Only `PREMERGE_*` names; children get no `API_URL`, `INGEST_URL`, `GCP_PROJECT`,
  `SMOKE_*`; the header names the API host and project. The test exports bogus generic values and passes.
- CR2 stacked PRs: fixed (`- merge_base(head, other)`), test.
- CR3 decisive head-version test: added (PR → 2026-12-17, main 2026-12-08).
- CR4 containers outside the map: fixed (literal `secret_id` of any `google_secret_manager_secret` in
  `infra/gcp/*.tf`; a non-literal one fails closed), tests.
- CR5 pre-#339 merge base: fixed (missing `SENTRY_ENABLED` = off; invalid fails), tests.
- CR nits: decision numbers as int (test with D0005); `DECISIONS.md` may be absent only beside decision files;
  CRLF, `/bin/bash` 3.2 and template-parses-as-`none` tests; dead fallback removed. Own-ref fetch failure: covered
  by the fetch split (own PR fetched alone), no separate test.
- SEC1: fixed, the body's command prints as "the PR body's command (not checked by this script)", test.
- SEC2: documented (D428, OPERATIONS, template): only the owner ticks `confirm`; no technical way to tell the
  owner's edit from an agent's (same GitHub account).
- SEC3: fixed, a `secretKeyRef` in another layout is refused, test.
- SEC5: documented in D428 (`last_seen_at`, the IAM audit entry; the preflight's own path).
- SEC nits: ≤ 20 steps and no duplicates (tests); consent cached per version; ERROR line over WARNING lines; tools
  resolved to absolute paths before the chdir. Not done: pinning `exit 1` of the preflight's `if !` in
  `scripts/check_workflows.sh` (follow-up).

## code-reviewer, re-verification
Blocker and should-fix 2–5 resolved. New nits: (1) a container behind a variable that is off in production can never
pass — documented in OPERATIONS (apply first, or merge that PR by hand); (2) gcloud's ERROR line can name the
signed-in email — fixed, emails redacted, test; (3) `this`/`retired` in secrets.tf skipped by name only — accepted.

## Codex r1 (fix round 1, 2026-12-08)
- [high] The documented launcher `bash <(git show origin/main:…)` runs an empty script (exit 0) when `git show`
  fails. Direction: fetch or stop; `git cat-file -e`; script to a temp file, refuse an empty one; `bash <file>`;
  pass the exit status on. Test the exact OPERATIONS launcher with a missing and an empty blob.
- [medium] A moved subject head (fetched ref ≠ listed head) only fails when the PR adds numbers. Direction: a fetch
  failure or head/base mismatch for the subject PR is fatal; OPERATIONS names `gh pr merge --match-head-commit`.
- [medium] A concurrent merge between the main fetch and the PR list hides a number collision. Direction: recheck
  main's SHA before success; if moved, rerun once against the new main; fail if it moves again.
- [medium] Secret Manager probes inherit gcloud endpoint overrides. Direction: pin the production endpoint and
  verify the returned resource name is under `projects/<prod number>/secrets/…`; regression for an override.

## Codex r2 (fix-only review of 78618175..45ed22d5, 2026-12-08)
- [medium] The main rerun can pass on stale prerequisites: declared results were kept from the old SHA (a declared
  secret stays green after `main` loses `GCP_PROJECT_NUMBER`), and consent was cached by policy version alone (a
  smoke identity rotated at the same version passes on the old account's consent). Direction (head architect): no
  per-blob invalidation; the rerun starts from scratch, every declared and derived check against the new SHA, no
  result kept (consent included). Fixed: `evaluate(main)` re-lists PRs, clears the consent results, runs declared
  and derived probes. Tests: the harmless advance now reads consent twice; same-policy smoke identity change
  (second account withdrawn → ✗); declared `secret` whose project number disappears on main (→ ✗). The old logic
  fails the suite.
