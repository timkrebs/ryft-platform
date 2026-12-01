RFT-141 · RYFT Age, deliverable 1: the contract. Docs only; the app (RFT-142) builds against it before the server has it.

## What changes
- **`docs/API.md`:** a new section `GET /v1/age — RYFT Age`: the gates in order (beta gate, `404` while `age.enabled` is off, `locked` `birth_year_missing`, `unavailable` under 18 with the body `{"status":"unavailable"}`, `403 consent_required`, then `locked` `not_enough_data` with progress, `preliminary`, `ok`). The fields are `status`, `age`, `chronological_age`, `delta`, `interval`, `trend`, `window`, `confidence`, `components[]` (always six inputs, each with `value`, `unit`, `years`, `state`, `quality`, `source`, `needs[]`), `options[]`, `history[]` (the export) and `model_version`. There are examples for the full answer, preliminary, check-in only, no sex or weight, limited heart-zone minutes, each locked reason, under 18, `404` and `403`. Also: the flag in `GET /v1/config`, the day's `details.heart_zone_minutes` and `hr_minutes_awake` next to `zone_minutes` (which keeps its five zones), the Swift mirror, and a changelog entry "**RYFT Age (contract)**".
- **`docs/DECISIONS.md`:**
  - D333: the model v1 (the published formula unchanged), the 91-day window, and what is left out.
  - D334: heart-zone minutes per day, the `limited` threshold, and model 2026.11.3.
  - D335: confidence, the 90 % bootstrap interval, the trend, and the what-if.
  - D336: the weekly rows, the gates, consent, deletion, export, and rollback.
- **`docs/RYFT_AGE.md`:** the formula, the source of every number, what the number is not, and where RYFT differs from the paper.
- **`docs/work/`:**
  - the science file and the plan of 18 November (copied in);
  - the run's plan, design note and science decisions;
  - the privacy note, with the lines the January privacy version needs. That version must name RYFT Age.

## Decisions to look at
- **The name of the day key.** The day value is `heart_zone_minutes`, not "active-zone minutes": in capitals that is another maker's feature name, and the brand rule keeps it out of code and the API.
- **Gate order.** Under 18 and a missing birth year are checked before consent, so a minor sees nothing, not a consent screen.
- **Consent for the day value.** It is stored only under a consent that names RYFT Age (D311's way). So the rescore that fills it only matters after the January version.
- **The headline is live.** Its window ends yesterday and it is never stored. `history[]` holds the stored closed weeks.
- **The paper check is still open.** Every number comes from the science file: this session can't read the PDF, which sits outside `plattform/`.

## On merge
Nothing deploys: no code, no migration. `deploy.yml` runs; no service changes behaviour.

## Needs you
Nothing for this PR. The January privacy version must name RYFT Age before `age.enabled` goes on for anyone (`docs/work/2026-11-30-ryft-age-platform/privacy-note.md`).
