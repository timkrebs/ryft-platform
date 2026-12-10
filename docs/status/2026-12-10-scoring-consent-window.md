## Scoring consent at computation and write (2026-12-10, D432)

- **PR.** `scoring/consent-window-recheck`.
- **Done.** Both D334 keys require a local date from today minus 400 through today. The 455-date
  rescore still covers RYFT Age history. A pass using sex-specific Strain commits its daily score and
  workout loads together under the same grant, including workouts reaching across midnight.
- **Open.** The local sandbox blocks HTTP test listeners, skips PostgreSQL tests and has no container
  runtime for smoke. CI's test and smoke jobs remain pending. A midpoint Strain pass admitted
  before withdrawal can still write afterward.
- **Deploy.** A merge to main rolls scoring via `deploy.yml`. Check the rollout with
  `gh run list --workflow deploy.yml --branch main --limit 1`.
