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
