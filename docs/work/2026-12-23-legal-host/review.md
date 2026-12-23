# Review: the legal host (D462), PR A (#471) and PR B (the switch)

code-reviewer, 2026-12-23, read-only, on #471's diff and on B's diff before its first commit.

## PR A (#471)

| # | Rank | Finding | Disposition |
|---|---|---|---|
| A1 | nit | `rejects_a_legal_cname_to_another_host` refuses only a non-Firebase host; `ryftlab-docs.web.app` would pass the validation. The committed-value regex in `site_file_sets_only_the_site_variables` is what pins the real target. | Kept as is: the same as docs; the committed value is pinned. |

Checked sound: plan valid with the variable empty; the targeted apply is 1 to add; all six places that cover `site_docs_cname` cover legal; CAA holds `pki.goog` and `letsencrypt.org`; the runbook's `check-hosting.mjs` flags are valid.

## PR B

| # | Rank | Finding | Disposition |
|---|---|---|---|
| B1 | should-fix | Every page's canonical, `og:url` and sitemap entry points at `legal.ryftlab.de`, while the waitlist (`backend/cmd/api/waitlist.go:147`) accepts only `Origin: https://ryftlab.de`. A visitor on `legal.ryftlab.de/` gets 403 on submit. The legal host also becomes the canonical copy of the marketing pages. | The brief sets `SITE_URL` to the legal host for the whole export. Kept, and reported to the head architect: the waitlist is off (`WAITLIST_OPEN`); the marketing pages leave `web/` in the PR after the switch. |
| B2 | should-fix | The app associates with `ryftlab.de`. The AASA probe now reads only the legal copy, which the app never uses. When Framer takes the apex, universal links and AutoFill break without an alert. | The brief moves `ryft-site-aasa` to the legal host explicitly. Kept, and reported as the main risk of the Framer move. |
| B3 | should-fix | The first local `web-e2e` had no Chromium: every spec failed in 0 ms. | Environment. Browsers installed, rerun (result in the PR body). |
| B4 | nit | The live-check pin in `check_workflows.sh` allows exactly one `check-hosting` line in the site job: a comment in a run block would fail CI. | Kept: strict on purpose; the policy-gate pin catches a removed `--policy-only` (tested). |
| B5 | nit | `direction-discovery.ts:253`: an `<a>` without `href` would throw. None exists; the origin assert already refused external links. | Kept. |
| B6 | nit | Stale words: `web/CLAUDE.md` (live check "ryftlab.de and www"), `alerts.tf:190`, `docs/API.md` examples, `science-docs.mjs:104`, `llms.txt:14-15`. | `web/CLAUDE.md` and root `CLAUDE.md` fixed. `alerts.tf` left (a policy text change shows in the next plan). API examples are historical. `llms.txt` and the docs site stay on the apex (marketing; Framer redirects). |
| B7 | nit | B sits next to A's lines in `infra/gcp/README.md` and OPERATIONS, and cites D462 from A. | Merge A first; merge `main` into B after A merges. |
