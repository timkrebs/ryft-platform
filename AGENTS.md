# AGENTS.md: RYFT platform

`CLAUDE.md` is binding for every coding agent in this repository, not only Claude Code. Read it, the status view
(`make status`), `docs/decisions/` and the tail of `docs/DECISIONS.md` before you change anything;
`web/CLAUDE.md` before you touch `web/`. Where this
file and `CLAUDE.md` disagree, `CLAUDE.md` wins. The condensed working set is
`.claude/skills/ryft-platform-conventions/SKILL.md`.

## The rules agents break most easily

1. **No force-push, ever.** Not `--force`, not `--force-with-lease`, not on your own branch. Never push to `main`.
2. **Merge, don't rebase.** To bring a branch up to date: `git fetch origin && git merge origin/main`. A rebase of a
   pushed branch needs a force-push (rule 1). Resolve conflicts in the merge commit.
3. **Migrations:** a new file `backend/internal/db/migrations/NNNN_name.sql`, the next free number at the time you
   write it (check `origin/main` and open PRs; parallel sessions get their number assigned in the brief). Never edit
   or renumber a migration that is on `main`. Additive; grants per service role; RLS stays on.
4. **Decisions and status:** every judgement call gets a file `docs/decisions/D<n>-<slug>.md`. Use only the number
   from the head architect and never reuse or renumber an existing entry. `docs/DECISIONS.md` keeps D1–D420 and is not
   appended to. End each session with a status fragment `docs/status/<yyyy-mm-dd>-<slug>.md` (date, PR, done / open /
   exact deploy commands; `make status` prints the view; `docs/STATUS.md` is not edited).
5. **No secrets.** Nothing from `.env`, `terraform.tfvars`, `secrets.yaml`, tokens or keys in commits, logs, tests or
   PR text. No health values, emails, tokens or IPs in logs (GDPR Art. 9).
6. **`docs/API.md` is additive only.** Never rename or remove a v1 field. Every change: a JSON example per shape, a
   changelog row, the Swift mirror. The contract changes before the code.
7. **Worktrees.** Work in your own worktree from fresh `origin/main` (`.claude/worktrees/<name>`), one branch per PR.
   Never touch the main checkout or another session's worktree, and never use a bare `git stash`.
8. **Tests first.** Write the failing test, then the fix. Every event handler stays idempotent with a test (D100);
   every scoring rule is a pure function with a calibration test.
9. **Verify before you commit:** `cd backend && go vet ./... && go test ./...`, `make lint`, `make cloudrun-check`;
   `make web-test web-build web-e2e` when `web/` changed. Read `gh pr checks` before you call a PR ready.

## Also binding

- Production changes only through a merge to `main` (`deploy.yml`). No `gcloud run deploy`, no `firebase deploy`.
- Terraform in `infra/gcp` is the user's: `fmt`, `validate` and `test` only; never `apply`, `destroy`, `import` or
  state. Print the command and stop.
- Generated files are regenerated, never hand-edited: the Pub/Sub topology outputs (`go run ./cmd/pubsub-topology`)
  and the scoring goldens.
- Never write in `../app`.
- Branch names `feat|fix|chore|ci|docs|deploy|infra|web|connect/…`; PR titles `area: what changed`.
- No AI attribution in commits or PRs (no `Co-Authored-By` trailers, no "generated with" lines).
- Brand rule: no other wearable brand's name or vocabulary in user-facing text or commit messages.
- Run `make hooks` once per clone. On an untrusted PR checkout use `git -c core.hooksPath=/dev/null`.
