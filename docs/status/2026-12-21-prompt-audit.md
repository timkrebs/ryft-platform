## Instruction files match the repository, agents on Opus 5.5 (2026-12-21)

- **PR.** `docs/prompt-audit` into `main`. This is the platform repository's part of the 21 Dec prompt audit, which
  the owner approved. Only text changes.
- **Done.** `CLAUDE.md` lists the commands that exist in `backend/cmd/` (the services api, ingest, scoring and
  notify; migrate, nutrition-import and pubsub-topology), with no `coach`. It now asks for targeted reads instead of
  reading the four large docs whole (about 2.6 MB). It also says that work arrives as a brief from the head
  architect. The roster in `docs/AGENT_FLEET.md` lists `claude-opus-5-5` for every agent. On `main`, the
  status/decision fragment rule (`CLAUDE.md`) and the English and German locale rule (`web/CLAUDE.md`, web D27/D38)
  were already in place, so they are unchanged.
- **Open.** The agent files are local and untracked (`.claude/agents/`), so the owner sets their model by hand (see
  Deploy).
- **Deploy.** Nothing to deploy. To match the roster, the owner runs this in `plattform/`:
  `sed -i '' '1,10s/^model: .*/model: claude-opus-5-5/' .claude/agents/*.md`, then checks with
  `grep -n '^model:' .claude/agents/*.md` that each of the 14 files shows `model: claude-opus-5-5`.
