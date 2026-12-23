## D463 — www.ryftlab.de is the Framer marketing site; the apex stays on this repository (2026-12-23)

**What.** The owner decided on 23 Dec: the marketing site runs in Framer on `https://www.ryftlab.de`.
`www` gets one CNAME to Framer's `sites.framer.app` (`infra/gcp/site.tf`,
`google_dns_record_set.site_www_cname`, the value committed in `site.auto.tfvars`). The apex
`ryftlab.de` stays on Firebase Hosting (`ryftlab-site`), deployed from `web/` by `deploy.yml`.

**Why the apex stays.** It is the app's link host, and everything below names it:
- the association file `/.well-known/apple-app-site-association` (`applinks` for `/day/*`, `/sleep/*`,
  `/invite/*` and the other routes, and `webcredentials` for AutoFill). The app's entitlements list
  `ryftlab.de` only, so `www` was never an app link host;
- the invite links, `https://ryftlab.de/invite/<code>`, and the URLs in pushes;
- the legal pages the app opens (`PRIVACY_POLICY_URL`) and their archived versions;
- the deploy gate, which reads the live policy at `https://ryftlab.de/privacy` before Cloud Run enables
  Sentry (`deploy.yml`, D388), and the uptime checks of the home page, `/privacy` and the association file.

**D462 is superseded.** With the apex kept, the legal pages need no host of their own. The switch to
`legal.ryftlab.de` (#472) is closed unmerged. Its record (#471, `site_legal_cname`) is merged; a second
PR removes it.

**The checks, before and after the apply.** After the merge and before the owner's apply, `www` still
redirects to the apex (Firebase's redirect domain); after it, `www` serves Framer. No check reads `www`
any more, so every deploy passes in both states: the live site check (`check-hosting.mjs`) loses
`--www`, and `scripts/check_workflows.sh` refuses `--www` or `www.ryftlab.de` in any run script of
`deploy.yml`. The deploy gate and the uptime checks stay on the apex, unchanged. `check-hosting.mjs`
keeps its `--www` option (`web/` is unchanged); nothing passes it.

**The validation.** `site_www_cname` accepts exactly `sites.framer.app` (with or without the trailing
dot) next to `<site id>.web.app` and `.firebaseapp.com`, so a rollback to Firebase stays valid. Not any
host under `framer.app`: a typo there would hand `www` to someone else's Framer project.

**CAA.** The set already allows `sectigo.com` (D461), which Framer's certificates need. No change.

**Applying it.** Only with `-target='google_dns_record_set.site_www_cname[0]'`: **0 to add, 1 to
change, 0 to destroy** (the record's `rrdatas` change in place). Never a full plan of `ryft-gcp`, which
destroys the nutrition job. If the plan shows a replacement (`-/+`) instead, it reads 1 to add, 0 to
change, 1 to destroy and `www` has no record for a moment: stop and decide. Then the owner removes
`www.ryftlab.de` from the Hosting site and presses "Check again" in Framer. Runbook: OPERATIONS → Apex
site and apple-app-site-association → www on Framer; `infra/gcp/README.md` step 14.

**What does not change.** The apex records, the legal texts, the marketing pages in `web/`,
`site_legal_cname`, CAA, Loops' records, the deploy gate, monitoring and the app.

**Open outside this PR (the owner's, before the apply).** The privacy policy in force (2026-12-17) says
that visiting the site reaches only Firebase Hosting, with no cookies, no analytics and nothing loaded
from third parties. Visitors of `www` will reach Framer, so the text needs Framer as a processor (and
whatever the Framer site loads or sets) in a new version, with `PRIVACY_POLICY_VERSION`, before `www`
serves Framer. This PR changes no legal text.

**A dangling record.** If the Framer project ever drops `www.ryftlab.de`, point the record back or
remove it at once: a CNAME to `sites.framer.app` that no project claims could be claimed by another one.

**Next (a second PR, from its own brief).** The apex's marketing pages redirect to `www`, and the
`legal.ryftlab.de` record goes. The waitlist accepts only the origin `https://ryftlab.de`
(`backend/cmd/api/waitlist.go`): a form on the Framer site that posts to the api is refused (403), so
that PR decides where signups come from.

**Rollback.** Revert the PR and run the same targeted plan and apply (back to `ryftlab-site.web.app`,
0 to add, 1 to change, 0 to destroy). Then add `www.ryftlab.de` in the Firebase console again with
"Redirect to an existing website" → `ryftlab.de`. The revert brings `--www` back, so the live site check
of the revert's deploy is red until the redirect answers again; then `gh workflow run deploy.yml --ref main`.
The services are not held by it: the `site` job runs beside `deploy`.
