## Check-in release follows the privacy effective date (2026-12-16, D440)

- **PR.** Branch `flags/checkin-effective-date`.
- **Done.** The beta flags script uses the English privacy page's effective date for the check-in calendar
  veto. Unreadable front matter holds check-in while other flags proceed. A config 401 or 403 reports that
  the deployed-policy check was skipped.
- **Open.** CI smoke and tests provide the service-level verification. The local stack requires a container
  runtime.
- **Deploy.** No manual deploy command. For the owner's flag release, preview with
  `python3 -I scripts/beta_flags.py --policy-in-force 2026-12-17` and apply with
  `python3 -I scripts/beta_flags.py --apply --policy-in-force 2026-12-17` after the D440 checks in OPERATIONS.
