# D468 step 3: apply instead of hold, the replay of the two failed rows, 3b (plan, 26 Dec)

Brief: head architect, 26 Dec ("Schritt 3 starten"). Decision D468 (new section), no migration unless unavoidable
(0123 reserved). Freeze until 1 Jan: PR A needs the owner's freeze exception. Target green PR A: 28 Dec.
Hard deadline: the two `failed / parse` rows are purged around 31 Dec 06:29 UTC.

| PR | Branch | Worktree | Score change |
|---|---|---|---|
| A | `garmin/apply-step3` | `.claude/worktrees/garmin-apply` | yes |
| B | `garmin/delivery-state` | `.claude/worktrees/garmin-state` | no |

## PR A design (lead's calls, owner-reversible)
1. **Switch** `CONNECT_GARMIN_APPLY` (ingest only): `on` applies; absent, empty, `off` or anything else is off
   (unknown logs one warning at start, never applies). `check_cloudrun.py` pins `on|off`; `config.env` ships `off`.
   Applies only kinds `sleep` and `hrv` whose route is enabled (`garminEnabled`); `daily`/`activity` stay held.
   Off again: the consumer holds new rows, the drain stops; applied rows stay (nothing reopened, nothing deleted).
2. **Apply path**: the consumer's existing `ApplyDirect` branch (the one the fake provider takes), with its
   `alsoPending` batch, its consent/link/permission checks under the apply lock (`lockInbox`) and its
   `inbox:<id>:<rev>` ingested event. No new insert into samples or scores.
3. **Rank, two layers.**
   - Hook (inbox): a Garmin sleep item without `changeTimeInSeconds` gets version 1 (provisional) or 2 (final,
     `validation` in the allowlist). The upsert keeps `version >= stored`, so a provisional copy after a final one is
     `stale`; a final after a provisional, or a second final (a revision), replaces. HRV stays version 0 (last wins).
   - Store (durable, after the inbox row is gone): for Garmin `sleep`/`hrv` the record replaces every earlier
     direct record of the same provider and kind whose rows overlap its span (whole records, by record key), so two
     copies of one night never sum even if the summary id changed. A provisional sleep record that overlaps a stored
     `final` one is not written: row `dropped / stale`, no rows, no event.
4. **Held rows**: the tick, while the switch is on and connections not paused, drains up to N `held` rows of
   `sleep`/`hrv` (payload present, account not blocked), oldest first, through the same parse, screen and store
   (`ApplyHeld`: `lockInbox` accepting `state='held'` at the same revision; `held → processed`, never `pending`).
   Idempotent: a processed row is never held again. 0120's "never requeue held rows" holds: nothing goes back to
   pending, no manual SQL.
5. **Replay** `scripts/garmin_replay.sh` → `cmd/garmin-replay` (Go, like `cmd/garmin-shapes`):
   `-check -user <uuid>` (READ ONLY: count and kinds of the account's `failed/parse` rows with a payload);
   `-apply -user <uuid>` (one transaction: exactly those rows → `pending`, revision+1, attempts 0, error NULL;
   rollback unless exactly 2 rows, one `hrv` and one `sleep`). The tick's republish sends their event (received_at
   is days old), the consumer applies or holds them. No window extended (`hold_released_at` untouched).
   `-effect -user <uuid>` (READ ONLY): counts only, the days that would change.
6. **Effect** (scoring-scientist): days and deviations per output from synthetic and local data; table in the PR.

## Order (one helper at a time, commit per step)
1. backend-engineer: switch, apply branch, rank (both layers), drain; tests.
2. backend-engineer: replay command + script + OPERATIONS section; DB tests.
3. scoring-scientist: effect analysis, `-effect` mode review, table.
4. code-reviewer, then security-privacy-reviewer, then sre (read-only) → `review.md`.
5. PR B: api-contract-owner (contract commit), backend-engineer (code).

## Risks
- HealthKit and Garmin both write the same night: two sources until step 5 (one night per real night). Quantified in
  the effect table; the owner decides whether to switch on before step 5.
- The compose lock (`/tmp/ryft-compose.lock`) cannot be taken headless: DB tests and smoke may only run in CI.
- Turning on for testers (D466 chain) applies their rows too: the switch is global.

## Needs the owner (in order)
Freeze exception → merge A → deploy → config PR `CONNECT_GARMIN_APPLY=on` → `-check` → `-apply` → watch → effect query.
