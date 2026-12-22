## Waitlist sender mailbox (2026-12-21, D450)

- **PR.** `fix/waitlist-sender-id` into `main`.
- **Done.** Both Graph submissions use the mailbox object ID. Collection and launch require
  four API-only secret pins. Invalid sender configuration preserves withdrawal and purge.
  The owner reports Exchange RBAC is in place.
- **Open.** Owner approval and [API secret provisioning](../WAITLIST-DEPLOY.md), including
  verification that the sender pin matches the Exchange scope.
- **Deploy.** No deployment command or activation. Keep both switches off and follow the
  [preflight](../WAITLIST-DEPLOY.md) before a separate activation PR.
