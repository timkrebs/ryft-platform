# Review: docs.ryftlab.de CNAME (#355, D431)

code-reviewer, round 1, on e7849ea1. No blockers.

| # | Class | Finding | Fix |
|---|---|---|---|
| 1 | should-fix | `infra/gcp/tests/edge.tftest.hcl` (~693): the "no CNAME at api. or ingest." guard covers the mail CNAMEs and `site_www_cname`, not the new record | add `google_dns_record_set.site_docs_cname` to the `concat(...)` |
| 2 | nit | `infra/gcp/tests/dns.tftest.hcl` (43–47) empties the five site variables but not `site_docs_cname`, so its runs read the committed value | add `site_docs_cname = ""` |
| 3 | nit | status fragment names the branch, the PR is open | `#355` |
| 4 | nit | runbook docs paragraph: the curl has no `head -n 1` and expected result, no 24-hour stop | match the apex check, add the stop |

Sound: the plan is 1 / 0 / 0 (nothing else defines `docs.`), the validation and trailing-dot handling match www,
the 10c `_acme-challenge` stop doesn't contradict the docs paragraph, and the decision and fragment formats follow
their READMEs.

Round 2: the Codex handoff for these fixes was held for permission and never ran, so the lead made the four
one-line edits and re-ran the gate (fmt, `terraform test`, `make lint`).
