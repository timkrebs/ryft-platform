# The daily brief: lines for the January privacy version (D358–D361)

For the owner's January privacy PR (`web/content/legal/{en,de}/privacy/<version>.mdx`, `PRIVACY_POLICY_VERSION`, and
`model.NamesCoachDecisions` gaining the version, all in the same PR). D332 lists the lines for the status, the strain
range and the coaching plan; these come on top. Wording is a proposal for the lawyer, not final text.

- **§2, "not yet available":** the daily brief and the decision log, until they ship.
- **§3 "What RYFT computes":** "a daily brief: one word for the day (build, hold, ease, recover or paused), a suggested
  strain range, your nutrition targets for the day and a sleep window, with the reasons behind them. When you log
  your food, RYFT compares what you ate over the last three days with your plan, and a clear shortfall can lower the
  suggested range and pause a calorie deficit. Without a food log it does not guess."
- **§3, a new item "What RYFT records about its advice":** "for each day, the brief RYFT gave you, the numbers it used
  (your recovery, your training load against your usual, your intake against your plan, your status), the versions
  of the calculations, and afterwards what the day turned out to be (your strain, your intake, your status). RYFT uses
  this record to show you how yesterday went and to explain later briefs, and, only in aggregate across users, to
  check and adjust its calculations. RYFT has no tool that shows your record to its staff."
- **§5:** the health-related data gain "the record of your daily briefs".
- **§8 retention:** "Each day of the record of your daily briefs is kept for 400 days. The whole record is deleted
  when you withdraw your consent or delete your account." Plus the backup window for deleted rows, as the policy
  already states it for other health data.
- **§9:** the in-app export includes the record (the app reads `GET /v1/coach/decisions`).
- **§10:** no value of the brief appears in logs, metrics or analytics; the morning notification shows your recovery, as
  today, and "Your brief for today is ready", but no stance, range or reason from the brief, and can be switched
  off. It never says that a status is set. A separate notification, "Today's plan has changed", says that your
  nutrition plan changed to protect your energy intake, without the reason on the lock screen; it can be switched
  off too.
- **Later, not in January:** a language model reading this record (phase 2) needs C1's AI consent, its own text and
  the processor's terms.
- **§12:** the brief is information for your own training and eating, not a decision about you and not medical advice.
- **§13 changelog:** "the daily brief and the record of daily briefs".

Not in this note: anything a language model writes (C1, the AI consent), RYFT Plus (B1), meal photos (D1).
