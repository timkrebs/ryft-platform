## P0: meals and water writable manually (2026-12-30, D478)

- **PR.** Draft, branch `feat/p0-meals-water-writable`. Plan, review and impact note in `docs/work/2026-12-30-p0-meals-water/`.
- **Done.** Separate diary and water gates with the flag re-read in the write transaction; `GET /v1/config` → `purposes`; privacy draft 2026-12-31 (EN/DE, not in force); naming lists and `policy_in_force_test.go`; API.md section, changelog and Swift mirror; smoke checks the new field.
- **Follow-up 1 (2026-12-31).** 2026-12-31 is `status: review` (not built, no permalink); iOS handover written to the owner's app branch `fix/fuel-purpose-drafts`; `impact.md` corrected (app #376 protects meal drafts only) with the five preconditions in order.
- **Open.** Counsel and owner on the text (OWNER notes); #432 before the switch; the 2026-12-23 chain's Garmin list; section 1's pilot flag guard; the switch PR (owner).
- **Deploy.** The merge rolls `api` (the other services with the same image) and builds the site without the review text. There is no migration. Both writes remain closed under 2026-12-17. Watch with `gh run list --workflow deploy.yml --branch main --limit 1` and `gh run watch RUN_ID --exit-status`. The switch is a later PR (`impact.md`).
