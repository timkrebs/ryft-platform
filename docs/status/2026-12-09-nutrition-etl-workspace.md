## Nutrition ETL workspace value and full-plan check (2026-12-09)

- **PR.** `docs: the nutrition ETL workspace value and a stop-check before a full GCP apply` (PR: pending).
- **Done.** The GCP runbook records the live pins and checks a saved plan for ETL deletes and replacements. The Cloud Run rollout steps now set the pins in HCP.
- **Open.** The owner runs these steps in order:
  1. In HCP workspace `ryft-gcp`, set the Terraform variable `nutrition_etl` to the [2026-12-09 value in the GCP runbook](../OPERATIONS.md#before-any-full-apply-the-nutrition-etl-stays) (HCL on, Sensitive off).
  2. Remove `nutrition_etl` from the local `infra/gcp/terraform.tfvars`.
  3. Run `terraform -chdir=infra/gcp plan -out=full.tfplan` and the runbook's jq check. Expect no nutrition ETL change. The two pending changes are #346's `ryft_notices` filter and the “meal photo spend high” alert text. The add, if any, is not a `nutrition_etl` resource.
  4. Apply the saved plan only after the check passes and every destroy is accounted for.
- **Deploy.** The owner applies the reviewed plan from the repository root with `terraform -chdir=infra/gcp apply full.tfplan`.
