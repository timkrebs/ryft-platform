## D433 — The strain target on its own gate; the beta's scope (2026-12-10)

- On 2026-12-10 the owner cut the beta to its core (RFT-220). Scope row 3 includes the strain target. The coach is outside the beta.
- `today.strain_target` gates `DailyScore.strain_target` alone. Everything else behind `today.recommendation` keeps that flag, including sleep regularity, social jetlag, serving athlete status and the status switch, the Nutrition sick mode, the brief, the briefing plan, decision logging and coach notifications.
- One effect of the status follows the target instead: a stored status other than normal, under a consent that names
  it, hides the day's target whatever `today.recommendation` says. Otherwise turning the coach off would show a
  target on a day the user marked as sick (review of #374). With the coach off, `athlete_status` stays `null`.
- Migration 0110 seeds the flag enabled at 0 % with an empty allow-list. An absent row is off. The owner's flag script in PR 2 sets the rollout to 100 %.
- Turning the flag off returns `null` on both day routes and the app shows the fixed band. The API computes the target on read, so there is no stored target to undo.
- Allow-listed coach testers see no day target until `today.strain_target` is on for them. PR 2's script sets
  `today.strain_target` to 100 % and `today.recommendation` to 0 % in the same run, so the gap lasts from this
  PR's deploy to that run.

PR 2 (flags) and PR 3 (privacy) of RFT-220 cite this decision.

### Amendment, 2026-12-10: the nutrition pilot off for every account

The owner amended the scope the same day, in these words:

> "nutrition.enabled für alle konten deaktivieren. Auch für die 3 konten die im aktuellen scope sind"

("Deactivate nutrition.enabled for every account, the three accounts in the current scope too.")

- `nutrition.enabled` goes to 0 % with an **empty allow-list**. This replaces the scope table's "off, the owner's own
  accounts by allow-list only". PR 2's script writes it, and its dry run names the user IDs it takes off the list.
- The owner's three accounts lose what the flag gates: the coaching brief and its guardrail push, N2R (the nightly
  refresh and the recompute), and the partners' glucose and weight imports. Body weight from Apple Health keeps
  syncing under `sync.fitness_types`. Their stored data stays untouched, as for every account. Turning the flag back
  on for an account resumes the jobs from that day; partner deliveries skipped while it was off are not replayed.
- The privacy text of 2026-12-17 (PR 3) already leaves the nutrition pilot out, so it needs no change.
