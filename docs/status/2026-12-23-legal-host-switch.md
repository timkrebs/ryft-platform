## Legal host switch (2026-12-23, D462)

- **PR.** `site/legal-host-switch` (B). PR A owns D462 and the legal domain setup.
- **Done.** Both deploy checks, the privacy URL returned by the api, and the static export's
  metadata use `legal.ryftlab.de`. Admin CORS accepts both origins. The policy version, texts,
  pages and invite links stay unchanged.
- **Open.** Merge only after
  `https://legal.ryftlab.de/privacy` answers 200 with the published, in-force version in
  `deploy/run/config.env` (OPERATIONS → GCP → 10g). Verify the apex AASA separately at cutover.
- **Deploy.** On merge, `deploy.yml` checks the legal host before rolling services with Sentry
  enabled and runs the full site check there. The owner targets only the two uptime checks below.
  Expect two replacements. Stop if anything else changes. Home stays on the apex.

  ```bash
  terraform -chdir=infra/gcp plan \
    -target='google_monitoring_uptime_check_config.this["ryft-site-privacy"]' \
    -target='google_monitoring_uptime_check_config.this["ryft-site-aasa"]' \
    -out=legal-host.tfplan
  terraform -chdir=infra/gcp apply legal-host.tfplan
  rm infra/gcp/legal-host.tfplan
  ```
