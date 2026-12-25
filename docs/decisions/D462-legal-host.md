## D462 — The legal pages are served from legal.ryftlab.de (2026-12-23)

**Superseded by D463** (2026-12-23). Only `www.ryftlab.de` moves to Framer; the apex stays on this
repository, so the legal pages keep their apex addresses. The switch (#472) was closed unmerged. The
`legal.ryftlab.de` record below is merged and goes in a later PR.

**What.** The legal pages get their own host, `https://legal.ryftlab.de`: `/privacy` and each archived
version at `/privacy/<version>`, `/terms`, `/impressum` and `/support`. The host is the same Firebase
Hosting site, `ryftlab-site`, with one CNAME to `ryftlab-site.web.app` (`infra/gcp/site.tf`,
`google_dns_record_set.site_legal_cname`), in the pattern of `docs.ryftlab.de` (D431).

**Why.** The owner moves the marketing site to Framer: `ryftlab.de` and `www.ryftlab.de` will point
there. The legal pages stay in this repository. A user's consent names a policy version, and
`deploy.yml` reads the live policy before it rolls the services (D388). Both need a host this
repository deploys. The platform must stop depending on the apex **before** DNS moves.

**What stays on the apex until the switch.** Everything: the marketing pages, the legal pages, the AASA
and `/admin`. One Hosting site answers every attached domain with the same content and cannot redirect
by host. So nothing is removed or redirected now. Removing the marketing pages from `web/` is a later PR,
after the switch.

**The order of the move.**
1. This record merges. The owner applies the one record, attaches `legal.ryftlab.de` in the Firebase
   console, waits for its certificate and checks that `https://legal.ryftlab.de/privacy` answers 200.
2. The switch merges, and only after that: `deploy.yml`'s policy gate and live check, `PRIVACY_POLICY_URL`,
   the uptime checks for `/privacy` and the AASA, and the site's canonical addresses read the legal host.
   Before the host answers, the switch blocks every production deploy.
3. Framer takes the site and redirects the old paths.
4. DNS for the apex and `www` moves to Framer, in a later PR and decision.

**CAA.** The set (D461) already allows `pki.goog` and `letsencrypt.org`, which Firebase uses. No CAA
change.

**Where the value lives.** Committed in `infra/gcp/site.auto.tfvars`
(`site_legal_cname = "ryftlab-site.web.app"`), like `site_docs_cname`. It is public, reviewed in the PR,
and the file's rule is that the site's records are never workspace variables. The variable defaults to
empty, and empty adds no record, so every plan stays valid without it. `tests/site.tftest.hcl` pins the
record, the committed value and the refusal of another host.

**Applying it.** Only with `-target='google_dns_record_set.site_legal_cname[0]'`: **1 to add, 0 to
change, 0 to destroy**. Never a full plan of `ryft-gcp`, which destroys the nutrition job. If
`loops_domain_verification` is not set in the workspace yet, every plan fails (D460). Runbook:
OPERATIONS → Apex site and apple-app-site-association → The legal host; `infra/gcp/README.md` step 13.

**What does not change.** The apex and `www` records, CAA, Loops' records, the legal texts, the
marketing pages, `deploy.yml`, monitoring and `web/`.

**Rollback.** Only while the switch is not merged: remove the domain in the Firebase console, revert the
PR, then the same targeted plan: 0 to add, 0 to change, 1 to destroy.
