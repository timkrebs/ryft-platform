## Consent on sync reminders and concurrent session saves (2026-12-25)

- **PR.** `fix/beta19-delivery-and-merge`
- **Done.** Sync reminder selection requires a current health grant. Each APNs attempt uses the existing health binding lock. Withdrawal or a new grant between devices stops further delivery. Concurrent session saves keep retained IDs without duplicate positions. Impossible merges return the existing conflict response. Tests reproduce both failures, including PostgreSQL round trips with synthetic sessions.
- **Open.** Confirm on a device with test accounts. The reminder expiration for pushes already accepted by APNs is unchanged. No production access or privacy-policy changes.
- **Deploy.** The normal deploy.yml workflow rolls the services after the owner merges. No migration or infrastructure change.
