## RFT-220 — The strain target on its own gate (2026-12-10, D433, migration 0110)

- **PR.** `api/strain-target-gate`
- **Done.** Both day routes use `today.strain_target` for the strain target. Either Today flag enables the 28-day lookback. Sleep regularity, social jetlag and athlete status keep their recommendation gate.
- **Open.** The owner's flag script, PR 2.
- **Deploy.** The merge ships it. The migrate job in `deploy.yml` applies 0110, then the API rolls.
