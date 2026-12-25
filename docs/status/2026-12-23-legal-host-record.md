## The legal host's record (2026-12-23, D462)

- **PR.** `infra/legal-host-record` (A). It merges before the switch (`site/legal-host-switch`, B).
- **Done.** `infra/gcp/site.tf`: `site_legal_cname` (default empty: no record) and its CNAME
  `legal.ryftlab.de.` → `ryftlab-site.web.app.`, TTL 300. The value is committed in `site.auto.tfvars`.
  Tests pin the record, the committed value, the refusal of another host and the zone-wide checks. The
  apex, `www`, CAA and Loops' records are unchanged.
- **Open.** The owner's, in order: (1) merge; (2) the targeted plan and apply below; (3) Firebase console →
  `ryftlab-site` → Add custom domain `legal.ryftlab.de`; (4) wait for the certificate; (5)
  `https://legal.ryftlab.de/privacy` answers 200 (OPERATIONS → Apex site and apple-app-site-association →
  The legal host). Only then may B merge.
- **Deploy.** `deploy.yml` changes nothing on the merge. No workspace variable to set. Never a full plan of
  `ryft-gcp` (it destroys the nutrition job); expect 1 to add, 0 to change, 0 to destroy:
  ```bash
  terraform -chdir=infra/gcp plan -target='google_dns_record_set.site_legal_cname[0]' -out=legal.tfplan
  terraform -chdir=infra/gcp apply legal.tfplan
  rm infra/gcp/legal.tfplan
  ```
