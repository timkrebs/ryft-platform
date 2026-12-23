# www.ryftlab.de moves to Framer; the apex stays (PR 1: the switch), 2026-12-23, D463

Brief: the head architect's, 23 Dec (the owner's decision of the same day). Base `main` `63e2ffa1`.

## Tickets

1. **Terraform** (Codex, verified by the lead). `infra/gcp/site.tf`: `site_www_cname` also accepts exactly
   `sites.framer.app` (with or without the trailing dot), nothing else outside `<site id>.web.app` /
   `.firebaseapp.com`. `site.auto.tfvars`: `site_www_cname = "sites.framer.app"`. `tests/site.tftest.hcl`:
   the record for Framer's target, the committed value, the refusal of look-alikes (`evil.framer.app`,
   `xsites.framer.app`, `sites.framer.app.evil.example`, `framer.app`).
   *Done when* `terraform fmt -check`, `validate` and `terraform test` pass.
2. **Deploy checks in both states** (Codex). `deploy.yml`'s live site check drops `--www`; `check_workflows.sh`
   refuses `--www` or `www.ryftlab.de` in any run script of deploy.yml; its test proves the refusal and
   that the current file passes. *Done when* `make lint` and `bash scripts/tests/check_workflows_test.sh` pass.
3. **Docs** (lead). D463 file, D462 marked superseded, OPERATIONS (the www move, 10g, the site job, the
   legal host section), `infra/gcp/README.md` step 14, OBSERVABILITY, the status fragment.

## Risks

- Between the apply and Framer's certificate, `https://www.ryftlab.de` may show a certificate error for
  minutes to hours. No check of ours reads `www`, so no deploy turns red.
- The provider might plan a replace (`-/+`) instead of an in-place update: then 1 to add, 0 to change, 1 to
  destroy, and the record is briefly absent. The runbook says to stop and read it.

## Rollback

Revert the PR, the same targeted plan and apply (back to `ryftlab-site.web.app`), then add `www.ryftlab.de`
again in the Firebase console as a redirect to `ryftlab.de`.

## Needs the owner

Merge; the targeted apply; remove `www.ryftlab.de` in Firebase; "Check again" in Framer; the checks.
