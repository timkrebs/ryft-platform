## 2026-12-30 · Preserve re-delivery repeat history

Branch `fix/redelivery-repeat-history`

- **Done.** D475's spacing and overlap checks now receive the entire account-scoped, non-dry-run 400-day audit history, not a truncated newest-500 slice. Preserve newest-first claim/answer folding, transaction lock, consent, explicit repeat and spacing semantics. Added a throwaway-Postgres integration regression with 501 newer refusals, an older accepted claim/answer and an unanswered claim; unrelated account, old and dry-run rows remain excluded. Both the read and locked claim paths are checked.
- **Open.** CI must run the Postgres store test (the cloud environment has neither the Go toolchain nor Postgres). No provider calls, production queries, migration or configuration changes.
- **Deploy.** Owner review and merge only; CI/deploy then roll the API. Keep all five re-delivery pins empty until repeat protection and the existing pilot acceptance gates pass. No re-delivery or replay is triggered by this change.
