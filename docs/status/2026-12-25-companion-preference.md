## Companion preference pilot (2026-12-25, proposed migration 0122)

- **PR.** `feat/companion-preference` (draft).
- **Done.** Owner-only GET and explicit PUT for six characters, illustrated, text or off. A read does not create a choice. Writes check the pilot and current grant inside the transaction. Concurrent requests use account serialization, expected revision and latest-request replay. A foreign key removes the choice on account deletion. No XP, notifications, anonymous writes, billing or client activation.
- **Checks.** Started with a failing route test. Exercised PostgreSQL account isolation, concurrent edits, retries, revocation, flag changes and deletion. Added wire examples, schema snapshots and a Swift mirror. A separate rollout test reproduced access by an unlisted user with a percentage flag before restricting the pilot.
- **Open.** Hold for head architect review of the decision number, migration reservation, privacy basis, export and account lifecycle. Confirm whether a separate grant is needed. No automatic onboarding transfer without server proof of a new owner. Confirm progress, unlocks and notification contracts separately. Keep the iOS client on its existing preview until reviewed.
- **Deploy.** No manual deploy or rollout. Owner merge triggers the normal pipeline. The flag is absent by default. Do not merge before the relevant approvals.
