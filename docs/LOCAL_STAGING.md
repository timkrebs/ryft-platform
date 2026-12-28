# Local staging for synthetic RYFT checks

Use a trusted checkout on a local Docker Engine with Docker Compose 2.24.4 or newer.
The wrapper requires Python 3 and a Unix socket. It gives each checkout a separate
Compose project. Builds and image pulls require network access. The running services
share only an internal Docker network. No ports are published.

```mermaid
flowchart TD
    Mac[Local test command] --> Docker[Local Docker engine]
    subgraph Local[Disposable internal network]
      Checks[Synthetic smoke checks] --> API[RYFT API]
      Checks --> Ingest[RYFT Ingest]
      API --> PG[(Temporary Postgres)]
      Ingest --> PG
      Ingest --> Bus[Pub/Sub emulator]
      Bus --> Scoring
      Scoring --> PG
      Bus --> Notify[Notify without APNs keys]
    end
    Docker --> Checks
    subgraph Production[Separate production environment]
      Live[Cloud Run] --> Data[(Production data)]
    end
    style Local fill:#176344,color:#fff
    style Production fill:#702323,color:#fff
```

From the worktree root, run one of these commands.

| Command | Effect |
| --- | --- |
| `python3 scripts/staging.py up` | Create the local stack with fresh keys, validate its network and run the synthetic smoke suite. Leave it running. |
| `python3 scripts/staging.py status` | List this worktree's running services. |
| `python3 scripts/staging.py check` | Validate the running stack and repeat the suite. This writes synthetic records. |
| `python3 scripts/staging.py test` | Create an independent project with fresh keys and data, run the suite, then tear it down. Use this for parallel runs. |
| `python3 scripts/staging.py down` | Stop this worktree's stack and discard the temporary database. |
| `python3 scripts/tests/staging_test.py` | Test the resolved configuration and isolation guards. |

Keep Docker running until cleanup finishes. After a failed persistent start use
`down` before retrying. Stopping Postgres discards its tmpfs data. After a branch
change recreate the stack to refresh images and keys. Run one writer per project.

The runner uses the repository's `make smoke` with synthetic observations,
the local API-key mode, consent enabled and the fake-provider round trip disabled.
It checks ingestion, scoring, API responses and notification metrics. The local
keys are accessible to Docker administrators. Never import backups, real health
data or production credentials. Keep this stack on a trusted development host.
It does not reproduce Supabase JWT verification, Cloud IAM, the edge or live APNs.
## GitHub Actions

Every pull request, push to main and manual CI run gets a disposable staging job on a
fresh hosted runner. The job starts the emulator, services and a new tmpfs database,
then runs the local synthetic fixtures. It has read-only repository access. Do not
add external sources, database imports, caches of test data or production credentials.
The check requires both multi-account tests and the unconfigured push path. It reads
service logs in memory for the fixture device UUID, selected body fields and bearer
markers. This complements the Go log allowlists and Postgres isolation tests. It cannot
prove the absence of all sensitive data in arbitrary code changes.

The job summary contains check outcomes only. A failed, cancelled or skipped staging
job blocks `ci-ok`. The wrapper runs Compose teardown in a finally block. The hosted
VM is disposable even on a hard cancellation. CI keeps its existing dependency checks,
and deploy retains the five image checks before cloud authentication.

## Optional OpenAI triage

Disabled by default. Automatic advice requires a push to main with a failed staging, Go, smoke or dependency
job. A separate runner checks out only the reporting script from the main commit.
It passes four GitHub result enums to the Responses API with `store=false`. Example input:

```json
{"smoke":"success","staging":"failure","test":"success","vulns":"success"}
```

No artifacts, fixtures, logs, source code, commit messages or branch names enter the
payload. The only allowed response selects a failed job. The summary text is local.
The suggestion cannot change a check result. The request may incur API charges and
provider abuse monitoring may still apply. The model has no staging or production access.

### Manual synthetic failure

After enabling advice, run `gh workflow run ci.yml --ref main -f advice_selftest=true`.
This runs the full manual CI suite without triggering deployment. The optional job
uses exactly the four fixed results above regardless of actual test outcomes.
It submits one Responses request and succeeds only if the provider selects staging.
Check **staging-advice** itself in the run. A skipped job or a green **ci-ok**
alone does not confirm connectivity. Missing credentials and invalid responses
fail the manual advice job without printing provider content. The default manual
run makes no request.

### Enable after the workflow change reaches main

1. Under Settings → Environments inspect `staging-advice`. Require selected branches
   with the sole rule `main` (branch), no tags and administrator bypass disabled.
   A deleted environment must be reconfigured before adding a key, as GitHub
   can recreate an unprotected environment when a job references it.
2. Use a dedicated OpenAI project with a restricted key for Responses requests.
   Add the key as the **environment secret** `STAGING_OPENAI_API_KEY` in
   `staging-advice`. Do not define a repository or organization fallback with
   this name. The reporting step maps it to the process variable `OPENAI_API_KEY`.
   Keep the credential out of Compose, local dotenv files and deployment environments.
3. Under Settings → Secrets and variables → Actions → Variables set the **repository
   variable** `STAGING_OPENAI` to `on`. The job condition runs before environment
   variables are available. Remove this variable to disable new requests.
4. Review the job summary on the next qualifying main failure. The PR job never
   calls OpenAI. To retire the integration also revoke the project key and remove
   the environment secret. No Strix agent or external scan runs in this workflow.

The staging guard pins read-only source and destination pairs for the smoke scripts,
synthetic generator, model policy files and emulator initializer. It rejects Compose configs, real
connection providers and mounts outside that list. These controls assume reviewed
source code. Review changes to fixtures, workflow permissions and the reporting
script before merge. Main-only protection does not prevent trusted main code
from using its own credentials.
