# Garmin: record the shapes of the two `parse` failures (D468, step 1)

**Deadline:** the two failed rows are purged 7 days after processing, around **31 Dec 06:29 UTC**.
Works from this branch (PR #482) before it is merged; changes nothing in the database.

## Where
The clean worktree on branch `garmin/shapes-failed`:

```
/Users/timkrebs/Development/Projects/ryft/plattform/.claude/worktrees/garmin-shapes
```

Leave it clean (no other edits) until the fixtures are committed.

## Before (once, in that shell)
Export `DATABASE_URL` for the role **`ryft_ingest`** as you already have it (the pooler, port 6543, with
`default_query_exec_mode=exec` is fine). The `default_transaction_read_only=on` parameter is optional now: the tool
runs its check and every read in one `BEGIN READ ONLY` transaction, which the pooler keeps on one server connection,
checks `transaction_read_only` is `on`, and always rolls back. If it still refuses ("needs a read-only
transaction"), stop and tell the head architect.

Pull the branch first (`git pull --ff-only`); the fix is in the newest commit.

## The command (from the worktree root, 92 characters with your UUID)

```bash
cd backend && go run ./cmd/garmin-shapes -failed -user <your-account-uuid>
```

## What it writes
Only items with `state='failed' AND error='parse'` of your account, each as a synthetic fixture:

- `backend/internal/connect/garmin/testdata/shapes/failed-hrv-1.json`
- `backend/internal/connect/garmin/testdata/shapes/failed-sleep-1.json`

It prints the file names and the count (expected: `2`). It prints no payload, no flag, no path, no database error.
Exit 1 without output (other than the read-only line) means: wrong UUID, missing `DATABASE_URL`, wrong directory,
or no connection.

## Check that nothing personal is in it

```bash
git status --short                      # only the two failed-*.json files, nothing else
grep -c '' internal/connect/garmin/testdata/shapes/failed-*.json
grep -hoE '"[^"]*"' internal/connect/garmin/testdata/shapes/failed-*.json | sort -u
```

What you should see in the last list:
- keys (field names such as `lastNightAvg`, `sleepLevelsMap`, `deep`), integer map keys as numbers `10001`…;
- string values only as `<key>-<n>` (e.g. `summaryId-12`, `userId-13`), dates near **2020-09** (never December 2026),
  and upper-case enums under `stage`, `nightState`, `validation` (e.g. a validation state);
- numbers only as `10001`…/`10001.5`… or timestamps from `1600000000` upward.

Anything else (your UUID, a Garmin id, a real date, a real HRV or duration, an e-mail) means: do not commit, delete the
two files and tell me.

## Then
```bash
git add internal/connect/garmin/testdata/shapes/failed-*.json
git commit -m "garmin: synthetic shapes of the two parse failures (D468)"
git push origin HEAD:refs/heads/garmin/shapes-failed
```
The decoder PR (step 2) is tested against these fixtures as soon as they are on the branch.
