## Journal and behavior writes need consent; both sync paths share one limit (2026-12-23, D464)

- **PR.** `security/journal-behavior-consent-sync-limit`
- **Done.** `PUT /v1/journal/{day}`, `PATCH` and `POST /v1/behaviors` answer `403 consent_required` without a
  current consent and store nothing, checked again under the apply lock in the write's transaction. The reads and
  `DELETE /v1/behaviors/{id}` stay open. `POST /v1/wearables/healthkit/sync` shares the `sync` bucket with
  `POST /v1/sync`. `docs/API.md` has the refusals and a changelog row.
- **Open.** Close the drafts #435 and #437 once this merges: their code is in this PR. When #432 merges, its
  comment in `store/erase_health.go` about the journal save changes with it.
- **Deploy.** Nothing to deploy: the merge ships it. `deploy.yml` runs the migrate job with nothing to apply and
  rolls api and ingest; the site job changes nothing.
