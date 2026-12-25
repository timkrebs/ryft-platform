## CAA allows Sectigo for Framer (2026-12-23, D461)

- **PR.** `infra/caa-sectigo`.
- **Done.** `infra/gcp/dns.tf`: `local.caa` gains `0 issue "sectigo.com"` after its three values, which
  stay in their order. `tests/dns.tftest.hcl` pins the four values in order and refuses `issuewild` for
  Sectigo. The site's records (`site.tf`) and every other record set are unchanged.
- **Open.** The owner's, in order: (1) merge; (2) the targeted plan and apply below; (3) `d CAA ryftlab.de`
  (OPERATIONS → Mail for ryftlab.de → Check every record) prints four values. Moving the site to Framer
  is a later, separate decision.
- **Deploy.** `deploy.yml` changes nothing on the merge. Never a full plan of `ryft-gcp` (it destroys the
  nutrition job); expect 0 to add, 1 to change, 0 to destroy:
  ```bash
  terraform -chdir=infra/gcp plan -target='google_dns_record_set.caa' -out=caa.tfplan
  terraform -chdir=infra/gcp apply caa.tfplan
  rm infra/gcp/caa.tfplan
  ```
