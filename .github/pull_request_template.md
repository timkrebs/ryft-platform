## What and why

## Steps before the merge
<!-- What the owner must do before the merge; scripts/premerge-check.sh refuses the merge until each is done
     (docs/OPERATIONS.md → Before a merge). "none", or per step a line "- <kind> <args>" and under it "  run: <command>".
     Kinds: smoke-consent <date>, secret-version <id> <n>, secret <id>, repo-variable <NAME> <value>,
     merged <owner>/<repo>#<n>, "[ ] confirm <text>" (only the owner ticks it). -->
```premerge
none
```

## Checks
- [ ] Title reads `area: what changed` (any area: `web`, `deploy`, `infra/gcp`, `events` …)
- [ ] Tests for the change, `make cloudrun-check` for `deploy/run`, `docs/` updated; a judgement call has a file `docs/decisions/D<n>-<slug>.md` (number from the head architect)
- [ ] A status fragment `docs/status/<yyyy-mm-dd>-<slug>.md` (done / open / deploy commands); `docs/STATUS.md` and `docs/DECISIONS.md` are not appended to (`docs-guard`)
- [ ] `docs/API.md` changed? Additive only, with a JSON example and a changelog entry
- [ ] Adds behaviour a user sees? Name its **signal** (log line, metric or field) and the **probe** that reads it after the deploy (a check in `scripts/smoke_prod.sh`, an uptime check, an alert, or a log query given here). Signal: … Probe: …

- [ ] Changes to `.github/`, `scripts/`, `.gitleaks.toml`, `web/config/` or `web/scripts/check-*` read line by line (a PR runs its own CI)

### If `web/` changed
- [ ] Copy in English, in `web/messages/en.json` and `web/content/` (the site is English only, web D18)
- [ ] Colours only from `tokens.css`; no new client JavaScript (D2)
- [ ] Legal text changed? Only the user publishes it; `portedFrom` removed if edited. A new privacy version goes with `PRIVACY_POLICY_VERSION` in `deploy/run/config.env` (Cloud Run, where deploy.yml ships it with the merge) and its copy in `docker-compose.yml` (equal to it) in the same PR (the strict check and `check_policy_in_force.sh` in `manifests`); the merge's `deploy.yml` run publishes the page with the site (its `site` job, once `SITE_DEPLOY` is on)
- [ ] Screenshots of changed pages, dark and light (the CI Playwright report has all of them)
