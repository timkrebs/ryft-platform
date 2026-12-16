## Check-in release follows the privacy effective date (2026-12-16, D440)

- **PR.** #424, branch `flags/checkin-effective-date`.
- **Done.** The beta flags script uses the English privacy page's effective date for the check-in calendar
  veto. Unreadable front matter holds check-in while other flags proceed. A config 401 or 403 reports that
  the deployed-policy check was skipped.
- **Review fixes.** The script reads only the English privacy page in its own checkout and requires one
  published status in the front matter. The local script tests cover draft, missing and duplicate status,
  and verify that privacy 2026-12-17 took effect on 2026-12-16.
- **Open.** CI smoke and tests provide the service-level verification. The local stack requires a container
  runtime.
- **Deploy.** No manual deploy command. For the owner's flag release, preview with
  `python3 -I scripts/beta_flags.py --policy-in-force 2026-12-17` and apply with
  `python3 -I scripts/beta_flags.py --apply --policy-in-force 2026-12-17` after the D440 checks in OPERATIONS.
