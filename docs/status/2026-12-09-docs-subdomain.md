## docs.ryftlab.de CNAME to the science docs site (2026-12-09, D431)

- **PR.** #355 (`infra/docs-cname`).
- **Done.** Terraform defines the CNAME from `docs.ryftlab.de` to `ryftlab-docs.web.app` with TTL 300.
  Runbook step 10e covers the DNS and certificate checks.
- **Open.** The owner runs apply 3, then waits for Firebase to issue the certificate and show the
  domain as connected. Content deployment to `ryftlab-docs` is separate.
- **Deploy.** The merge runs `deploy.yml`. Services roll as on every merge, with no site change.
  From the repository root on an up-to-date `main` after the merge, run:

  ```bash
  terraform -chdir=infra/gcp plan -out=apply-3.tfplan
  # Proceed only for 1 to add, 0 to change, 0 to destroy: google_dns_record_set.site_docs_cname[0] alone.
  terraform -chdir=infra/gcp apply apply-3.tfplan
  rm infra/gcp/apply-3.tfplan
  ```
