## Sync upload record budgets and duplicate keys (2026-12-09, D430)

- **PR.** #351 (`ingest/sync-gzip`).
- **Done.** Both body encodings stream samples and sleep with a 25 000-entry budget per array. Ingest rejects
  repeated top-level keys, including case-folded names and a repeated key after an over-limit array. Decoder
  and handler tests cover both encodings and the API contract documents the refusals.
- **Open.** Nothing on the branch. The local gate ran without a container runtime, so CI's `test` (Postgres) and
  `smoke` jobs are the proof for this round.
- **Deploy.** The merge rolls ingest and API through `deploy.yml`. No manual deployment or migration.
