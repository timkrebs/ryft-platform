# P: a decision line per push in notify (2026-12-17)

Brief: the owner's first push morning (2026-12-17) sent nothing, and notify's logs show one `POST /push/scored`
(204) at 05:29:46Z and no line about a send, a skip or its reason. Make every scored event's and every tick
candidate's outcome visible in the logs, with no account on the line.

Base: stacked on #425 (`notify/morning-hardening`, CLEAN, merges first). #425 rewrites `deliverClaimed`,
`sendAll` and `noNight`, which are the paths this line reports from. A diff based on main would conflict on every
hunk. The PR targets `notify/morning-hardening`, and GitHub retargets it to main when #425 merges and its branch
is deleted.

No migration, no decision number, no model or policy version (class 9: none given, none taken).

## Ticket (owner: Codex as writer, lead verifies)

One INFO line `push decision` per push decision, logged with `logx.WithoutFields` (no user id, request id or
trace), with `trigger`, `category`, `outcome`, `reason`, `day` and `apns` (per device `env:status[:reason]`).
It covers the scored event (its silent REFRESH and its MORNING_SCORE), the morning check's candidates for local
today, and the stale check's stale candidates. Also one INFO line `push token dropped` (category, env, status,
reason) wherever APNs makes notify delete a token. Today that happens without a log line, including on the
`/push/refresh` path.

### Acceptance criteria
1. Every return path of `morning` and `noNight`, and every skipped candidate in `CheckMorning`/`CheckStale`,
   logs exactly one `push decision` line with a reason from the fixed list (`decision.go`).
2. A test per reason code asserts the line's outcome and reason.
3. `logcheck` schema entries for both lines. A test asserts that neither line carries `user_id`, `request_id`,
   a token, `device_id`, the payload text or an email.
4. The claims, sends and counters are unchanged: the existing tests pass unmodified.
5. Docs: an OPERATIONS → Push (APNs) fragment (`operations-push-decision.md` here, folded in after #425) and a
   status fragment.

## Risks
- Log volume: the stale check logs each stale candidate on every tick (96 per day per stale user at most).
  At beta scale that is small. The fragment states it.
- Rollback: revert the PR. Nothing is stored.

## Needs the owner
Nothing to merge or apply now. After the merge, read the lines with the `gcloud logging read` in the fragment.
