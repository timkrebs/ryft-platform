## Notify column grants after private alerts (2026-12-27, D429, D435)

- **PR.** `fix/notify-grants`, based on `fix/notify-privacy`. Keep the two releases separate.
- **Done.** Migration 0126 limits reads of sessions and records, removes exercise reads and limits claim writes. Tests check effective column privileges and run the coach and alert queries as the service role. Coach needs the first completed session start.
- **Open.** Confirm the private alert revision has all traffic and old requests have drained. Recheck migration numbering before merge. The head architect assigns the decision number.
- **Deploy.** After the first release, merge this branch through GitHub. Run `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status`. Verify effective columns against `TestNotifyColumns`. Roll back to the private alert release. Older revisions need the SELECT grants from 0015 restored by a new migration first.
