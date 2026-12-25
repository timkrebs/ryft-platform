## www.ryftlab.de on Framer, the apex stays (2026-12-23, D463)

- **PR.** `site/www-framer` (PR 1 of 2: the switch).
- **Done.** `site_www_cname = "sites.framer.app"`; its validation accepts exactly that target next to
  Firebase's forms (a rollback stays valid). `deploy.yml`'s live site check reads the apex only (no
  `--www`), and `check_workflows.sh` refuses `--www` or `www.ryftlab.de` in deploy.yml. The deploy gate
  and the uptime checks are unchanged on the apex. D462 superseded; #472 closed unmerged.
- **Open.** Before the apply: a privacy version that names Framer for visitors of `www` (the text in force
  says the site reaches only Firebase Hosting; D463). Then the owner's, in order: (1) merge; (2) the targeted plan and apply below; (3) Firebase console
  → `ryftlab-site` → remove the domain `www.ryftlab.de`; (4) Framer → "Check again", wait for the
  certificate; (5) the checks in OPERATIONS → Apex site and apple-app-site-association → www on Framer.
  Then PR 2 (its own brief): the apex's marketing pages redirect to `www`, the `legal.ryftlab.de` record goes.
- **Deploy.** On merge `deploy.yml` runs as on every merge (no service, migration or `web/` change, so
  `site` deploys nothing new); the `site` job's live check runs on the apex. Never a full plan of `ryft-gcp`; expect 0 to add, 1 to change, 0 to destroy:
  ```bash
  terraform -chdir=infra/gcp plan -target='google_dns_record_set.site_www_cname[0]' -out=www.tfplan
  terraform -chdir=infra/gcp apply www.tfplan
  rm infra/gcp/www.tfplan
  ```
