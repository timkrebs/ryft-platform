# RFT-111 activation (D457): review of ab1b7778

code-reviewer (read-only), 2026-12-22. No blockers.

1. **Should-fix:** `connect-garmin-push-cidrs` pinned at 2 while the owner confirms 1 or 2. A wrong or malformed
   version stops ingest from starting (the loader refuses a bad prefix list); `deploy.yml` goes red and the old
   revision keeps the traffic. **Handled:** a pre-merge checkbox in the PR body, with the seven api pins at 1.
2. **Nit, follow-up:** `connect.garmin` is not in `flags.allowListOnlyKeys` (`backend/internal/flags/flags.go`).
   A generic admin PUT with a rollout above 0 would widen Garmin, and only the cap of 1 would stop it. Both
   scripts guard their own paths. Not in this config PR (it would add a backend change); a backend follow-up.
3. **Nit, left:** `garmin_flag.py off` on an absent row writes a disabled row; `beta_flags.py` leaves it absent.
   Harmless (absent and disabled are both off).
4. **Nit, left:** the test doesn't cover redirect refusal on PUT, a key with a newline, or `off` on an absent row.

Checked sound: the pins against `check_cloudrun.py` and `config/connect.go`; the key handling of
`garmin_flag.py`; `beta_flags.py`'s `listed` target; the runbook against the gates, columns and rollback
order; confidentiality; classes 7 and 8.
