## smoke-prod reads the K1–K3 contract fields (2026-12-17)

- **PR.** `ops/smoke-contract-fields`.
- **Done.** After its sync, `scripts/smoke_prod.sh` checks that `goal_detail` and `focus_metrics` (`GET /v1/me`),
  `score.drivers` with each entry's `usual` (`GET /v1/days/{day}`) and `import_coverage` (`GET /v1/me/sync`) are
  present with their documented types (`scripts/lib/smoke_contract.py`). A failure rolls the deploy back. The api's
  smoke allowlist gains `GET /v1/me/sync`, read only. The PR template asks for the signal and the probe of every
  behaviour a user sees.
- **Open.** The smoke account syncs only steps, so it has no drivers: production's smoke proves `score.drivers` is
  served, not the shape of a `usual`. Reading one needs a synthetic resting HR or strain in the smoke's sync.
- **Deploy.** The merge ships it through `deploy.yml`. In the deploy job's log, look for `→ contract fields:`.
