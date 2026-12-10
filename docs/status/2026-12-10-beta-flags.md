## The beta's flags (2026-12-10, D433)

- **PR.** `ops/beta-flags`
- **Done.** `scripts/beta_flags.py`: the 29 scoped keys from the scope of 2026-12-10, a read-only preview by default,
  the apply in order, private restore commands, and other keys untouched. `recovery.checkin` is held until privacy
  2026-12-17 is in force, `push.enabled` until the owner's device test, `app.design_ryft` until every screen is done.
  `nutrition.enabled` goes to 0 % with an empty allow-list (owner's amendment, 2026-12-10): off for every account,
  the owner's three included; the script names the removed user IDs before and after. Job tests for an absent flag,
  the flag on for no account at all, a 0 % flag and an allow-listed account: the coaching job, the daily briefing,
  both N2R jobs, the photo dispatch and the guardrail push. `TestBetaFlagsKeepWithdrawalAndErasure`: with the beta's
  flags, or no flag row at all, declining the meal-photo AI consent and every withdrawal, erasure and export route
  still work (no route needed a fix).
- **Open.** A guardrail skipped while `today.recommendation` was off wrote no claim. A redelivery of that day's event
  after the flag is on is its first send, and it goes under the claim, once (pinned by `TestGuardrailRecommendationRollout`).
  The wearable worker marks an excluded account's delivery complete after its lease: no partner fetch, no health
  write.
- **Deploy.** Nothing to deploy. The owner runs the script after #374 is live: OPERATIONS → Feature flags → The
  beta's flags.
