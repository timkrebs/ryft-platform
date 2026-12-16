## The morning push, hardened before the testers get it (2026-12-17, D435)

- **PR.** notify/morning-hardening
- **Done.** Four residuals of #386 (D435 → Hardening): a failed morning check leaves the alert undelivered for the
  next tick or scored event instead of deleting it (the scored event that gave way still gets its morning, once); the
  day is re-read under the claim, so an emptied day gets no "Your day is in"; `SESSION_SCORED` and `PR` check the
  consent at each device's send; a failed give-back is logged with the category alone and retried by the next tick.
  No migration, no API change, no flag, no number moved.
- **Open.** Residuals S1 (duplicate-then-folded workout, needs ingest's fold to keep `duplicate_of`) and C9 (quiet
  hours ending in the last tick period before 21:00, needs the tick period as a number from the head architect).
- **Deploy.** Nothing to deploy by hand: the merge ships it. `deploy.yml` builds the images, runs the migrate job (no
  new migration) and rolls the services; only notify's behaviour changes.
