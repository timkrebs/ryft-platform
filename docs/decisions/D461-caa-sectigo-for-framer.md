## D461 — The CAA set also allows Sectigo, for Framer's certificates (2026-12-23)

**What.** The owner rebuilt the marketing site in Framer. Framer issues its certificates through
Sectigo, and the zone's one CAA set (`infra/gcp/dns.tf`, `local.caa`) allowed only Let's Encrypt and
Google. Without a Sectigo entry Framer can't get a certificate for any name under `ryftlab.de`. The set
gains a fourth value, `0 issue "sectigo.com"`, after the three it holds, which stay as they are and in
their order:

- `0 issue "letsencrypt.org"`
- `0 issue "pki.goog"`
- `0 issuewild "letsencrypt.org"`
- `0 issue "sectigo.com"` (new)

**Why these four cover Framer.** Framer's help ("Troubleshooting custom domain issues") asks a CAA set for
`letsencrypt.org` and `sectigo.com`. Its SSL page also names Google Trust Services (`pki.goog`, already
in the set) and ZeroSSL, which issues under Sectigo's `sectigo.com`. If Framer later documents another
CA, that is a new value and a new decision.

**Issue, not issuewild.** Framer asks for a certificate per name, not for a wildcard, so `issuewild`
stays Let's Encrypt only. `tests/dns.tftest.hcl` (`caa_set_at_the_apex`) pins the four values in this
order and refuses an `issuewild` value for Sectigo.

**What does not change.** Where the site is served: the apex A records and the `www` CNAME
(`site.tf`, from the workspace variables `site_apex_a` and `site_www_cname`) still point at Firebase
Hosting. Moving the site to Framer is a later, separate decision. No other record set, the edge,
`deploy.yml`, monitoring or `web/` changes. There is still one CAA set, at the apex, and no `*.` set
(RFC 8659).

**The cost.** One more CA may issue for every name under `ryftlab.de`. CAA is the zone's only control
on that, and it stays limited to these four named entries.

**Applying it.** Only with `-target='google_dns_record_set.caa'`: **0 to add, 1 to change, 0 to
destroy**, the one `~` adding the Sectigo value. Never a full plan of `ryft-gcp`, which destroys the
nutrition job. If `loops_domain_verification` is not set in the workspace yet, every plan fails (D460);
set it first. Runbook: OPERATIONS → Mail for ryftlab.de → CAA for Framer; `infra/gcp/README.md` step 12.

**Rollback.** Revert the PR, then the same targeted plan: 0 to add, 1 to change, 0 to destroy. A
certificate Sectigo issued before stays valid until it expires; CAA only governs new issuance.
