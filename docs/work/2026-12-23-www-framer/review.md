# Review, 2026-12-23 (code-reviewer on a2d75910)

No blocker. Validation, both-states checks, Terraform counts and doc commands judged sound
(hashicorp/google 8.11.0: `rrdatas` updates in place, from the reviewer's knowledge of the provider
source; the plan's "forces replacement" note is the real proof, and the runbook stops on it).

| # | Finding | Class | Decision |
| --- | --- | --- | --- |
| 1 | Privacy text (`web/content/legal/en/privacy/2026-12-17.mdx:39,78`) describes the site as Firebase-only, no cookies, no analytics, nothing from third parties; www on Framer makes Framer a processor for visitors of www | should-fix | Out of this PR (the brief forbids legal-text changes). Named in D463 as the owner's item before the apply; in the report's "Needs you". |
| 2 | Waitlist origin `backend/cmd/api/waitlist.go:146-148` accepts only `https://ryftlab.de`; a Framer form posting to the api gets 403 | should-fix | No check turns red now. Named in D463 → Next for PR 2. |
| 3 | `CHECK_WWW` reads only `run:` of deploy.yml | nit | Kept: it guards the one place that checked www; deploy.yml passes. |
| 4 | Reverting the whole PR brings `--www` back, so the revert's site check is red until the redirect answers | nit | Kept the brief's rollback; the red check and the re-run are already in the runbook. Added the alternative (a PR that only sets the value back). |
| 5 | Garbled sentence in OPERATIONS ~4007 | nit | Fixed. |
| 6 | Dangling CNAME: if the Framer project drops the domain, another Framer project could claim www | nit | Added to D463 and the runbook: remove or point the record back at once. |
