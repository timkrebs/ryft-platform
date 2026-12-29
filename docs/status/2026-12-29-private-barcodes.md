## Private barcodes after an unsuccessful scan (2026-12-29)

- **PR.** `feat/private-barcodes`, draft, stacked on #509 (`feat/food-catalog-de-prod`). D477 proposed, migration 0134. Plan, review and the app handover in `docs/work/2026-12-29-private-barcodes/`.
- **Done.** A separate idempotent link (`POST /v1/nutrition/foods/barcode/links`, `DELETE …/links/{id}`), `include_own` on the barcode lookup with `own_matches` (public `matches`/`conflicted`/`truncated` unchanged), the private table `nutrition.barcode_links` (owner RLS, composite FK to own foods, cascade on food and account), `barcode_links` in the nutrition export, `PublicGap()` for the gap list. `POST /foods/custom` unchanged.
- **Open.** Owner: approve D477; does the privacy text need to name linked codes (no policy version change here). Merge after #509. When #513 meets this branch, its gap call becomes `out.PublicGap()`.
- **Deploy.** On merge `deploy.yml`'s migrate job applies 0134 (a new empty table, grants, policies), then api rolls. No Terraform, no flag, no secret. Read-only check: `psql "$DATABASE_URL" -c "SELECT to_regclass('nutrition.barcode_links')"`.
