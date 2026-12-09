## D431 — docs.ryftlab.de serves the science docs from a second Hosting site (2026-12-09)

- The owner approved `docs.ryftlab.de` on 2026-12-09. Its Firebase Hosting site is `ryftlab-docs`
  (`USER_SITE`), alongside the default site in project `ryftlab-site`.
- Terraform manages the record in zone `ryftlab-de`, project `ryftlab-prod`. Apply 3 adds one CNAME
  with TTL 300. Its target comes from `site_docs_cname` in `site.auto.tfvars`.
- Firebase can validate over HTTP with a CNAME. We omit the optional `_acme-challenge` TXT because
  its value changes per issuance.
- The existing CAA set allows `letsencrypt.org` and `pki.goog`. The CAA, apex, www and mail records
  stay as they are.
- Content deployment to `ryftlab-docs` is separate. This decision leaves `deploy.yml` as it is.
