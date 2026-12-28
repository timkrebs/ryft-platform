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
There is no Strix or OpenAI integration, scheduled scan or production deployment.
