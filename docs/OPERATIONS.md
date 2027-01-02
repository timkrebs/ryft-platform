# RYFT — operations

How to deploy, where the secrets come from, how to watch the services and how to back up and
restore. RYFT runs on GCP only (**GCP** below); the EKS cluster, Argo CD, Vault, RabbitMQ and
every AWS resource are gone (D3, D246).

## GCP

RYFT runs on GCP serverless in the project `ryftlab-prod`, region `europe-west1`, with no
organisation (D216–D227; the design is `docs/work/2026-11-14-gcp/design.md`). `infra/gcp`
owns the platform. Its README lists what it owns and what it doesn't. Its state and runs live in
HCP Terraform: org `ryft-lab`, workspace `ryft-gcp`, CLI-driven, remote execution. CI's
`deploy.yml` owns the revisions (`deploy/run`). You apply Terraform. Nothing else does.

**The shell.** Every step runs in a shell where `TF_TOKEN_app_terraform_io` is unset, so
Terraform and the API calls use your `ryft-lab` login (`terraform login`). The steps marked
**old org** ran against `tim-krebs-org`, which is deleted now (steps 0 and 12–14). A leading
space keeps a command out of the history. In zsh, once per shell (or in `~/.zshrc`):

```zsh
setopt HIST_IGNORE_SPACE INTERACTIVE_COMMENTS
```

In bash: `HISTCONTROL=ignorespace`. `INTERACTIVE_COMMENTS` matters for pasting. Without it,
zsh treats a pasted `X=1   # note` as the command `#` with `X` in its environment, and `X` is
never set.

**When each step can run.** B is `infra, deploy: GCP and the deploy workflow`. A is the backend
on Pub/Sub and Cloud Run.

| # | Step | Can run |
| --- | --- | --- |
| 0 | Old org: the data key into 1Password | done |
| 1–6 | The project, bootstrap, budget rule, apply 1, secret values, the DNS move | B merged |
| 7 | Supabase, with `make pooler-check` on 6543 | A merged (the check and the CA are in A2) |
| 7a | The config PR | done in A2: the values are in git |
| 8 | First deploy | A merged, steps 5 and 7 done |
| 9 | Apply 2: invokers and mappings, then `make smoke-supabase` | step 8 |
| 10 | The site and the app | waits for C1 |
| 11 | Observability on Cloud Monitoring (D236) | the PR "observability on Cloud Monitoring" merged; step 10 done (the site's uptime checks). 11.6 waits for 11.4, 11.8 (once) for the PR "infra: the app alert channel by id" and 11.6's first apply |
| 12–14 | The retirement: Route 53, AWS and the old workspaces | done by hand on 2026-11-19 (D246); 14.3, the GitHub secrets, after D3 |
| 14b | [The beta launch: operations](#14b-the-beta-launch-operations-rft-235) | before G4 on 2027-01-07, with dependencies per step |
| 15 | Testers | step 10 done, C2 in force |
| 16 | The edge (D242): built, live, the deploy PR, locked | step 9 done, the PR "infra: the edge" merged, 16.1's roles; each phase after the one before it (`locked` after 7 clean days) |
| 17 | App Attest (D245, D247): the ring's container, its first version, `warn`, then `on`; the edge's path skip | the server PR merged; 17.2 once C2 names App Attest; `on` after 7 clean days of `warn`; 17.6 before 1000 or 1001 is enforced |

Each step ends with its stop rule. A stop means: do nothing further, find the cause, then start
that step again.

### Every plan and apply: the HCP provider stays enabled, and no apply after an error

- **The provider `hcp-terraform/app-terraform-io` stays enabled.** It was disabled on 14 December 2026; on 17 December
  the owner decided it stays enabled. A plan that fails with `invalid_target` means someone disabled it again. Enable it
  and plan again:

  ```bash
  gcloud iam workload-identity-pools providers update-oidc app-terraform-io \
    --workload-identity-pool=hcp-terraform --location=global --project=ryftlab-prod --no-disabled
  ```

- **Never apply a plan file after an error.** With HCP's remote execution, `plan -out=…` prints "Saved the plan" even
  when the plan failed. If the plan printed any error, don't run `terraform apply <file>`: fix the cause and plan again.

### Before any full apply: the nutrition ETL stays

A full plan (no `-target`) must not delete or replace any nutrition ETL resource. On 2026-12-09
the plan showed `1 to add, 2 to change, 3 to destroy`. The workspace value lacked `image_digest`,
so `local.nutrition_etl_job` was false and Terraform reported `index [0] is out of range for count`
for all three resources:

- `google_cloud_run_v2_job.nutrition_etl[0]`
- `google_cloud_run_v2_job_iam_member.nutrition_scheduler[0]`
- `google_cloud_scheduler_job.nutrition_etl[0]`

In HCP workspace `ryft-gcp`, set `nutrition_etl` as a Terraform variable with HCL on and Sensitive off.
Keep it out of the local, git-ignored `infra/gcp/terraform.tfvars`. HCP remote runs use the workspace
value even if the local file has the full object. For a new image digest, secret version or
`schedule_enabled` setting, change the workspace variable and plan again.

This workspace value matches the live job and paused scheduler on 2026-12-09:

```hcl
{
  image_digest            = "sha256:af3caf6aeb40843ae9d7a703130b6888642339e7531365a955a910a78ee2c550"
  database_secret_version = 2
  schedule_enabled        = false
  row_limit               = 1000
  full_import             = false
  cloud_sql               = null
}
```

- `image_digest` is the digest of the live job's image in the plan.
- `database_secret_version` is 2. The live job reads `DATABASE_URL` from version 2 of `nutrition-etl-db`.
- `schedule_enabled` is false. Both `serve` and `public_invokers` are true in `gates.auto.tfvars`, so `local.tick` is true. The module keeps the scheduler paused through `paused = !schedule_enabled || !local.tick`.
- `row_limit` is 1000 from the live job's arguments, `--source all --limit 1000`.
- `full_import` is false because the live job uses `--limit` instead of `--full`.
- `cloud_sql` is null because the live job uses `DATABASE_URL`. Cloud SQL mode uses `PGPASSWORD`.

Save the full plan. From the repository root, check only the resource addresses and action metadata:

```bash
terraform -chdir=infra/gcp plan -out=full.tfplan
set -o pipefail
terraform -chdir=infra/gcp show -json full.tfplan | jq -e '
  any(.resource_changes[]; .address == "google_cloud_run_v2_job.nutrition_etl[0]") and
  all(.resource_changes[] | select(.address | contains("nutrition_etl") or
      contains("nutrition_cloud_sql") or . == "google_cloud_run_v2_job_iam_member.nutrition_scheduler[0]");
      (.change.actions | index("delete")) == null)
'
```

The check prints `true` and exits 0 only when the job is in the plan and no nutrition ETL resource
is deleted or replaced. A replacement includes both a delete and a create.

**Stop if** the check fails or the summary shows a destroy you can't name. Don't apply.
Fix the workspace variable and plan again. Account for every destroy before applying.

### Coach decision log

The scoring tick looks back three local days for due work. The outbox relays each
nudge on the scored topic. Notify drains the account's pending records up to the
event day, and the next nudge drains records left behind by a delayed delivery.
For pending work older than 26 hours, check the outbox and the existing Event
backlog, Dead letters held and Tick missing alerts. Run these as the database
operator. Both queries return aggregate counts.

```sql
SELECT count(*) FROM coach_decision_pending
WHERE queued_at < now() - interval '26 hours';

SELECT count(*) FROM outbox
WHERE publisher = 'scoring' AND routing_key = 'scored' AND published_at IS NULL;
```

For repeating `coach_log_write` errors, diagnose the SQLSTATE or failure class
and use `scripts/dlq.sh` to replay the held delivery after the fix. Pending records
are consumed transactionally and replay refuses days past the 400-day retention
window. Inspect counts and errors without reading the briefs.

The merge deploys migrations 0097 and 0100 before the services roll. Notify needs
the rendered `PRIVACY_POLICY_VERSION` and 512 MiB. Before any version names the
log, reverting the code leaves the additive tables in place. Once a version
names it, remove that version from the naming list to stop writes while
withdrawal and retention continue.

### Meal recognition from a photo (D370–D374, D384)

The `api` service calls the direct Anthropic API. D2's deploy starts with model calls off, a monthly USD ceiling
of 0 and `nutrition.recognition` enabled at 0% with an empty allow-list; privacy 2026-12-08 opens the calls and a
ceiling of 10 USD, and the allow-list stays the only thing that lets a photo out (D389).

#### Before the merge

Create a key in an Anthropic Console workspace with a spend limit. Create its Secret Manager container and add
version 1 using a silent prompt. Keep the key out of files and shell history.

```bash
PROJECT=ryftlab-prod
gcloud secrets create anthropic-api-key --project="$PROJECT" --replication-policy=user-managed \
  --locations=europe-west1 --version-destroy-ttl=2592000s
read -rs KEY
printf %s "$KEY" | gcloud secrets versions add anthropic-api-key --project="$PROJECT" --data-file=-
unset KEY
```

From the PR checkout, adopt the container into the state once. The repository keeps no `import {}` blocks
(`tests/guards.tftest.hcl`), so this is a one-off command. Then plan the binding that grants access to `ryft-api`.
The plan must show the container unchanged, or an in-place update of labels at most, and one binding to create.
Stop if it shows any destroy or a replacement of the container.

```bash
terraform -chdir=infra/gcp import 'google_secret_manager_secret.this["anthropic-api-key"]' \
  projects/ryftlab-prod/secrets/anthropic-api-key
terraform -chdir=infra/gcp plan \
  -target='google_secret_manager_secret.this["anthropic-api-key"]' \
  -target='google_secret_manager_secret_iam_binding.accessor["anthropic-api-key"]'
```

After reviewing the plan, apply the same targets before merging. Cloud Run needs the enabled version 1 and its
accessor when `deploy.yml` rolls `api`.

```bash
terraform -chdir=infra/gcp apply \
  -target='google_secret_manager_secret.this["anthropic-api-key"]' \
  -target='google_secret_manager_secret_iam_binding.accessor["anthropic-api-key"]'
```

#### Enable for testers or roll out to the beta

Privacy 2026-12-08 is the first version that names meal photos on the direct Anthropic route (D389).
A tester needs the diary gate, a birth year at least 19 calendar years back, Plus, current health-data consent
and a grant for `meal_photo`. The app requests the meal-photo choice separately.

Use the admin flag route with `adm` and `API` from **Feature flags** below. Read the current flag first.
A `PUT` replaces its allow-list. At 0 %, only listed accounts pass. At 100 %, every account passes the flag
when enabled. Keep `rollout_pct: 0` and use the allow-list until a privacy version that names public
meal-photo access is in force. 2026-12-17, in force with D440, does not: it is the beta-scope text, and
under it the API refuses meal photos. Accounts eligible only by percentage need a meal-photo grant under a
version that names public access (`model.NamesMealPhotoPublic`).
Use [Going live for the beta](#going-live-for-the-beta) for the public rollout.

```bash
adm "$API/v1/admin/flags" | jq '.[] | select(.key == "nutrition.recognition")'
adm -X PUT "$API/v1/admin/flags/nutrition.recognition" \
  -d '{"enabled":true,"rollout_pct":0,"allow_user_ids":["<tester-account-uuid>"]}'
```

Cloud Run has `MEAL_PHOTO_MODEL_CALLS=on` and a $150 UTC monthly ceiling. Both
`MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK` and `MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK` must hold the configured
model's positive prices in USD per million tokens. A missing price or a model outside the verified list
closes new requests with `503` and `Retry-After: 60`. The current list contains `claude-haiku-5-5`.
When Anthropic changes the price, update both values in a config PR and cite its pricing page and the date.

To open local recorded calls, set `MEAL_PHOTO_MODEL_CALLS=recorded` and a positive
`MEAL_PHOTO_MONTHLY_CEILING_USD` in the Compose environment. Compose supplies sample prices.

#### Stop recognition

1. Disable the flag immediately.

   ```bash
   adm -X PUT "$API/v1/admin/flags/nutrition.recognition" \
     -d '{"enabled":false,"rollout_pct":0,"allow_user_ids":[]}'
   ```

   Admission, claim and the final dispatch check see the new flag on their next database read. A new photo request returns `404` without a code, and the photo
   option disappears when the app refreshes its flags.
2. Set `MEAL_PHOTO_MODEL_CALLS=off` in a config PR. After the redeploy, an otherwise eligible new photo request
   receives `503` with `Retry-After` of at least 60 seconds. The app says recognition is unavailable right now
   and stops, since its resend window is 45 seconds. The request creates no draft and uses no quota.
3. Disable or delete the key in the Anthropic Console. Each provider call fails with a counted `failed` draft
   (`failure_reason: provider_error`), with no automatic retry. The app says it could not recognise the photo
   and offers another photo, a manual retry or logging by hand.

#### Rotate the key

Create a replacement key in the same workspace and confirm that Secret Manager assigns it version 2.

```bash
read -rs KEY
printf %s "$KEY" | gcloud secrets versions add anthropic-api-key --project="$PROJECT" --data-file=-
unset KEY
```

Pin `key: "2"` for `ANTHROPIC_API_KEY` in `deploy/run/api.yaml` in a PR. Always pin a numbered version.
After the merge, `deploy.yml` rolls `api`. Check a call from an allow-listed tester with both consents and
the gates open. Then disable version 1 and revoke the old key in the Anthropic Console.

```bash
gcloud secrets versions disable 1 --secret=anthropic-api-key --project="$PROJECT"
```

#### Art. 15 access export (D374)

On the day you verify the access request, take the snapshot with the admin key. Use `ADMIN_API_KEY` from
the environment and set `ACCOUNT_ID` to the verified account's UUID. Pass the bearer header on stdin and
save the result in the restricted case directory with the rest of the access response.

```bash
(
  umask 077
  printf 'Authorization: Bearer %s\n' "${ADMIN_API_KEY:?ADMIN_API_KEY must be set}" |
    curl --disable --fail --silent --show-error --header @- --output nutrition-recognition.json \
      "https://api.ryftlab.de/v1/admin/users/${ACCOUNT_ID:?ACCOUNT_ID must be set}/nutrition-recognition"
)
```

The answer lists open drafts with their texts, tombstones, admission rows through the 24-hour filter, the
AI choice and choice history by purpose, and the account's quota and usage counters. It includes retention
periods by category. After 24 hours, an expired draft has no text and an admission row has no echoes, even
before cleanup. Draft text lasts up to 24 hours and tombstones up to seven days. The export captures what
exists when it runs. Expiry, withdrawal, discard and deletion proceed as usual during an access request.

#### Switch to Vertex AI later

Publish a privacy version that names meal photo processing through Google Cloud Vertex AI in `eu` and map it to
`MealPhotoRouteVertex` in `mealPhotoAIPolicies`. Vertex stays closed until that version is published, mapped and
in force and each tester makes a fresh grant. Direct-route grants cease to authorize recognition at the switch.
With the earlier photo gates satisfied, the app receives `403 ai_consent_required` and shows the meal photo consent
screen for the new route.

Disable recognition with the flag before switching providers so the old revision refuses new dispatches during
the rollout. Restore the rollout and allow-list after the new revision serves traffic.
Grant `roles/aiplatform.user` to the `ryft-api` service account in a Terraform change. In the config PR, set
`MEAL_PHOTO_PROVIDER=vertex`, add `MEAL_PHOTO_VERTEX_PROJECT` and `MEAL_PHOTO_VERTEX_LOCATION=eu` to the api
template and its config, and set `MEAL_PHOTO_MODEL` to the Vertex model ID. Extend the renderer and checker to
carry the two new settings in that PR.

#### Check cost

In Logs Explorer, select the `_AllLogs` view of the `ryft-logs` bucket in `ryftlab-prod`. Look up the
api's per-call line `msg="meal photo call"`, stored on Cloud Run as `jsonPayload.message`.

```text
resource.type="cloud_run_revision"
resource.labels.service_name="api"
jsonPayload.message="meal photo call"
```

Read the global counter for the current UTC month with the database operator's read access.

```sql
SELECT month, calls, cost_micro_usd, reserved_micro_usd,
       cost_micro_usd / 1000000.0 AS cost_usd,
       (cost_micro_usd::numeric + reserved_micro_usd) / 1000000.0 AS committed_usd
FROM public.model_spend_monthly
WHERE purpose = 'meal_photo'
  AND month = date_trunc('month', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date;
```

At 80 % of the ceiling or more, the API's daily notice tick (06:00–06:14 UTC) emits `meal photo spend high`
at WARN, so the notices alert mails once a day; the gauge moves every tick. Look for its
`ratio`, `spend_micro_usd`, `ceiling_micro_usd` and UTC `month` in Logs Explorer. It feeds the notices
alert. Raise `MEAL_PHOTO_MONTHLY_CEILING_USD` by a config PR or turn off `nutrition.recognition` to stop spend.

Compare the total with the workspace's billed usage in [Anthropic Console → Usage](https://platform.claude.com/spending/api-usage).

The ceiling applies to completed cost plus outstanding reservations. Admission reserves a bound of
7,651 input tokens and 2,048 output tokens at the configured prices. If that amount will not fit, the route returns
`429 recognition_quota` with `Retry-After` until the next UTC month. Claim and the final dispatch check
recheck the configured ceiling. Setting it to zero closes the budget after the config rolls out.

A provider response with usage replaces the reservation with the actual cost in the UTC month of admission,
even if the call crosses into a new month. Usage within the bound fits the reservation. If the provider
reports usage above the bound, the API charges the actual cost and emits `meal_photo_usage_above_bound`.
A send with no reported usage settles at the original reservation. On each API tick, the sweep charges
abandoned armed attempts at their reservation and releases abandoned unclaimed attempts after 95 seconds.
The tick repairs missing account usage from settled receipts before pruning. With a recorded dispatch
time, the account export uses the UTC month of dispatch. The global ledger survives consent withdrawal,
account deletion and merge. Health withdrawal erases drafts and rotates the revision inside the database
transaction, including when a pre-D2 API revision serves the withdrawal. Compare totals after outstanding reservations have cleared
and allow for calls that crossed midnight UTC. The provider workspace limit caps spending outside RYFT.
Keep it at most `MEAL_PHOTO_MONTHLY_CEILING_USD`.


### 0. Old org: the data key into 1Password

**Done** (design §5.3 steps 1–2). The data key was read from the old org's state, once, into
`~/.config/ryft/data-key-api` (its fingerprint noted for step 5) and into the 1Password item
"RYFT data key". The old org and its states are deleted since (D246), so this step can't run
again: the 1Password item and Secret Manager's `data-key` (step 5) are the key's two copies.

### 1. The project, as it is

```bash
gcloud projects describe ryftlab-prod --format='value(projectNumber,parent.id)'   # a number, no parent
gcloud billing projects describe ryftlab-prod --format='value(billingEnabled)'     # True
gcloud projects get-iam-policy ryftlab-prod --format='table(bindings.role,bindings.members)'   # only you
```

2-step verification is on for your Google account. In Search Console, add the domain property
`ryftlab.de` and copy its TXT value (`google-site-verification=…`, not secret) for step 2e.
Don't verify yet. The record answers only after step 6.

**Stop if** a parent (an organisation) appears, or another principal.

### 2. Bootstrap

Run this as the project owner, in bash or zsh, from the repository root on main. Leave
`TF_TOKEN_app_terraform_io` unset. You need to be logged in to `ryft-lab` (`terraform login`
once; `tfc_auth` reads that token) and to GitHub (`gh auth status`).

```bash
P=ryftlab-prod
PN=$(gcloud projects describe "$P" --format='value(projectNumber)')
TFC_ORG_ID=org-aus6gvWumndxZixQ                     # ryft-lab
POOL=hcp-terraform; PROVIDER=app-terraform-io
PLAN_SA=hcp-terraform-plan@$P.iam.gserviceaccount.com
APPLY_SA=hcp-terraform-apply@$P.iam.gserviceaccount.com

# 2a. APIs: the keep list on, everything else off.
KEEP=(artifactregistry.googleapis.com billingbudgets.googleapis.com cloudbilling.googleapis.com
  cloudresourcemanager.googleapis.com cloudscheduler.googleapis.com cloudtrace.googleapis.com dns.googleapis.com
  iam.googleapis.com iamcredentials.googleapis.com logging.googleapis.com monitoring.googleapis.com
  pubsub.googleapis.com run.googleapis.com secretmanager.googleapis.com serviceusage.googleapis.com sts.googleapis.com)
# Once the edge is built (step 16, edge = built or later), two more stay on: without them the loop below would
# try to switch off the load balancer's APIs. The line reads the committed gate (run from the repository root).
grep -qx 'edge = "off"' infra/gcp/gates.auto.tfvars || KEEP+=(certificatemanager.googleapis.com compute.googleapis.com)
# Include sqladmin.googleapis.com in KEEP when the Nutrition ETL uses an existing Cloud SQL socket (D270).
gcloud services enable "${KEEP[@]}" --project="$P"
for s in $(gcloud services list --enabled --project="$P" --format='value(config.name)'); do
  case " ${KEEP[*]} " in *" $s "*) continue ;; esac
  gcloud services disable "$s" --project="$P" || echo "still on: $s"
done
gcloud services list --enabled --project="$P" --format='value(config.name)'

# 2b. The workspace in ryft-lab (CLI-driven, remote execution, the root's Terraform version).
#     The token goes through stdin, never argv.
tfc_auth() { jq -r '"Authorization: Bearer " + .credentials["app.terraform.io"].token' ~/.terraform.d/credentials.tfrc.json; }
API=https://app.terraform.io/api/v2; CT='Content-Type: application/vnd.api+json'
tfc_auth | curl -sS -H @- -H "$CT" -X POST "$API/organizations/ryft-lab/workspaces" \
  --data '{"data":{"type":"workspaces","attributes":{"name":"ryft-gcp","execution-mode":"remote","auto-apply":false,"terraform-version":"1.16.7"}}}' \
  | jq -r '.data.id // .errors'
WS_ID=$(tfc_auth | curl -sS -H @- "$API/organizations/ryft-lab/workspaces/ryft-gcp" | jq -r .data.id)
echo "$WS_ID"                                       # ws-…

# 2c. The pool for app.terraform.io, pinned to the org and workspace IDs.
gcloud iam workload-identity-pools create "$POOL" --project="$P" --location=global \
  --display-name="HCP Terraform ryft-lab"
gcloud iam workload-identity-pools providers create-oidc "$PROVIDER" --project="$P" --location=global \
  --workload-identity-pool="$POOL" --issuer-uri=https://app.terraform.io \
  --attribute-mapping='google.subject=assertion.sub,attribute.terraform_organization_id=assertion.terraform_organization_id,attribute.terraform_workspace_id=assertion.terraform_workspace_id,attribute.terraform_run_phase=assertion.terraform_run_phase' \
  --attribute-condition="assertion.terraform_organization_id == '$TFC_ORG_ID' && assertion.terraform_workspace_id == '$WS_ID'"
gcloud iam workload-identity-pools providers describe "$PROVIDER" --project="$P" --location=global \
  --workload-identity-pool="$POOL" --format='value(attributeCondition)'   # both IDs, no name

# 2d. Two SAs: plan reads, apply writes. Each is usable only by its run phase.
gcloud iam service-accounts create hcp-terraform-plan --project="$P" --display-name="HCP Terraform plan (ryft-gcp)"
gcloud iam service-accounts create hcp-terraform-apply --project="$P" --display-name="HCP Terraform apply (ryft-gcp)"
for r in roles/viewer roles/iam.securityReviewer; do
  gcloud projects add-iam-policy-binding "$P" --member="serviceAccount:$PLAN_SA" --role="$r" --condition=None
done
for r in roles/run.admin roles/pubsub.admin roles/cloudscheduler.admin roles/secretmanager.admin \
         roles/artifactregistry.admin roles/dns.admin roles/logging.configWriter roles/iam.serviceAccountAdmin \
         roles/iam.serviceAccountUser roles/iam.workloadIdentityPoolAdmin roles/resourcemanager.projectIamAdmin \
         roles/serviceusage.serviceUsageAdmin; do
  gcloud projects add-iam-policy-binding "$P" --member="serviceAccount:$APPLY_SA" --role="$r" --condition=None
done
# Cloud Monitoring's (D236; on ryftlab-prod granted at step 11.2): the uptime checks, the dashboard, the
# alert policies, and reading the two notification channels.
for r in roles/monitoring.uptimeCheckConfigEditor roles/monitoring.dashboardEditor \
         roles/monitoring.alertPolicyEditor roles/monitoring.notificationChannelViewer; do
  gcloud projects add-iam-policy-binding "$P" --member="serviceAccount:$APPLY_SA" --role="$r" --condition=None
done
# The edge's (D242; on ryftlab-prod granted at step 16.1): the load balancer, Cloud Armor's policy, the certificates.
for r in roles/compute.loadBalancerAdmin roles/compute.securityAdmin roles/certificatemanager.editor; do
  gcloud projects add-iam-policy-binding "$P" --member="serviceAccount:$APPLY_SA" --role="$r" --condition=None
done
PS=principalSet://iam.googleapis.com/projects/$PN/locations/global/workloadIdentityPools/$POOL
gcloud iam service-accounts add-iam-policy-binding "$PLAN_SA" --project="$P" \
  --role=roles/iam.workloadIdentityUser --member="$PS/attribute.terraform_run_phase/plan"
gcloud iam service-accounts add-iam-policy-binding "$APPLY_SA" --project="$P" \
  --role=roles/iam.workloadIdentityUser --member="$PS/attribute.terraform_run_phase/apply"
gcloud projects get-iam-policy "$P" --flatten='bindings[].members' --filter="bindings.members:$APPLY_SA" \
  --format='value(bindings.role)'                   # the nineteen roles above, never roles/owner

# 2e. The workspace's variables (none sensitive; each prints 201, a 422 means the key exists: change it in the UI).
tfc_var() {  # tfc_var KEY VALUE [env|terraform]
  tfc_auth | curl -sS -o /dev/null -w "%{http_code} $1\n" -H @- -H "$CT" -X POST "$API/workspaces/$WS_ID/vars" \
    --data "$(jq -nc --arg k "$1" --arg v "$2" --arg c "${3:-env}" \
      '{data:{type:"vars",attributes:{key:$k,value:$v,category:$c,sensitive:false}}}')"
}
tfc_var TFC_GCP_PROVIDER_AUTH true
tfc_var TFC_GCP_WORKLOAD_PROVIDER_NAME "projects/$PN/locations/global/workloadIdentityPools/$POOL/providers/$PROVIDER"
tfc_var TFC_GCP_PLAN_SERVICE_ACCOUNT_EMAIL "$PLAN_SA"
tfc_var TFC_GCP_APPLY_SERVICE_ACCOUNT_EMAIL "$APPLY_SA"
tfc_var google_site_verification 'google-site-verification=<value from step 1>' terraform
# The GitHub WIF condition matches the repository and its owner by ID, not by name.
read -r REPO_ID OWNER_ID < <(gh api repos/timkrebs/ryft-platform --jq '"\(.id) \(.owner.id)"')
echo "$REPO_ID $OWNER_ID"                           # two numbers
tfc_var github_repository_id "$REPO_ID" terraform
tfc_var github_repository_owner_id "$OWNER_ID" terraform
# From step 11, not now: alert_app_channel, the Google Cloud app channel's resource name, which a policy
# shows only once you attached the device in the console: the workspace UI (step 11.1).

# 2f. Connect and plan once (speculative: it proves the plan SA's sign-in).
terraform -chdir=infra/gcp init                     # connects to ryft-gcp, which 2b made
terraform -chdir=infra/gcp plan                     # 125 to add (step 4)
```

- **APIs.** Without `--force`, `gcloud services disable` refuses a service that was used in
  the last 30 days, was enabled in the last 3 days, or that an enabled service depends on.
  `--force` would disable the dependants as well, so it is never used here. The project is new,
  so most defaults will be "still on" at first. Run 2a's loop again from day 4. What stays on
  after that is a dependency or in use. Terraform owns the same keep list
  (`google_project_service`, `disable_on_destroy = false`). Once the edge is built (step 16),
  `compute.googleapis.com` and `certificatemanager.googleapis.com` join it (18): the `grep … ||
  KEEP+=` line above adds them while the committed gate isn't `off`. Back at `edge = "off"` they
  leave Terraform's list but stay on.
- **Audience.** The provider has no `--allowed-audiences`. That gives GCP's default audience,
  the provider's full name. HCP Terraform sends it when only `TFC_GCP_WORKLOAD_PROVIDER_NAME`
  is set.
- **The condition** checks both IDs, not names. Workspace names can change. Module test runs
  carry no workspace claims, so they can't match.
- **The apply SA is owner-equivalent in effect**, because `projectIamAdmin` can grant any role.
  That comes with Terraform owning IAM. The boundary is the condition (one org, one workspace,
  apply phase only) plus `auto-apply` off. The stop rule still refuses `roles/owner` itself.
- **The Terraform version.** 2b pins the workspace to 1.16.7, the root's `required_version`.
  A remote run on another version fails at `init`.
- **Never** set `serve` or `public_invokers` as workspace variables. They live in
  `infra/gcp/gates.auto.tfvars`, so each flip is a reviewed PR.

**Stop if** a plan fails authentication; `attributeCondition` lacks either ID; or the apply SA
would need `roles/owner`.

### 3. The budget's 10 % rule

The budget "RYFT 50 EUR" exists (made by hand, design §7). Add the early warning at €5:

```bash
BILLING_ACCOUNT=$(gcloud billing projects describe ryftlab-prod --format='value(billingAccountName)')
BILLING_ACCOUNT=${BILLING_ACCOUNT#billingAccounts/}
BUDGET=$(gcloud billing budgets list --billing-account="$BILLING_ACCOUNT" \
  --filter='displayName="RYFT 50 EUR"' --format='value(name)')
echo "$BUDGET"   # one line: billingAccounts/<id>/budgets/<budget-id>
gcloud billing budgets update "$BUDGET" --add-threshold-rule=percent=0.10
gcloud billing budgets describe "$BUDGET" --format='yaml(amount,thresholdRules,budgetFilter)'
```

`describe` must show `0.1, 0.5, 0.9, 1.0`. If `budgetFilter` names no project, the budget counts
the whole billing account. That is fine while `ryftlab-prod` is its only project with a bill.

**Stop if** `describe` doesn't list `0.1`.

### 4. `infra/gcp` apply 1

`gates.auto.tfvars` on main says `serve = false`. Apply 1 creates everything except the
services' invoker bindings, the deployer's bindings on the services and the job, and the domain
mappings. The deployer's `run.developer` is project-wide until apply 2, because CI creates the
services at step 8.

```bash
terraform -chdir=infra/gcp plan -out=apply-1.tfplan
terraform -chdir=infra/gcp apply apply-1.tfplan
rm infra/gcp/apply-1.tfplan
```

```text
# Apply 1: 125 to add, 0 to change, 0 to destroy (on a rebuild today; the first apply 1 was 118, with
# grafana-reader and its monitoring.viewer and without D236's 6, D244's 1 and D247's 2).
#   16 APIs + 3 audit configs (Secret Manager, STS, IAM) + 2 service agents                  = 21
#    7 accounts + 1 token creator + 1 run.developer + 5 actAs                                = 14  (35)
#    1 GitHub pool + 1 provider + 1 workloadIdentityUser                                     =  3  (38)
#   13 secrets + 13 accessor bindings (app-attest-token-key's among them, D247)              = 26  (64)
#    9 topics + 9 publisher bindings + 10 push subs + 6 dead-letter source bindings + 2 hold = 36 (100)
#    1 Scheduler job + 1 Artifact Registry + 1 registry writer                               =  3 (103)
#    1 zone + 12 record sets (CAA, MX, apex TXT, DMARC, 6 CNAME, 2 SRV)                      = 13 (116)
#    1 log bucket + 1 sink                                                                   =  2 (118)
#    2 log-based metrics + 3 uptime checks (the site's) + 1 dashboard (D236)                 =  6 (124)
#    1 log-based metric (ryft_notices, D244)                                                 =  1 (125)
```

The site's uptime checks fail until step 10 serves it. Nothing pages: no alert policy exists before
step 11.1's variable.

Every line is a `+`. Expect one warning: the check `default_log_sink_disabled`, because the
`_Default` sink is still on. No change to the bootstrap: the pool `hcp-terraform`, the two
`hcp-terraform-*` SAs and their roles, your owner binding, the budget. Terraform adds IAM
members and audit configs per service, and never writes the project's whole policy, so none
of them appears. In the plan, check three things by eye:
- the provider `github-actions`' `attribute_condition` ends with
  `assertion.runner_environment == 'github-hosted'`;
- every topic's `message_storage_policy` names `europe-west1` only;
- the registry `ryft` has three `cleanup_policies`: `keep-5-most-recent`,
  `delete-untagged-after-30-days` and `delete-any-after-30-days`.

Then, once:

```bash
gcloud logging sinks update _Default --disabled --project=ryftlab-prod
gcloud logging sinks describe _Default --project=ryftlab-prod --format='value(disabled)'   # True
terraform -chdir=infra/gcp plan                     # No changes, and no warning
terraform -chdir=infra/gcp output name_servers      # the four ns-cloud-* servers (step 6)
```

Pub/Sub's service agent can take a minute to exist. If the apply fails on
`service-<number>@gcp-sa-pubsub.iam.gserviceaccount.com`, wait, then plan and apply again. The
new plan holds only what is left.

**Stop if** the plan has any change or destroy, or the add count isn't 125.

### 5. Secret values

The 13 containers exist since step 4. Each value goes in through stdin or a file, never on argv
and never on screen. Each `add` prints `Created version [N] of the secret [<id>]`. Every `N` must
be `1`, because `deploy/run` pins version 1. If one isn't, a PR moves that secret's pin in
`deploy/run` before step 8. For a `db-password-*` secret, that means `migrate.yaml` and the
service's YAML in one commit.

```bash
# The four role passwords: random, nobody needs to know them (step 8's migrate sets them in Postgres).
openssl rand -base64 32 | tr -d '\n' | gcloud secrets versions add db-password-api --project=ryftlab-prod --data-file=-
openssl rand -base64 32 | tr -d '\n' | gcloud secrets versions add db-password-ingest --project=ryftlab-prod --data-file=-
openssl rand -base64 32 | tr -d '\n' | gcloud secrets versions add db-password-scoring --project=ryftlab-prod --data-file=-
openssl rand -base64 32 | tr -d '\n' | gcloud secrets versions add db-password-notify --project=ryftlab-prod --data-file=-
# A hidden prompt for a pasted value: nothing on screen, in the history or on argv. (pbpaste stored
# whatever was on the clipboard, the command text itself included.) zsh's read syntax:
put() { read -rs "?Value for $1: " V; echo; printf '%s' "$V" | gcloud secrets versions add "$1" --project=ryftlab-prod --data-file=-; unset V; }
# The owner: Supabase's database password from 1Password, pasted at the prompt:
put db-password-owner
# Supabase -> Project Settings -> API Keys -> the secret key:
put supabase-secret-key
# ADMIN_API_KEY: a new value from 1Password's generator (item "RYFT ADMIN_API_KEY"):
put admin-api-key
# The two .p8 keys, saved from 1Password (their names carry the key IDs that step 7a needs):
gcloud secrets versions add apple-key-p8 --project=ryftlab-prod --data-file="$HOME/Downloads/AuthKey_<APPLE_KEY_ID>.p8"
gcloud secrets versions add apns-key-p8 --project=ryftlab-prod --data-file="$HOME/Downloads/AuthKey_<APNS_KEY_ID>.p8"
rm "$HOME/Downloads/AuthKey_<APPLE_KEY_ID>.p8" "$HOME/Downloads/AuthKey_<APNS_KEY_ID>.p8"
# PostHog's project API key (phc_…, never a personal phx_ key), PostHog -> Project settings. Needed
# before step 8 once deploy/run/api.yaml pins it (D231); while it doesn't, the api serves analytics null:
put posthog-project-key
pbcopy < /dev/null                                   # clear the clipboard you pasted from
```

A value stored wrongly (the version already exists) is fixed by a new version and a pin
move, not by `destroy`: add the right value with `put <secret>`, note the new number, and move
the pin in `deploy/run` (step 5's first paragraph). Then disable the wrong version:
`gcloud secrets versions disable <N> --secret=<secret> --project=ryftlab-prod`.

- `db-password-owner`: if 1Password lacks the value, reset it in Supabase → Database →
  Settings. Nothing else uses it.
- `otlp-token` gets no value any more: no revision pins it since D236 (it held one on
  ryftlab-prod, which every revision before D236 reads; step 11.6 removes it).
- `app-attest-token-key` (D247) gets no value here: its first version is step 17.2, only once C2's
  privacy text names App Attest. Until then no revision pins it.

The data key, design §5.3 steps 3–5. Use the version `add` prints. If it isn't `1`, the pin
in `deploy/run/api.yaml` moves too.

```bash
gcloud secrets versions add data-key --project=ryftlab-prod --data-file="$HOME/.config/ryft/data-key-api"
gcloud secrets versions access 1 --secret=data-key --project=ryftlab-prod | shasum -a 256 | cut -c1-16   # step 0's fingerprint
gcloud secrets versions access 1 --secret=data-key --project=ryftlab-prod | base64 -d | wc -c             # 32
rm "$HOME/.config/ryft/data-key-api"
```

If step 0's file is gone, paste the 1Password item at `put data-key` instead, then clear the
clipboard. The two checks stay the same. `rm` overwrites nothing on
APFS: FileVault protects the freed blocks (D211).

```bash
for s in $(gcloud secrets list --project=ryftlab-prod --format='value(name.basename())'); do
  echo "$s $(gcloud secrets versions list "$s" --project=ryftlab-prod --format='value(name.basename(),state)' | tr '\n' ' ')"
done                                                # 13 lines, each one version: 1 ENABLED (on a rebuild since D236, otlp-token's line has none; app-attest-token-key's has none until step 17.2)
```

**Stop if** the data key's fingerprint differs or its length isn't 32. Then use D211's fallback:
a new key, with the one-off statement before the api starts.

### 6. The DNS move

**Done:** the domain moved from Route 53 to Cloud DNS's zone, and Route 53 is deleted since
(D246). What follows is the move for a zone `infra/gcp` creates anew (new name servers, so
another change at GoDaddy).

```bash
dig +short NS ryftlab.de @1.1.1.1 | tee ~/ryft-ns-before.txt      # the servers in use: keep the file for a rollback
dig +norecurse DS ryftlab.de @a.nic.de                               # no DS record
terraform -chdir=infra/gcp output -raw godaddy_instructions
```

Before the switch, check every record against the new zone's own server (**Mail for ryftlab.de →
Check every record**): MX, the apex TXT (with the `google-site-verification=` string), DMARC, the
DKIM and other mail CNAMEs, both SRVs, CAA.

Then switch: GoDaddy → My Products → ryftlab.de → DNS → Nameservers → Change → "I'll use my own
nameservers". Enter the four `ns-cloud-*` from the output, without the trailing dot.

```bash
dig +norecurse NS ryftlab.de @a.nic.de     # again until the authority section lists the four ns-cloud-* servers
dig +short MX ryftlab.de @1.1.1.1          # the Microsoft 365 MX, unchanged
```

Send a mail from an outside address to your `ryftlab.de` address, and reply to it. **The old zone
stays for 48 h.** Resolvers that cached its NS records still ask it.

Then verify the domain: `dig +short TXT ryftlab.de @1.1.1.1` must show the
`google-site-verification=` string, then Search Console → ryftlab.de → Verify. Then make
`hcp-terraform-apply@ryftlab-prod.iam.gserviceaccount.com` a **verified owner**: Search Console →
Settings → Users and permissions → Manage property owners → Add an owner. Verification belongs
to the user who did it. The apply SA creates the domain mappings in step 9, and it can't as a
plain user.

**Stop if** a record differs from `infra/gcp/dns.tf`, or a DS exists. If mail fails after the
switch, set the old name servers back at GoDaddy at once (`~/ryft-ns-before.txt`, while their zone
still exists).

### 7. Supabase

In the dashboard:
- Connect → Transaction pooler: the host (`aws-<n>-eu-central-1.pooler.supabase.com`) and port
  6543 for the services. Session pooler: 5432 for migrate. The host and the project ref go into
  step 7a.
- Database → Settings → Connection pooling: the pool size. The default 15 is enough for at most
  26 clients (design §4).
- Project Settings → Data API: still off.
- Authentication → URL Configuration: the Site URL `https://ryftlab.de`, and redirect URLs only
  on `ryftlab.de`.
- Database → Settings → SSL Configuration: the CA is the Supabase Root 2021 CA, which PR A2
  committed as `backend/certs/supabase-ca.crt` (sha256 `700723581420dd1a…2c3b7`). The commands
  below use that file; a downloaded `prod-ca-2021.crt` is the same certificate.

Run these from the repository root on an up-to-date main (`git pull`): the ref and the pooler
host come from `deploy/run/config.env` (A2 put them in git), so nothing is typed or pasted. One
`verify-full` login as the owner on each port. It proves the CA and the host name on both ports,
and step 5's owner value. `-w` never prompts for a password, and `connect_timeout=10` ends a
hung connect:

```bash
REF=$(sed -n 's/^SUPABASE_PROJECT_REF=//p' deploy/run/config.env)
POOLER=$(sed -n 's/^SUPABASE_POOLER_HOST=//p' deploy/run/config.env)
echo "$REF $POOLER"                                  # ydgbemufggwnegbnjhkm aws-1-eu-central-1.pooler.supabase.com
PGPASSWORD=$(gcloud secrets versions access 1 --secret=db-password-owner --project=ryftlab-prod) && export PGPASSWORD
for port in 5432 6543; do
  psql -w "host=$POOLER port=$port dbname=postgres user=postgres.$REF sslmode=verify-full sslrootcert=backend/certs/supabase-ca.crt connect_timeout=10" \
    -tAc 'select current_user' || break               # postgres, twice; after a failure, no second try
done
```

Then, only if both printed `postgres`, pgx's unnamed statements through Supavisor's transaction
mode (design §4, D221). The services can't run against Supabase before step 8's migrate (the
schema lacks 0034 and 0035), so this is `TestPooler`'s read-only queries instead of a smoke: one
connection as the owner on 6543 with `default_query_exec_mode=exec`, everything in a
`READ ONLY` transaction that is rolled back, one attempt, 30 s at most. It needs Go
(`backend/go.mod`'s version):

```bash
make pooler-check                                    # "--- PASS: TestPooler", then "ok"
unset PGPASSWORD
```

It passes when it prints `--- PASS: TestPooler` and then `ok`. On the way it proves DateStyle,
IntervalStyle and bytea output, `SET LOCAL`, `set_config(…, true)` and the advisory lock in one
transaction, the store's parameter types there and back, a batch, and that no named statement is
left. It also proves the owner holds CREATEROLE and ADMIN OPTION on each `ryft_*` role, which
migration 0035 needs at step 8. Its log names `extra_float_digits 0 (configuration file)`. That is
Supabase's server config, and the owner has no role setting, so `TestPooler` reports it and checks
the float8 at the 15 digits Postgres prints then, not exactly (D228). The services' roles get 1
from migration 0035 at step 8, and step 9's role login checks it.

The login as `ryft_api.<ref>` on 6543 is at the start of step 9: Postgres learns that role's
password from step 8's migrate. A failed login trips Supavisor's breaker for the whole role
(`SUPABASE.md`). `make smoke-supabase` runs at step 9, against the deployed hosts.

**Stop if** a login fails, `ECIRCUITBREAKER` appears (wait it out; don't retry in a loop), or
`pooler-check` fails (a `--- FAIL` line, or no `ok`). `extra_float_digits 0` in its log is not a
stop. A failure in `TestPooler` after a good login (an error naming a prepared statement or a
parameter type) means `exec` mode doesn't work through Supavisor: the fallback is
`default_query_exec_mode=simple_protocol` (design §4), a PR in `deploy/run` and `internal/db`,
before step 8. An error that the owner `lacks CREATEROLE or ADMIN OPTION` means step 8's
migrate would fail with 42501, on 0035 and on any role password that changed. Dropping 0035
wouldn't help. First get the grant: only Supabase can give it (`supabase_admin` runs `GRANT
<role> TO postgres WITH ADMIN OPTION` for each role named; ask Supabase support). Then run step 7
again, and only then step 8.

### 7a. The config PR (before step 8)

**Done in PR A2 (2026-11-15):** the values are in git, in `deploy/run/config.env`, as you
confirmed them. None of them is secret, and no `FILL_ME_IN` is left:

| Key | Value | Source |
|---|---|---|
| `GCP_PROJECT_NUMBER` | `49741851924` | `terraform -chdir=infra/gcp output -raw project_number` |
| `PUSH_SA_ID` | `100999984647275261823` | `terraform -chdir=infra/gcp output -raw push_sa_unique_id` |
| `SUPABASE_PROJECT_REF` | `ydgbemufggwnegbnjhkm` | step 7 |
| `SUPABASE_POOLER_HOST` | `aws-1-eu-central-1.pooler.supabase.com` | step 7 |
| `APPLE_KEY_ID` | `3GY48KHYHL` (Sign in with Apple only; api) | Apple Developer → Keys |
| `APNS_KEY_ID` | `SJSACK4436` (APNs, Sandbox & Production, team scoped; notify, `apns-key-p8` version 2) | Apple Developer → Keys |

To check them against the sources, or after a change (a new key, another pooler host), edit
the file in a PR, run `make cloudrun-check`, and merge it before the next deploy. `deploy.yml`
refuses to run while a placeholder is left.

**Stop if** an output differs from the table, or `make cloudrun-check` fails.

### 8. First deploy

Set `GCP_DEPLOY=on`, then run `deploy.yml` by hand. The commands are
in **Deploy, roll back, rotate** below. **Stop if** `migrate`'s log lacks a `migration applied`
line for each new file (`0034_outbox_available_at.sql`, `0035_float_digits.sql`), or doesn't end
with `schema current`; or a revision isn't ready. This run
proves the revisions start. It doesn't prove they reach the database (the startup probe is
`/health/live`): step 9's role login and smoke do.

### 9. Apply 2: invokers and mappings

First, the role login moved here from step 7. Do it once. Step 8's migrate set the password and,
with 0035, the role's `extra_float_digits` (D228). From the repository root, as in step 7:

```bash
REF=$(sed -n 's/^SUPABASE_PROJECT_REF=//p' deploy/run/config.env)
POOLER=$(sed -n 's/^SUPABASE_POOLER_HOST=//p' deploy/run/config.env)
PGPASSWORD=$(gcloud secrets versions access 1 --secret=db-password-api --project=ryftlab-prod) && export PGPASSWORD
psql -w "host=$POOLER port=6543 dbname=postgres user=ryft_api.$REF sslmode=verify-full sslrootcert=backend/certs/supabase-ca.crt connect_timeout=10" \
  -tAc "select current_user, current_setting('extra_float_digits')::int >= 1, '0.30000000000000004'::float8"
                                                    # ryft_api|t|0.30000000000000004
unset PGPASSWORD
```

It passes on exactly `ryft_api|t|0.30000000000000004`. psql reads results as text, as the services
do in `exec` mode, so the third field is the float8 a service reads back. Every `ryft_api` server
connection opens after step 8's migrate (`deploy.yml` runs it before the services), so none still
has the old value. **Stop if** the line is anything else: `f` or `0.3` means the role's setting
doesn't hold through Supavisor's transaction mode. Then the fallback is
`default_query_exec_mode=cache_describe` (binary results, D228): a PR in `deploy/run` and
`internal/db`, deployed as in step 8, and then step 9 from the start.

Then the hold, before the `serve = true` PR is merged. That merge is a push to main, so it starts
`deploy.yml`, and its smoke would fail while nothing is public:

```bash
R=timkrebs/ryft-platform
gh variable set DEPLOY_HOLD_SERVICES --body '#<issue>' -R "$R"   # the reason: an issue number (The hold, below)
gh variable list -R "$R"                                          # DEPLOY_HOLD_SERVICES #<issue>
```

Then open a PR that sets `serve = true` in `infra/gcp/gates.auto.tfvars`. It is one line, and
CI's `terraform` job must be green. Merge it: its `deploy.yml` run ends green as held, with
nothing built or deployed. Then:

```bash
git pull
terraform -chdir=infra/gcp plan -out=apply-2.tfplan
terraform -chdir=infra/gcp apply apply-2.tfplan
rm infra/gcp/apply-2.tfplan
```

```text
# Apply 2: 15 to add, 1 to change, 1 to destroy (13 to add before D236).
#   4 run.invoker bindings, one per service (api, ingest, scoring, notify)                   =  4
#   + 4 run.developer for ryft-deployer on the services + 1 on the job migrate               =  5  (9)
#   + 2 domain mappings (api., ingest.ryftlab.de) + 2 CNAME record sets (from the mappings)  =  4 (13)
#   + 2 uptime checks (ryft-api-ready, ryft-ingest-ready; D236)                              =  2 (15)  to add
#   ryft-tick: paused true -> false                                                          =  1       to change
#   ryft-deployer's project-wide run.developer (google_project_iam_member...[0])             =  1       to destroy
```

The bindings' `members`: `allUsers` and `ryft-push` on api and ingest, `ryft-push` alone on
scoring and notify. They are authoritative, so an invoker added by hand is gone after any later
apply. The destroy is the deployer's project-wide role: from now on it holds `run.developer` on
the four services and the job only, and can update them but create nothing (`infra/gcp/README.md`
→ The deployer). No change to the zone's other records, the secrets, the topics and
subscriptions, the accounts, the audit configs or the WIF pool. After the apply, the check
`domain_mappings_ready` warns until the certificates are issued (15 minutes to 24 hours). If a
CNAME fails its precondition because the mapping has no record yet, plan and apply again after a
minute.

```bash
for h in api ingest; do
  gcloud beta run domain-mappings describe --domain="$h.ryftlab.de" --region=europe-west1 \
    --project=ryftlab-prod --format='value(status.conditions)'   # Ready True once the certificate is issued
  dig +short CNAME "$h.ryftlab.de" @1.1.1.1                       # ghs.googlehosted.com.
done
```

Once both mappings are Ready, release the hold and deploy main with the smoke. This run also
proves the deployer's narrowed rights: `jobs replace` and `execute` on `migrate` and `services
replace` on the four, each through its binding on the resource.

```bash
gh variable delete DEPLOY_HOLD_SERVICES -R "$R"
gh workflow run deploy.yml --ref main -R "$R"                    # the smoke auth follows the serving api (D286)
gh run list --workflow=deploy.yml -R "$R" --limit=3              # the new run on top, workflow_dispatch
gh run watch <run id> -R "$R" --exit-status
gh run view <run id> -R "$R" --log-failed                        # only after a red run
```

It worked when the run is green, `make smoke-prod` passed in it, and step 8's services loop shows
the revisions its summary lists.

A permission error on `run.*` in that run (`PERMISSION_DENIED` naming a `run.jobs.…`,
`run.executions.…`, `run.services.…` or `run.operations.…` permission) is a stop. The fallback
is this, and nothing else:
1. Set the hold again (as above).
2. A PR that restores the deployer's project-wide binding unconditionally: in
   `infra/gcp/iam.tf`, `count = 1` for `google_project_iam_member.deployer_run_developer`; in
   `infra/gcp/tests/gates.tftest.hcl`, its pin in `apply_2_serve_true_public_true` to `== 1`.
   Merge it once CI is green.
3. Its apply: exactly 1 to add (`google_project_iam_member.deployer_run_developer[0]`), 0 to
   change, 0 to destroy.
4. Delete the hold and dispatch `deploy.yml` with the smoke again, as above. Never a re-run of
   the red run. Write the missing permission into the hold's issue: narrowing the deployer again
   is a later PR.

Then the three tests (design §3, §5.1, §4):

```bash
# 1. 33 MiB through ingest.ryftlab.de must get OUR JSON 413, which proves HTTP/2 end to end.
#    Google's front end would answer an HTML 413. The smoke user's token never reaches argv.
#    The smoke account's token is a Google ID token of ryft-smoke (D286; Deploy, roll back, rotate →
#    The smoke authentication): `gcloud auth login` once, and roles/iam.serviceAccountOpenIdTokenCreator on it.
d=$(mktemp -d); python3 -I scripts/lib/smoke_auth.py mint "$d/token" && TOKEN=$(cat "$d/token"); rm -rf "$d"
f=$(mktemp); { printf '{"pad":"'; head -c $((33 << 20)) /dev/zero | tr '\0' a; printf '"}'; } > "$f"
printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sS -H @- -H 'Content-Type: application/json' \
  --data-binary @"$f" -w '\n%{http_code} %{content_type}\n' https://ingest.ryftlab.de/v1/sync
rm -f "$f"; unset TOKEN                             # "request body over 33554432 bytes", then 413 application/json

# 2. Three forged X-Forwarded-For entries; once a minute, three times (the line below is
#    sampled once a minute per instance, and a tick may have taken the minute).
for i in 1 2 3; do
  for h in api ingest; do
    curl -sS -o /dev/null -w "%{http_code} $h\n" \
      -H 'X-Forwarded-For: 203.0.113.7, 203.0.113.8, 203.0.113.9' "https://$h.ryftlab.de/health/ready"
  done
  [ "$i" = 3 ] || sleep 61
done
```

Then which entry `httpx.ClientKeys` took (at `XFF_TRUSTED_HOPS`, 1 here; D240). api and ingest log
a `client address` line for a request with `X-Forwarded-For`, at most once a minute per instance.
It holds no address (D222: no IP address in any log line), only `picked` (`xff` or `fallback`, the
shared key when no entry would do), `xff_index` (the picked entry's position from the left, from 0)
and `xff_entries`. That `ClientKeys` takes the right entry in each
shape Google could send (the address appended, a hop of its own after it, nothing appended) and
that `xff_index` points at that entry is proven by `TestStepNineUnderGoogleFrontEnd` in
`backend/internal/httpx`. This test checks which shape Google really sends.

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.message="client address" AND jsonPayload.xff_entries>=3' \
  --project=ryftlab-prod --freshness=10m --limit=10 \
  --format='value(resource.labels.service_name,jsonPayload.picked,jsonPayload.xff_index,jsonPayload.xff_entries)'
```

Your requests are the lines with `xff_entries` 3 or more (other callers send none of their
own). On both services:
- **Pass:** `picked` is `xff` and `xff_index` is `3`: the entry Google appended after your three
  is the key. `xff_entries` is 4, or more if Google adds a hop from its known front-end ranges,
  which `ClientKeys` skips.
- **Stop for testers** (not for the deploy): `xff_index` is 4 or more. Google appends a hop that
  `ClientKeys` doesn't skip, so every client would share one bucket. A PR adds the range from
  Google's published front-end ranges to `googleFrontEnds`, with a test case.
- **Stop for testers:** `xff_entries` is 3 and `xff_index` is 2. Google appended nothing, so
  the forged entry wins: the per-address limits can be dodged. Report it before the beta opens.
- **Stop for testers:** `picked` is `fallback`. Fewer entries arrived than `XFF_TRUSTED_HOPS`
  expects, so every client shares the fallback bucket: the value in `deploy/run/config.env` is wrong.
- No line with 3 or more entries on a host: send that host's loop again.

3. `make smoke-prod` against the two hosts, as the smoke user: the Google token of `ryft-smoke`
   (`gcloud auth login` once), `/v1/me`, a sync into that user, and the score read back, through the
   services on the transaction pooler. (`make smoke-supabase` is the local stack's: it signs in by
   email, which production no longer offers.)

```bash
make smoke-prod
```

Undo apply 2 with a PR that sets `serve = false`, the hold set before its merge (as above). Its
apply: 1 to add (the deployer's project-wide `run.developer` again), 1 to change (the tick
paused), 15 to destroy (step 9's 15; 16 with alerting on, the tick policy too), nothing stateful.

**Stop if** the plan isn't exactly the 15 adds, the tick and the one destroy above; a
certificate is still pending after 24 hours (then design §1's fallback, which you decide); the
dispatched run fails (a permission error on `run.*`: the fallback above, nothing else; any other
failure: **A normal deploy** below); or the 413 isn't ours (then a contract change, a 31 MiB cap:
design §3, api-contract-owner).

### 10. The site and the app *(C1, D233)*

Run from the repository root on an up-to-date main, in bash or zsh, as you, logged in to gcloud
and to Firebase (`npx --yes firebase-tools@$(cat web/.firebase-tools-version) login` once). In zsh,
run `setopt interactivecomments` first. Stock zsh doesn't treat `#` as a comment at the prompt, so a
line like `S=ryftlab-site   # taken? …` fails ("no matches found") and leaves `S` unset. No
billing account anywhere. Until 10f, `SITE_DEPLOY` is off, and every run of `deploy.yml` shows
"Site off" and stays green.

**10a. The environment `site`, the WIF split, then the site project** (C1 is merged; 10a.1
before the split's merge, `infra/wif-split`, D233; 10a.2 and 10a.3 after it). `deploy.yml`'s `site` job runs in its own GitHub environment
`site`. The pool's condition admits `deploy` and `site`, and each is its own principal set:
`ryft-deployer` binds `…/attribute.environment/deploy` alone, `site-deployer` `…/attribute.environment/site`
alone. So nothing the site job runs (firebase-tools and the dependencies npx resolves) can become
the services' deployer. In this order; the services keep deploying throughout.

1. **The environment `site`**, main only, with no secrets and no admin bypass:

   ```bash
   gh api -X PUT repos/timkrebs/ryft-platform/environments/site --input - <<'JSON'
   {"can_admins_bypass": false, "deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}
   JSON
   gh api -X POST repos/timkrebs/ryft-platform/environments/site/deployment-branch-policies -f name=main -f type=branch
   gh api repos/timkrebs/ryft-platform/environments/site --jq '{p: .deployment_branch_policy, bypass: .can_admins_bypass}'
   #   p: {"custom_branch_policies":true,"protected_branches":false}; bypass may print null (see below)
   gh api repos/timkrebs/ryft-platform/environments/site/deployment-branch-policies --jq '.branch_policies[] | [.name,.type]'   # ["main","branch"], nothing else
   gh api repos/timkrebs/ryft-platform/environments/site/secrets --jq .total_count           # 0
   gh api repos/timkrebs/ryft-platform/environments/site/variables --jq .total_count         # 0
   ```

   **Then confirm "admin bypass off" in the browser**, as for `deploy` (**Deploy, roll back,
   rotate → The first deploy**): Settings → Environments → `site` → "Allow administrators to
   bypass configured protection rules" must be **unchecked** (untick it and Save if not).
   `can_admins_bypass` is not in GitHub's REST schema, so the checkbox is the proof. Create the
   environment **before the merge**: a job naming an environment that doesn't exist creates it
   without a branch policy.

   **Stop if** the branch policy isn't `main` alone, the checkbox is still ticked, or the
   environment holds a secret or a variable (an environment variable overrides the repository's,
   `DEPLOY_HOLD_SERVICES` for one).

2. **The split's apply.** First check that `SITE_DEPLOY` is off, that no `deploy.yml` run is going,
   and that ci.yml's `ci-ok` is green on main's tip. Otherwise the dispatch below stops at "wait for
   ci-ok" and proves nothing about the sign-in:

   ```bash
   gh run list --workflow ci.yml --branch main --event push -L 1 -R timkrebs/ryft-platform --json headSha,conclusion --jq '.[] | [.headSha[0:7], .conclusion] | @tsv'   # main's tip, success
   gh variable get SITE_DEPLOY -R timkrebs/ryft-platform                          # off (or "variable SITE_DEPLOY was not found")
   gh run list --workflow deploy.yml -R timkrebs/ryft-platform -L 3 --json status --jq '.[].status'   # completed, each
   terraform -chdir=infra/gcp plan -out=wif-split.tfplan
   # Plan: 1 to add, 1 to change, 1 to destroy:
   #   ~ google_iam_workload_identity_pool_provider.github    attribute_condition: environment == 'deploy'
   #       -> environment in ['deploy', 'site'], and the description
   #   +/- google_service_account_iam_member.deployer_workload_identity    (create replacement, then destroy)
   #       member: …/attribute.repository_id/<id> -> …/attribute.environment/deploy
   #   Outputs: - github_principal_set, + deployer_principal_set, + site_principal_set
   terraform -chdir=infra/gcp apply wif-split.tfplan
   rm infra/gcp/wif-split.tfplan
   gcloud iam service-accounts get-iam-policy ryft-deployer@ryftlab-prod.iam.gserviceaccount.com --project=ryftlab-prod \
     --format=json | jq -r '.bindings[] | .role + " " + (.members | join(" "))'
   #   roles/iam.workloadIdentityUser principalSet://iam.googleapis.com/projects/<n>/locations/global/workloadIdentityPools/github/attribute.environment/deploy
   ```

   Then prove the services still sign in. Wait two minutes for IAM, then run deploy.yml by hand.
   It redeploys main's services with the smoke and says "Site off":

   ```bash
   gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform
   gh run list --workflow deploy.yml -L 1 -R timkrebs/ryft-platform    # the run's ID
   gh run watch <run id> --exit-status -R timkrebs/ryft-platform       # green: deploy, smoke, "Site off"
   ```

   **Stop if:**
   - `SITE_DEPLOY` is on: set it off first. Nothing orders the condition's update before the old
     member's removal, and IAM takes up to seven minutes to apply either, so in that window a
     `site` token could still match `ryft-deployer`'s repository-wide member.
   - A run is going, or main's newest `ci-ok` isn't `success`.
   - The plan holds anything else, or shows the binding as `-/+` (destroy, then create) instead of
     `+/-`.
   - `ryft-deployer`'s policy names anything but the `deploy` set.
   - The run's `deploy` job fails at "Sign in to Google Cloud". Dispatch once more after ten minutes
     (IAM propagates in up to seven). If it fails again, restore the old member by hand, and report:
     ```bash
     gcloud iam service-accounts add-iam-policy-binding ryft-deployer@ryftlab-prod.iam.gserviceaccount.com --project=ryftlab-prod \
       --role=roles/iam.workloadIdentityUser \
       --member="principalSet://iam.googleapis.com/projects/$(terraform -chdir=infra/gcp output -raw project_number)/locations/global/workloadIdentityPools/github/attribute.repository_id/$(gh api repos/timkrebs/ryft-platform --jq .id)"
     ```
     That member isn't in Terraform: the next apply leaves it. It also undoes the split, because the
     condition now admits `site` and that member matches every admitted job. So stop here:
     `SITE_DEPLOY` stays off, and 10a.3 and 10f wait until the cause is fixed and the member is
     gone again (the same command with `remove-iam-policy-binding`; the policy check above prints
     the `deploy` set alone).

3. **The site project**, its deploy account bound to the `site` set and nothing else.

   `ft` runs the firebase-tools of `web/.firebase-tools-version`, which main has only since C1.
   Without it, `firebase-tools@` would be whatever is newest.

```bash
# A function, not a variable: zsh doesn't word-split an unquoted $FT, so "$FT projects:…" fails there.
FTV=$(cat web/.firebase-tools-version); ft() { npx --yes "firebase-tools@$FTV" "$@"; }
S=ryftlab-site                                       # taken? stop: deploy.yml's SITE_PROJECT and SITE_DEPLOYER need a PR first
gcloud projects create "$S" --name="RYFT site"       # no --organization; never link a billing account
gcloud billing projects describe "$S" --format='value(billingEnabled)'   # False
gcloud services enable firebase.googleapis.com firebasehosting.googleapis.com iam.googleapis.com \
  iamcredentials.googleapis.com --project="$S"
ft projects:addfirebase "$S"                         # Spark, because there is no billing account
ft hosting:sites:list --project "$S"                 # one site, ryftlab-site; a 403 right after addfirebase is IAM
                                                     # propagation: wait a few minutes, then run it again

# addfirebase also creates the Admin SDK account, firebase-adminsdk-fbsvc, with roles/firebase.sdkAdminServiceAgent
# and a project-level roles/iam.serviceAccountTokenCreator. The project policy check below lists it too, and that is
# expected. Nothing of ours uses it: check it has no keys, then disable it.
ADMIN_SDK_SA=firebase-adminsdk-fbsvc@$S.iam.gserviceaccount.com
gcloud iam service-accounts keys list --iam-account="$ADMIN_SDK_SA" --project="$S" --managed-by=user   # empty
gcloud iam service-accounts disable "$ADMIN_SDK_SA" --project="$S"
gcloud iam service-accounts describe "$ADMIN_SDK_SA" --project="$S" --format='value(disabled)'        # True

# The deploy SA: Hosting, and reading whether its API is on; usable only through the GitHub pool in ryftlab-prod.
gcloud iam service-accounts create site-deployer --project="$S" --display-name="CI: Firebase Hosting deploys"
SITE_SA=site-deployer@$S.iam.gserviceaccount.com
gcloud projects add-iam-policy-binding "$S" --member="serviceAccount:$SITE_SA" \
  --role=roles/firebasehosting.admin --condition=None
# firebase deploy reads whether the Hosting API is on (serviceusage services.get); without this a 403 (10f).
gcloud projects add-iam-policy-binding "$S" --member="serviceAccount:$SITE_SA" \
  --role=roles/serviceusage.serviceUsageConsumer --condition=None
gcloud iam service-accounts add-iam-policy-binding "$SITE_SA" --project="$S" \
  --role=roles/iam.workloadIdentityUser --member="$(terraform -chdir=infra/gcp output -raw site_principal_set)"
gcloud projects get-iam-policy "$S" --format='table(bindings.role,bindings.members)'  # you as owner, the SA's two roles, fbsvc's two roles, nothing else
gcloud iam service-accounts get-iam-policy "$SITE_SA" --project="$S" --format=json \
  | jq -r '.bindings[] | .role + " " + (.members | join(" "))'
#   roles/iam.workloadIdentityUser principalSet://iam.googleapis.com/projects/<n>/locations/global/workloadIdentityPools/github/attribute.environment/site
gcloud iam service-accounts keys list --iam-account="$SITE_SA" --project="$S" --managed-by=user   # empty
```

**If you bound `site-deployer` before the split** (C1's 10a, to the repository's set
`…/attribute.repository_id/<id>`), swap it. Add the `site` set first, then remove the old one, and
print what is left:

```bash
S=ryftlab-site; SITE_SA=site-deployer@$S.iam.gserviceaccount.com
gcloud iam service-accounts add-iam-policy-binding "$SITE_SA" --project="$S" \
  --role=roles/iam.workloadIdentityUser --member="$(terraform -chdir=infra/gcp output -raw site_principal_set)"
gcloud iam service-accounts remove-iam-policy-binding "$SITE_SA" --project="$S" --role=roles/iam.workloadIdentityUser \
  --member="principalSet://iam.googleapis.com/projects/$(terraform -chdir=infra/gcp output -raw project_number)/locations/global/workloadIdentityPools/github/attribute.repository_id/$(gh api repos/timkrebs/ryft-platform --jq .id)"
gcloud iam service-accounts get-iam-policy "$SITE_SA" --project="$S" --format=json \
  | jq -r '.bindings[] | .role + " " + (.members | join(" "))'
#   roles/iam.workloadIdentityUser principalSet://iam.googleapis.com/projects/<n>/locations/global/workloadIdentityPools/github/attribute.environment/site
```

**Stop if** any of these:
- `billingEnabled` isn't `False`;
- `addfirebase` asks for a plan or a billing account;
- the project policy names anyone but you, `site-deployer` (with `roles/firebasehosting.admin` and
  `roles/serviceusage.serviceUsageConsumer` and nothing else) and `firebase-adminsdk-fbsvc` (with
  `roles/firebase.sdkAdminServiceAgent` and `roles/iam.serviceAccountTokenCreator` and nothing else);
- `firebase-adminsdk-fbsvc` has a user-managed key (you didn't make one, so find out who did before
  you delete it), or `describe` doesn't say it is disabled;
- the SA's policy has any line but the one `workloadIdentityUser` line ending in
  `attribute.environment/site`, especially `attribute.repository_id/…` or `attribute.environment/deploy`;
- the key list isn't empty.

The pool's condition pins the repository and owner by ID, `deploy.yml`, main, push or dispatch, and a
GitHub-hosted runner. So the `site` set is exactly that workflow's jobs in the environment `site`.

**10b. Two console settings** (Firebase console → `ryftlab-site`):
- Hosting → the site's menu → **release storage settings**: keep the 10 newest releases. On Spark
  storage is capped at 10 GB, every deploy keeps a version, and over the cap no deploy goes through
  *(the setting's wording is unchecked)*.
- Project settings → Integrations → **Cloud Logging**: leave it unlinked. Linked, Hosting would log
  every visitor's IP address and user agent for 30 days (design §8).

**10c. The custom domains** (C1 merged). Hosting → Add custom domain → `ryftlab.de` (quick setup),
then `www.ryftlab.de` with "Redirect to an existing website" → `ryftlab.de`. Copy every record the
wizard shows for each, exactly: for the apex, its A record(s) and the TXT `hosting-site=ryftlab-site`;
for www, either A record(s) and a TXT, or one CNAME (`ryftlab-site.web.app`). Since D463 `www` is
Framer's (**Apex site and apple-app-site-association → www on Framer**): add only the apex here, and
`www` again only for that section's rollback.

**Stop if** the console asks for Blaze to connect a domain (Spark doesn't allow it: stop, you
decide), or the wizard asks for any other record (an AAAA, an `_acme-challenge` TXT): `site.tf`
doesn't model it.

**10d. The records, then apply 3.** The values go into `infra/gcp/site.auto.tfvars` (the
variables are in `infra/gcp/site.tf`), in a PR:

```bash
git switch main && git pull --ff-only
git switch -c infra/site-dns
$EDITOR infra/gcp/site.auto.tfvars     # site_apex_a, site_apex_txt; site_www_a + site_www_txt, or site_www_cname
git commit -am "infra: the site's DNS records (GCP apply 3)"
git push -u origin infra/site-dns
gh pr create --fill
gh pr checks --watch                   # ci-ok green (the terraform job runs tests/site.tftest.hcl)
gh pr merge --squash --delete-branch
git switch main && git pull --ff-only
terraform -chdir=infra/gcp plan -out=apply-3.tfplan
terraform -chdir=infra/gcp apply apply-3.tfplan
rm infra/gcp/apply-3.tfplan
```

Its merge runs `deploy.yml` (the services, as on every merge; "Site off").

**Stop if** the plan has anything but `google_dns_record_set.site_*` to add and
`google_dns_record_set.apex_txt` to change (it gains the `hosting-site=` string): with A records
for www **3 to add, 1 to change, 0 to destroy**; with a CNAME for www **2 to add, 1 to change, 0 to
destroy**.

**10e. The certificates.** Wait until the console shows both domains as connected. That takes 15
minutes to 24 hours: the records must resolve and the CAA set already allows `pki.goog` and
`letsencrypt.org`.

```bash
dig +short A ryftlab.de @"$(terraform -chdir=infra/gcp output -json name_servers | jq -r '.[0]')"   # the wizard's address(es)
curl -sI https://ryftlab.de/ | head -n 1                    # an HTTP status line, no TLS error (a 404 before the first deploy)
```

**Stop if** a certificate is still pending after 24 hours.

**Science docs (D431).** The Hosting site `ryftlab-docs` in project `ryftlab-site` and its custom
domain `docs.ryftlab.de` were added through the Hosting API on 2026-12-09. Set only
`site_docs_cname = "ryftlab-docs.web.app"`. The TXT stop in 10c applies to the apex and www.
For docs, omit the optional `_acme-challenge` TXT. Its apply 3 plan must show **1 to add, 0 to
change, 0 to destroy**, for `google_dns_record_set.site_docs_cname[0]` alone. After apply, wait
for the console to show `docs.ryftlab.de` connected. Check the first zone name server and HTTPS:

```bash
dig +short CNAME docs.ryftlab.de @"$(terraform -chdir=infra/gcp output -json name_servers | jq -r '.[0]')"   # ryftlab-docs.web.app.
curl -sI https://docs.ryftlab.de/ | head -n 1               # an HTTP status line, no TLS error
```

**Stop if** the docs certificate is still pending after 24 hours.

**The legal host (D462).** `legal.ryftlab.de` on the same site `ryftlab-site`, one CNAME
(`site_legal_cname`): **Apex site and apple-app-site-association → The legal host**.

**10f. The switch, and the first site deploy.** Only after all three parts of 10a:
- the environment `site` exists;
- the split was applied at least ten minutes ago (IAM's propagation), and the dispatch after it
  was green;
- `ryft-deployer`'s one `workloadIdentityUser` member ends in `attribute.environment/deploy`
  (no repository-wide member left from 10a.2's fallback);
- `site-deployer`'s one member ends in `attribute.environment/site`.

Check the last two again:

```bash
gcloud iam service-accounts get-iam-policy ryft-deployer@ryftlab-prod.iam.gserviceaccount.com --project=ryftlab-prod \
  --format=json | jq -r '.bindings[] | select(.role == "roles/iam.workloadIdentityUser") | .members[]'   # …/attribute.environment/deploy alone
terraform -chdir=infra/gcp output -raw site_principal_set; echo         # …/attribute.environment/site
gcloud iam service-accounts get-iam-policy site-deployer@ryftlab-site.iam.gserviceaccount.com --project=ryftlab-site \
  --format=json | jq -r '.bindings[].members[]'                          # that one line, nothing else
gh variable set SITE_DEPLOY --body on -R timkrebs/ryft-platform
gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform
gh run list --workflow deploy.yml -L 1 -R timkrebs/ryft-platform    # the run's ID
gh run watch <run id> --exit-status -R timkrebs/ryft-platform
```

A run by hand deploys the services from main's tip too, with the smoke (as on every merge).

**Stop if** either account's members aren't its one line. **Stop if** `site` is red:
- Sign-in, or the live-release step's token, fails with a permission error on
  `iamcredentials…generateAccessToken`. Then `site-deployer` isn't bound to the `site` set (10a.3),
  or the job's environment isn't `site`. Set `SITE_DEPLOY` off. Never bind it to the `deploy` set
  or the repository's set.
- `firebase deploy` names a missing permission: add only that role to `site-deployer` on
  `ryftlab-site`, then dispatch again.
  - Found on the first deploy (2026-11-17, run 44101115872): a 403 on
    `serviceusage…/services/firebasehosting.googleapis.com` (`services.get`) is
    `roles/serviceusage.serviceUsageConsumer`. 10a.3 grants it now, so a new project doesn't hit it.
- It refuses the credentials themselves (the `external_account` file of WIF; they worked on the
  first deploy, 2026-11-17, run 44101115872). Set `SITE_DEPLOY` off and report it; the fix is a
  change in `deploy.yml`.
- The live check fails: the new release is live. Read its FAIL lines; if the site is broken, roll
  back (GCP → Deploy, roll back, rotate → The site).

**10g. The checks by hand**, the same assertions as the job's, plus Apple's CDN:

```bash
node web/scripts/check-hosting.mjs --base https://ryftlab.de \
  --policy-version "$(sed -n 's/^PRIVACY_POLICY_VERSION=//p' deploy/run/config.env)" --apple-cdn
for p in /privacy /impressum /terms /support; do
  curl -s -o /dev/null -w "%{http_code} $p\n" "https://ryftlab.de$p"            # 200 each
done
curl -s -o /dev/null -w "%{http_code} %{redirect_url}\n" https://ryftlab.de/de/privacy   # 301 …/privacy (web D18)
curl -sI https://ryftlab.de/.well-known/apple-app-site-association           # 200, content-type: application/json, no location
curl -sI 'https://ryftlab.de//evil.example/' | grep -i '^location' || echo 'no location'   # Google's front end: 307 /evil.example/ (web D21); never //evil.example, /\… or another host
curl -sI https://ryftlab.de/admin | grep -ci '^content-security-policy'      # 1
```

**Stop if** any line of `check-hosting.mjs` says FAIL, or any check above differs. Apple's CDN may
lag its first fetch: if only `--apple-cdn` fails, run it again after an hour, and stop if it still
fails after 24 hours.

**10h. The app.** The app build uses `https://api.ryftlab.de` and `https://ingest.ryftlab.de`. App
Store Connect's privacy, support and marketing URLs move to `https://ryftlab.de/…`. Check the
AASA's team ID. The Sign in with Apple return URL stays Supabase's. Until here, only
you sign in. Testers wait for C2 in force (step 15).

### 11. Observability on Cloud Monitoring *(D236)*

Cloud Monitoring is RYFT's only observability (D236, which supersedes D224's Grafana half): what
Google measures itself (Cloud Run, Pub/Sub), log-based metrics counted from lines the services
write, five uptime checks, the dashboard "RYFT · Overview" and eight alert policies, all in
`infra/gcp` (`monitoring.tf`, `alerts.tf`). Step 11 built five, with two metrics; the sixth, feedback
and admin access on a third metric, is your decision of 2026-11-19 (D244) and its own apply, step
14a.9. D441 added conditions 7 and 8. Eight is the cap, a test (`eight_conditions_at_most`).
Seven use the email `ryft-timkrebs` and the Google Cloud app channel created in the console.
Notices use the email only (D281). See
**When an alert fires** for each policy and OBSERVABILITY → Cloud Monitoring for the complete setup.
The Grafana steps that stood here (the reader key, the data source, the OTLP push, the synthetics,
the app rules) never ran, and are gone with D236.

The parts run in this order, 11.1 to 11.5 in one sitting, once the PR "infra: observability on
Cloud Monitoring; Grafana Cloud out" is merged and step 10 serves the site. 11.6 is a PR of its own
after 11.4. 11.7 deletes what is left in Grafana Cloud. 11.8 runs once, in this project only: its
11.1 to 11.3 ran before D237.

**11.1 The app channel's id, a workspace variable** *(D237)*. The Google Cloud app's device
("Mobile Devices" in the console) is a notification channel the API doesn't list, and only the
console can pick it. So you attach it to one policy by hand, read its resource name there, and give
Terraform that name. Its display name (your phone's) never reaches Terraform.

1. Console → **Monitoring** → **Alerting** → the policy **RYFT · Dead letters held** → **Edit** →
   **Notifications**: the Google Cloud app's device (under Mobile Devices), next to `ryft-timkrebs`
   → **Save**. On a new project, where no policy exists before 11.3, make a throwaway one instead
   (**Create policy**, any metric, the device as its only channel), and delete it after 2.
2. The resource name (the projection keeps the policies' edit records, which name who edited them,
   off the screen):
   ```bash
   gcloud monitoring policies list --project=ryftlab-prod --format='json(displayName,notificationChannels)'
   ```
   The policy you edited lists `projects/…/notificationChannels/<number>` entries. The email
   channel's is in every other policy too. The new one, the entry that isn't the email channel's,
   is the app's: written here as `<the app channel's id>`, the whole `projects/…/notificationChannels/<number>`.
3. app.terraform.io → organization `ryft-lab` → Workspaces → `ryft-gcp` → **Variables** →
   Workspace variables → **+ Add variable**. Variable category **Terraform variable**. Key
   `alert_app_channel`. Value `<the app channel's id>`. **HCL** off. **Sensitive** off: an opaque id
   that grants nothing, and Terraform doesn't mark it sensitive either, so the plan shows it in each
   policy (D237). Description: `The Google Cloud app's notification channel, by resource name (D237)`.
   **Add variable**.

While Email in the same console page lists `ryft-timkrebs`, the email channel needs nothing here:
`alerts.tf` names it. The id is per device: never in a committed file (`tests/monitoring.tftest.hcl`
fails on one). A new phone is a new device: 11.1 again, and the variable's new value.

**Stop if** the edited policy lists no entry besides the email channel's (the device wasn't saved:
Edit again; still none after a second Save: stop and report it, don't guess an id), or more than one (two devices: keep the one you want, Save, read again); the console
doesn't offer the device (open the Google Cloud app on the phone, signed in to the account that owns
`ryftlab-prod`, with its notifications allowed, then Edit again); or the variable's value isn't the
whole `projects/…/notificationChannels/<number>` (the plan refuses anything else).

**11.2 The plan.** First the apply account's four Monitoring roles, once (step 2d grants them on a
new project; `infra/gcp/README.md` → Variables):

```bash
P=ryftlab-prod; APPLY_SA=hcp-terraform-apply@$P.iam.gserviceaccount.com
for r in roles/monitoring.uptimeCheckConfigEditor roles/monitoring.dashboardEditor \
         roles/monitoring.alertPolicyEditor roles/monitoring.notificationChannelViewer; do
  gcloud projects add-iam-policy-binding "$P" --member="serviceAccount:$APPLY_SA" --role="$r" --condition=None
done
gcloud projects get-iam-policy "$P" --flatten='bindings[].members' --filter="bindings.members:$APPLY_SA" \
  --format='value(bindings.role)'                   # sixteen of step 2d's (nineteen once 16.1 ran), never roles/owner
for sa in $(gcloud iam service-accounts list --project="$P" --format='value(email)'); do
  echo "$sa $(gcloud iam service-accounts keys list --iam-account="$sa" --managed-by=user --format='value(name)' | wc -l)"
done                                                # every account 0, grafana-reader included
```

Then, from main:

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=monitoring.tfplan
```

```text
# Step 11's plan (serve = true, public_invokers = true, the variable set): 13 to add, 0 to change, 2 to destroy.
#   read: data.google_monitoring_notification_channel.email[0] (ryft-timkrebs); the app's is the variable
#   2 log-based metrics (ryft_ticks, ryft_errors)                                             =  2
#   + 5 uptime checks (ryft-site-home, ryft-site-privacy, ryft-site-aasa, ryft-api-ready,
#     ryft-ingest-ready)                                                                      =  5  (7)
#   + 1 dashboard (RYFT · Overview)                                                           =  1  (8)
#   + 1 uptime policy + 4 PromQL policies (5xx, tick missing, dead letters, event backlog)    =  5 (13)  to add
#   google_service_account.this["grafana-reader"]
#   + google_project_iam_member.grafana_reader (roles/monitoring.viewer)                      =  2       to destroy
# The variable unset (the gate off): 8 to add, 0 to change, 2 to destroy; no channel read, no policy.
# Under the stop line (public_invokers = false): 10 to add with the gate on, 6 with it off (no
# ryft-api-ready, no ryft-ingest-ready, no tick policy); the same 2 to destroy.
```

Each policy's `notification_channels` is two entries, the email channel's name, then `<the app
channel's id>` in clear (D237). Outputs: `grafana_reader_email` goes,
`monitoring` comes. No change to the secrets (`otlp-token` and its accessor stay, 11.6), the
invoker bindings, the topics and subscriptions, the log bucket and sink, the zone, the WIF pool or
the deployer. The two destroys hold no data: `grafana-reader` never had a key (the loop above), and
nothing reads as it.

**Stop if** the counts are not your gate's line above; anything changes, or anything else is
destroyed; the email channel's data source fails (no channel, or more than one, named
`ryft-timkrebs`); the plan fails with `alert_app_channel is the email channel ryft-timkrebs` (11.1's
2 took the email's entry: the other one is the app's) or with the variable's validation (not the
whole resource name); the two entries of a policy's `notification_channels` are the same; a 403
on `monitoring.*` (the four roles above); or `grafana-reader` has a key (delete it with
`gcloud iam service-accounts keys delete`, then find out who made it).

**D441 incremental plan** for a workspace that already has the six pre-beta policies.

From the repository root on main, use the four targets and saved plan in the
[D441 status fragment](status/2026-12-16-beta-alerts.md).

```text
# alert_app_channel set: 3 to add, 1 to change, 0 to destroy.
#   + google_logging_metric.apns_refusals                         ryft_apns_refusals
#   + google_monitoring_alert_policy.promql["notify-failing"]      RYFT · Notify failing
#   + google_monitoring_alert_policy.promql["instances-at-limit"]  RYFT · Instances at the limit
#   ~ google_monitoring_alert_policy.promql["push-backlog"]         5 minutes for scoring, 15 for others
# alert_app_channel unset throughout: 1 to add, 0 to change, 0 to destroy (the metric only).
# Counts for the D441 changes are the same under the stop line.
```

With alerting on, verify eight policies directly in Cloud Monitoring while the tick runs and seven
with the stop line active. Review both channels on the new policies and an in-place backlog update.

**Stop if** the plan destroys anything or changes any resource outside those four addresses.

**11.3 The apply.**

For D441, follow the saved-plan apply, Cloud Monitoring and Cloud Logging checks, and targeted
re-plan in the status fragment linked in 11.2.
These commands are for step 11's original setup.

```bash
terraform -chdir=infra/gcp apply monitoring.tfplan
rm infra/gcp/monitoring.tfplan
terraform -chdir=infra/gcp output monitoring        # alerting true, the 5 policies, the 5 checks, the 2 metrics (6 and 3 since 14a.9)
terraform -chdir=infra/gcp plan                     # No changes
```

Monitoring → Uptime checks lists the five; each is green within 10 minutes (two runs from each of
the three locations). Monitoring → Dashboards → **RYFT · Overview** shows requests, instances and the
backlog at once; the ticks and the ERROR lines fill in from now on.

**"RYFT · Tick missing" may open once, by design.** A log-based metric counts from its creation,
not back, so until the first tick after the apply has been counted (up to 15 minutes, two ticks if
the query wants two points, plus Monitoring's lag) no service has an ok tick: one incident, all four
services, on both channels. It closes within the hour (the first counted ticks, then 5 minutes
held), which also proves the metric counts the tick lines that go to `ryft-logs`.

**Stop if** the second plan isn't "No changes" (a dashboard that differs at every plan is a bug of
this PR's JSON: report it); a check isn't green after 15 minutes (the check's page names the
location and the answer); or "Tick missing" is still open 90 minutes after the apply. Then Logs
Explorer: `jsonPayload.message="tick"` must show a line per service every 15 minutes. Lines there
but an empty ticks panel on the dashboard: the metric doesn't see them; stop, and report it.

**11.4 A test alert on both channels.** One message to a dead-letter topic: the hold subscription
holds it, and "RYFT · Dead letters held" fires within 10 to 15 minutes (evaluated every 5 minutes,
held 5; Pub/Sub's metrics lag 2 to 4 minutes):

```bash
CLOUDSDK_API_ENDPOINT_OVERRIDES_PUBSUB=https://europe-west1-pubsub.googleapis.com/ \
  gcloud pubsub topics publish ryft-dlq-notify --project=ryftlab-prod --message='runbook step 11.4: a test, not an event'
```

Both the email to `ryft-timkrebs` and a push on the Google Cloud app name the policy and
`dlq-notify-hold`. Then clear it:

```bash
scripts/dlq.sh --project ryftlab-prod list           # dlq-notify-hold: the one test letter
scripts/dlq.sh --project ryftlab-prod purge notify   # type PURGE
```

Monitoring → Alerting → Incidents: the incident closes within 15 minutes, and both channels get the
closing notice.

**Stop if** a channel gets nothing within 20 minutes (Monitoring → Alerting → the incident: opened
but not delivered is the channel; Edit notification channels → its row → **Send test
notification**; only the email arrives: the policy's second channel isn't the device, so check
`alert_app_channel` against 11.1's 2); `list` shows another letter than yours (then it is a real one: **Dead letters
and the outbox**, before the purge); or the incident is still open 20 minutes after the purge.

**11.5 Error Reporting's notifications** (free). Console → **Error Reporting**. It needs the
Error Reporting API, which is not on step 2a's keep list (`project.tf`, pinned by
`tests/guards.tftest.hcl`). Where the page shows error groups, **Configure notifications** (top of
the page) → tick the `ryft-timkrebs` email and the app channel → **Save**: you then hear of each new
error group and of each resolved one that comes back.

**Stop if** the page asks to enable the API. Enabling it is your decision, not a click on the way.
Three things speak against it today (D236):
- it is an API outside the keep list, so it needs a PR to `project.tf`;
- Error Reporting keeps its error events on its own terms, which the privacy text's 14 days in the
  EU may not cover, so C2 would have to say so;
- it groups only errors whose stack trace is in a field it knows (`message`, `stack_trace`,
  `exception`), and the services' `panic` line has it in `stack`, so panics wouldn't group.

If you want it anyway, say so and it gets its own PR: the API in `project.tf`, the privacy check,
and the panic line's field. Until then, the `ryft_errors` panel and the dashboard's logs panel show
every ERROR line.

**11.6 `otlp-token`, in a PR of its own** *(after 11.4, and after a deploy of this PR's revisions)*.
No revision of this PR reads the secret, but every older one does, and a revision whose secret is
gone doesn't start: a rollback to one (**Deploy, roll back, rotate**) needs it. So first, no
revision that can still serve may read it:

```bash
for s in api ingest scoring notify; do
  gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod \
    --format='value(status.traffic[].revisionName)'                     # the revisions serving
done
for s in api ingest scoring notify; do
  for r in $(gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format='value(status.traffic[].revisionName)'); do
    echo "$s $r $(gcloud run revisions describe "$r" --region=europe-west1 --project=ryftlab-prod --format=json | grep -c otlp-token)"
  done
done                                                                    # every line ends in 0
```

Then the PR. `prevent_destroy` stops a plain removal, so it takes two applies:
1. **PR 1:** `otlp-token` leaves `local.secret_accessors` (`secrets.tf`); a `moved` block puts its
   container into a new `google_secret_manager_secret.retired["otlp-token"]` without
   `prevent_destroy`, and its accessor into `…_iam_binding.retired["otlp-token"]`;
   `tests/iam.tftest.hcl` and `guards.tftest.hcl` follow (12 → 11, two secret blocks for one).
   Plan and apply: 0 to add, 0 to change, 0 to destroy, 2 moved. After its merge, from main:
   ```bash
   git switch main && git pull
   terraform -chdir=infra/gcp plan -out=otlp-retire.tfplan   # Plan: 0 to add, 0 to change, 0 to destroy; the 2 "has moved to" lines
   terraform -chdir=infra/gcp apply otlp-retire.tfplan
   rm infra/gcp/otlp-retire.tfplan
   terraform -chdir=infra/gcp plan                           # No changes
   ```
   The two moves: `google_secret_manager_secret.this["otlp-token"]` → `.retired["otlp-token"]` and
   `google_secret_manager_secret_iam_binding.accessor["otlp-token"]` → `.retired["otlp-token"]`.
2. **PR 2:** both `retired` resources and the `moved` blocks go; `scripts/check_cloudrun.py`'s
   `ACCESSORS` loses `otlp-token`. Plan and apply: 0 to add, 0 to change, 2 to destroy (the
   container, every version with it, and its binding).

**Stop if** any serving revision reads `otlp-token`; PR 1's plan adds, changes or destroys anything, or
moves anything but those two; PR 2's
plan destroys anything but those two. Rolling back past this PR after PR 2 needs the secret back
(a new container and a version: step 5's `put`).

**11.7 Grafana Cloud, the rest.** What RYFT on GCP had there: nothing live (11a–j never ran). So:
1. HCP Terraform → `ryft-gcp` → Variables: delete `grafana_url`, `grafana_datasource_uid` and
   `grafana_auth` where listed. Until then each plan warns of an undeclared variable.
2. Grafana Cloud → the stack → Administration → Users and access → Service accounts and Cloud
   access policies: delete every token made for RYFT on GCP (`terraform-ryft-gcp`, an OTLP
   `metrics:write` token, an SM access token). Testing & synthetics → Synthetics → Checks: delete
   any `ryft-*` check. Alerting → Alert rules: the six groups last loaded from EKS (`ryft/ryft`,
   `ryft/ryft-pipeline`, `ryft/ryft-ops`, `ryft/ryft-admission`, `ryft/ryft-vault` and
   `ryft-admission/ryft-admission-intended`) see no series and nothing loads them any more: delete
   them by hand, or with the stack (3).
3. The stack itself, at grafana.com → My Account → the stack → **Delete**. Nothing sends to it since
   the EKS cluster and its collector went (D3). Deleting it takes its alert rules along.

**Stop if** the stack's usage (grafana.com → the stack → Usage) still shows metrics or logs coming
in: something still sends. Find it before you delete the stack.

**11.8 Once: the app channel by id** *(D237; after 11.6's first apply. 1 to 3 **before** the PR
"infra: the app alert channel by id" is merged, 4 to 7 after it)*. 11.1 to 11.3 ran here on
2026-11-18 with the app channel looked up by display name, and the lookup found the email channel:
each of the five policies lists `ryft-timkrebs` twice and no app.

The order matters. With the PR merged and `alert_app_channel` unset, the gate is off, and any plan
from main destroys the five policies. So the new variable goes in first: the code before the PR
doesn't declare it, and a plan there only warns of it and changes nothing. Merge the PR only once 3
is done. In this order:

1. **The device on one policy**: 11.1's 1, on **RYFT · Dead letters held**.
   **Stop if** the console doesn't offer the device (11.1's stop rule).
2. **Its id**: 11.1's 2. Dead letters held now lists the email channel's entry and one more, the
   app's; the other four still list the email's twice.
   **Stop if** there is no entry besides the email channel's, or more than one.
3. **The new variable**: 11.1's 3, key `alert_app_channel`, Sensitive off.
   **Stop if** the value isn't the whole `projects/…/notificationChannels/<number>`.

   **Now merge the PR** (its checks green). Nothing deploys; nothing in GCP changes until 6.
4. **The old variable goes**: `ryft-gcp` → **Variables** → Workspace variables → the row
   `alert_app_channel_name` → **⋯** → **Delete**. Nothing reads it any more; while it is listed,
   each plan warns of a value for an undeclared variable.
   **Stop if** the list doesn't show `alert_app_channel` afterwards (the wrong row went: add it again, 3).
5. **The plan**, from main:
   ```bash
   git switch main && git pull
   terraform -chdir=infra/gcp plan -out=app-channel.tfplan
   ```
   ```text
   # Step 11.8's plan: 0 to add, 5 to change, 0 to destroy.
   #   read: data.google_monitoring_notification_channel.email[0] (ryft-timkrebs)
   #   ~ google_monitoring_alert_policy.uptime[0]                RYFT · Uptime check failing
   #   ~ google_monitoring_alert_policy.promql["http-5xx"]       RYFT · 5xx over 2 % (api, ingest)
   #   ~ google_monitoring_alert_policy.promql["tick-missing"]   RYFT · Tick missing
   #   ~ google_monitoring_alert_policy.promql["push-backlog"]   RYFT · Event backlog over 15 minutes
   #   ~ google_monitoring_alert_policy.promql["dead-letters"]   RYFT · Dead letters held             = 5 to change
   #     each: notification_channels [the email's, the email's] -> [the email's, <the app channel's id>]
   #     (a "-" line with the email channel's id, a "+" line with the app's)
   # 4 to change if the console saved Dead letters held's list as exactly [the email's, the app's], in
   # that order: it then matches the code and isn't in the plan. Under the stop line (public_invokers =
   # false) there is no Tick missing: 4, or 3.
   ```
   The channels are an ordered list, the email's first (`alerts.tf`), so a policy whose two entries
   are the same, or in the other order, is a change. Dead letters held may show more lines: what the
   console wrote when you saved goes back to the code's values. No change to the uptime checks, the
   dashboard, the log-based metrics, the secrets (as 11.6 left them), the invokers, Pub/Sub, the log
   bucket and sink, the zone, WIF or the deployer; no change to the outputs.
   **Stop if** anything is added or destroyed (a policy replaced, `-/+`, gets a new id and loses its
   incidents); any other resource changes; one of the other four policies changes anything but
   `notification_channels`; the plan shows "has moved to" lines (11.6's first apply hasn't run: do
   it first, then plan again); it fails with `alert_app_channel is the email channel ryft-timkrebs`
   (2 took the email's entry: the other one is the app's) or with the variable's validation (3); it
   warns that `alert_app_channel_name` is undeclared (4 didn't save; the `grafana_*` warnings are
   expected until 11.7); or a 403 on `monitoring.*` (11.2's four roles).
6. **The apply**:
   ```bash
   terraform -chdir=infra/gcp apply app-channel.tfplan
   rm infra/gcp/app-channel.tfplan
   terraform -chdir=infra/gcp plan                     # No changes
   gcloud monitoring policies list --project=ryftlab-prod --format='json(displayName,notificationChannels)'
   ```
   Each of the five lists two entries: the email channel's, then the app's.
   **Stop if** the second plan isn't "No changes", or a policy lists anything else.
7. **11.4's test alert again, on both channels this time**: the email to `ryft-timkrebs` and a push
   on the Google Cloud app, then the purge and both closing notices.
   **Stop if** only the email arrives (the id isn't the device's: read it again, 2), or 11.4's stop
   rule.

A wrong id is fixed the same way: the variable's right value in HCP, then 5 and 6 (again 0 to add,
5 to change, 0 to destroy, each policy's second entry; 6 to change once 14a.9 is applied). Unsetting
the variable is no way back: it turns the gate off and destroys the five policies (six after
14a.9). Neither is reverting the PR after 4: the old
code's gate reads `alert_app_channel_name`, so add that variable back first (11.1's old value), or
its plan destroys the five as well.

### 12–14. The retirement, done by hand on 2026-11-19 (D246)

The Terraform route that stood here (D227: Route 53, the Vault keys, the bucket and the budget
destroyed from the old org's states, then the four `ryft-prod-euc1-*` workspaces safe-deleted after a
last check of the data key) can't run any more: the old HCP org `tim-krebs-org` is deleted, with
every state in it. D1 (#222) is merged; D2 (#223) is closed as obsolete. What was left of RYFT in AWS
account `173003892479` you deleted by hand on 2026-11-19, by ID, after a read-only inventory of
`eu-central-1` and the global services:

| What | ID | Now |
| --- | --- | --- |
| The Route 53 zone `ryftlab.de` | `Z0847310CSDZ20OKMOUQ`, 12 record sets | deleted (Cloud DNS serves the domain since step 6) |
| The Vault snapshot bucket | `ryft-prod-euc1-vault-snapshots-173003892479` | deleted (it was empty) |
| The AWS budget | `ryft-prod-euc1-monthly` | deleted |
| The KMS key vault-unseal | `2960364e…` | its policy's `NoDeletionOrDisable` removed, its alias deleted; PendingDeletion until 2026-11-26 |
| The KMS key vault-snapshots | `90b5cce6…` | the same; PendingDeletion until 2026-11-26 |
| The EKS cluster's KMS key | `fb345db3…` | PendingDeletion already, until 2026-12-14 |

A re-check found no RYFT resource left: no EKS cluster, VPC, NAT gateway, Elastic IP, instance, log
group, IAM role or policy, OIDC provider, SES identity or ECR repository. The tag index still lists two
Pod Identity associations; their clusters don't exist.

**The data key.** Its copy in the old state went with the org, so the last comparison against that
state (the old 14.1) can't run. Two copies remain: Secret Manager's `data-key` at the version
`deploy/run/api.yaml` pins (step 5 checked it against step 0's fingerprint), and the 1Password item
"RYFT data key" from step 0. Keep both.

### 14.3. GitHub: the AWS and GHCR secrets, the old promote App's key

The one step left, after D3 is merged. The workflows on main read the variables `GCP_DEPLOY`,
`DEPLOY_HOLD_SERVICES`, `SITE_DEPLOY`, `TESTFLIGHT_URL`, `BETA_OPEN` and `SUPPORT_EMAIL`, and the secrets
`SUPABASE_ANON_KEY`, `SMOKE_EMAIL` and `SMOKE_PASSWORD` (in `deploy`; D286 retired these three: the smoke
authenticates with a Google token of `ryft-smoke` and holds no secret, **Deploy, roll back, rotate → The smoke
authentication**). These names go:
- the secret `RYFT_DEPLOY_APP_KEY`, the old promote App's key (no job has read it since C1, #194);
- the variable `RYFT_DEPLOY_APP_CLIENT_ID`, that App's client ID;
- every secret named `AWS_*` or `GHCR_*`. No workflow on main has ever read one by name.

The paste lists everything first, in the repository and in `deploy`. It then deletes only these
names, each one only if no workflow on main names it, and lists again. (It used to end by checking
that `deploy` still held the smoke user's three secrets; D286 retired them, so the check is gone.) It
runs from the repository's root, on a clean, current main with D3 merged.

```bash
# 14.3, GitHub: the listed secrets and variables, in the repository and in the environment deploy.
R=timkrebs/ryft-platform
if [ -z "$(git status --porcelain --untracked-files=no)" ] && [ "$(git rev-parse --abbrev-ref HEAD)" = main ] \
  && git pull -q --ff-only && [ -z "$(git ls-files infra/aws infra/vault deploy/k8s)" ] \
  && gh auth status >/dev/null 2>&1; then
  unused() { ! git grep -q -w -e "$1" -- .github/workflows; }
  echo "== before"; gh secret list -R "$R"; gh secret list --env deploy -R "$R"
  gh variable list -R "$R"; gh variable list --env deploy -R "$R"
  for n in $(gh secret list -R "$R" --json name --jq '.[].name' | grep -E '^(AWS_|GHCR_)|^RYFT_DEPLOY_APP_KEY$'); do
    if unused "$n"; then gh secret delete "$n" -R "$R" && echo "deleted secret $n"; else echo "kept secret $n: a workflow reads it"; fi
  done
  for n in $(gh secret list --env deploy -R "$R" --json name --jq '.[].name' | grep -E '^(AWS_|GHCR_)|^RYFT_DEPLOY_APP_KEY$'); do
    if unused "$n"; then gh secret delete "$n" --env deploy -R "$R" && echo "deleted secret $n (deploy)"; else echo "kept secret $n (deploy): a workflow reads it"; fi
  done
  for n in $(gh variable list -R "$R" --json name --jq '.[].name' | grep -x RYFT_DEPLOY_APP_CLIENT_ID); do
    if unused "$n"; then gh variable delete "$n" -R "$R" && echo "deleted variable $n"; else echo "kept variable $n: a workflow reads it"; fi
  done
  for n in $(gh variable list --env deploy -R "$R" --json name --jq '.[].name' | grep -x RYFT_DEPLOY_APP_CLIENT_ID); do
    if unused "$n"; then gh variable delete "$n" --env deploy -R "$R" && echo "deleted variable $n (deploy)"; else echo "kept variable $n (deploy): a workflow reads it"; fi
  done
  echo "== after"; gh secret list -R "$R"; gh secret list --env deploy -R "$R"
  gh variable list -R "$R"; gh variable list --env deploy -R "$R"
else
  echo "STOP: not a clean, current main with D3 merged, or gh isn't signed in."
fi
```

**Worked:** the "after" lists show no `AWS_*`, `GHCR_*`, `RYFT_DEPLOY_APP_KEY` or `RYFT_DEPLOY_APP_CLIENT_ID`,
and no STOP line printed. A "kept … a workflow reads it" line means a workflow on main still names it: send
the output. Then delete the old promote App itself: GitHub → Settings → Developer settings → GitHub Apps →
the App → Advanced → Delete GitHub App. Nothing reads its key or its client ID any more.

### 14a. Before testers: auth mail, the restore drill, feedback

Three things to do before step 15 (D239). 14a.1 to 14a.8 change no Terraform, no service and no site.
They can run now, in any order. 14a.9, the sixth alert condition for feedback and admin access (D244),
is a plan and an apply after its PR's merge and deploy. Testers who sign up by email need 14a.1 to 14a.4
first. *Confirm email* is on (SUPABASE.md), and until then nobody outside the Supabase team gets the
confirmation mail. Sign in with Apple sends no mail.

The external sources were read through search results only, on 2026-11-18. WebFetch was refused in that
session, so each claim below names its page and is marked *(search)*.

**The risk.** The app uses email sign-up and password reset. Supabase's custom SMTP takes a host, a
port, a user name and a password, and documents no OAuth (XOAUTH2) option
([Supabase: Send emails with custom SMTP](https://supabase.com/docs/guides/auth/auth-smtp), as of
2026-11-18, *(search)*). Exchange Online is retiring exactly that sign-in, a password for SMTP AUTH client
submission to `smtp.office365.com:587`.

- **Certain:**
  - The Exchange Team blog post
    ["Updated Exchange Online SMTP AUTH Basic Authentication Deprecation Timeline"](https://techcommunity.microsoft.com/blog/exchange/updated-exchange-online-smtp-auth-basic-authentication-deprecation-timeline/4489835)
    is dated 2026-01-27 (version 3.0, 2026-01-29) *(search)*. It says Basic auth for SMTP AUTH is unchanged
    until December 2026. At the end of December 2026 it is disabled by default for existing tenants, and
    administrators can still enable it. Tenants created after December 2026 don't get it. Microsoft
    announces the final removal date in the second half of 2027.
  - The plan before it is on hold: a share of submissions rejected from 2026-03-01, all of them by
    2026-04-30. That was Message Center MC786329's earlier version; its update of 2026-01-27 carries
    the timeline above instead (mirror:
    [mc.merill.net/message/MC786329](https://mc.merill.net/message/MC786329), *(search)*). The first
    announcement was
    [Exchange Online to retire Basic auth for Client Submission (SMTP AUTH)](https://techcommunity.microsoft.com/blog/exchange/exchange-online-to-retire-basic-auth-for-client-submission-smtp-auth/4114750)
    in 2024-04 *(search)*.
  - Only Basic auth goes, meaning a user name and a password for client submission. OAuth (XOAUTH2)
    submission stays: the blog names OAuth as the supported method.
  - Two switches decide today. One is the tenant's `SmtpClientAuthenticationDisabled`
    (`Get-TransportConfig`). The other is the mailbox's (`Set-CASMailbox`), and the mailbox's wins. Security
    defaults block SMTP AUTH whatever both say. So does an authentication policy that blocks Basic auth
    ([Learn: Enable or disable SMTP AUTH](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission),
    as of 2026-11-18, *(search)*).
  - High Volume Email doesn't help. It delivers to recipients inside the tenant only
    ([Learn: Manage High Volume Email](https://learn.microsoft.com/en-us/exchange/mail-flow-best-practices/high-volume-mails-m365),
    as of 2026-11-18, *(search)*). Its external sending ended in June 2025
    ([Exchange Team blog on HVE](https://techcommunity.microsoft.com/blog/exchange/high-volume-email-continued-support-for-basic-authentication--other-important-up/4411197),
    post date not read, *(search)*). Testers are external.
  - The tenant is an existing one (live since 2026-11-14, D214), so the rule for new tenants doesn't apply.
- **Not certain:**
  - Whether the default at the end of December 2026 also turns off a mailbox you enabled explicitly, and
    which switch turns it back on. The search excerpts don't say.
  - The final removal date. It isn't announced. After it this route stops for good, because Supabase's
    SMTP has no OAuth.
  - Whether a GoDaddy tenant lets you use the Microsoft 365 admin center or Exchange Online PowerShell
    for this. GoDaddy documents its own switch.
- **Verdict:** the route works for the start of the beta, and it has an end date. Test again in the
  first week of January 2027 (14a.5). Have the fallback (14a.6) ready before the second half of 2027.

**14a.1 The sender mailbox.** Use a dedicated user, `no-reply@ryftlab.de`, with its own licence: GoDaddy →
Email & Office Dashboard → add a user. GoDaddy's plan and price are not checked here. Mail for the domain
already runs there (**Mail for ryftlab.de** below; the zone's records are `infra/gcp/dns.tf`).
- **Not a shared mailbox.** SMTP AUTH signs in as the mailbox's account, with its password
  ([Learn: set up a device or application to send email](https://learn.microsoft.com/en-us/exchange/mail-flow-best-practices/how-to-set-up-a-multifunction-device-or-application-to-send-email-using-microsoft-365-or-office-365),
  as of 2026-11-18, *(search)*). A shared mailbox has no sign-in of its own: people reach it through
  their own accounts (no Microsoft page on this was read here). Community answers say that a password and
  a sign-in for it then need a licence anyway (they aren't Microsoft's docs).
- **Not `support@ryftlab.de`.** Its password would sit in Supabase's settings, and that mailbox holds every
  tester's mail.
- **The account:** no admin role, no forwarding, no other use. Its password comes from 1Password's
  generator (item "RYFT no-reply SMTP") and goes nowhere but into Supabase (14a.3).
- **MFA.** Basic SMTP AUTH can't answer a second factor, and security defaults block it for the whole
  tenant. When you enable SMTP authentication, GoDaddy's switch (14a.2) turns security defaults off for
  the whole organisation
  ([GoDaddy: Enable SMTP Authentication](https://www.godaddy.com/help/enable-smtp-authentication-40981),
  as of 2026-11-18, *(search)*). After that, `support@` and your admin account keep a second factor
  only through per-user MFA. Turn it on for each of them before 14a.2. Your tenant may offer it in
  GoDaddy's dashboard or in Entra → Per-user MFA; which one wasn't checked.

**Stop if** you can't keep a second factor on every other account of the tenant once security defaults
are off. Then use the fallback (14a.6): an EU sender needs nothing from the tenant.

**14a.2 Authenticated SMTP, for that mailbox only.** Use one of these three, whichever your tenant gives
you:
1. GoDaddy, the tenant's own path ([GoDaddy](https://www.godaddy.com/help/enable-smtp-authentication-40981),
   *(search)*): Email & Office Dashboard → **Manage** next to `no-reply@ryftlab.de` → Account information →
   **Advanced Settings** → **SMTP Authentication** on → **Continue**.
2. The Microsoft 365 admin center ([Learn](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission),
   *(search)*): Users → Active users → `no-reply@ryftlab.de` → **Mail** → **Manage email apps** →
   **Authenticated SMTP** ticked → **Save changes**.
3. Exchange Online PowerShell (the same page):

   ```powershell
   Connect-ExchangeOnline
   Get-TransportConfig | Format-List SmtpClientAuthenticationDisabled                          # the tenant's default: leave it
   Set-CASMailbox -Identity no-reply@ryftlab.de -SmtpClientAuthenticationDisabled $false
   Get-CASMailbox -Identity no-reply@ryftlab.de | Format-List SmtpClientAuthenticationDisabled   # False
   ```

The mailbox's setting wins over the tenant's. The tenant can stay at `True`, and then only this mailbox
submits by SMTP. Leave `support@` alone.

Paths 2 and 3 leave security defaults as they are, and while they are on, SMTP AUTH fails whatever
the mailbox says (`535 5.7.139`). After 14a.1's per-user MFA on every other account, turn them off:
Microsoft Entra admin center → Identity → Overview → **Properties** → **Manage security defaults** →
**Disabled** (Learn, the same page, *(search)*). Path 1 does this for you.

**Stop if** the switch is missing or greyed out (the tenant blocks it), or 14a.1's stop applies.

**14a.3 Supabase's SMTP settings.** In the production project's dashboard:
1. Authentication → URL Configuration. The Site URL is `https://ryftlab.de`. The Redirect URLs are
   `ryft://auth/callback` and nothing on another domain (step 7, SUPABASE.md, D213). Leave them as they are.
2. Authentication → Emails → **SMTP Settings** → enable custom SMTP:

   | Field | Value |
   | --- | --- |
   | Sender email | `no-reply@ryftlab.de`. The account that signs in appears as the sender (the Learn page in the port's row); another address fails without Send As |
   | Sender name | `RYFT` (SUPABASE.md) |
   | Host | `smtp.office365.com` |
   | Port | `587`, STARTTLS (Microsoft's recommended port, [Learn](https://learn.microsoft.com/en-us/exchange/mail-flow-best-practices/how-to-set-up-a-multifunction-device-or-application-to-send-email-using-microsoft-365-or-office-365), *(search)*) |
   | Username | `no-reply@ryftlab.de` |
   | Password | pasted from the 1Password item; never into a file, a chat or a command |

   Leave the minimum interval as Supabase sets it. **Save**.
3. Authentication → Rate Limits → the rate limit for emails: **30 an hour**. That is Supabase's default once
   custom SMTP is on ([auth-smtp](https://supabase.com/docs/guides/auth/auth-smtp),
   [Rate limits](https://supabase.com/docs/guides/auth/rate-limits), as of 2026-11-18, *(search)*). Keep it.
   5 to 10 testers need a few mails a day, and 30 caps abuse. Exchange's own limits per mailbox are 30
   messages a minute and 10,000 recipients a day
   ([Learn: Exchange Online limits](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-limits),
   as of 2026-11-18, *(search)*).
4. Authentication → Emails → the templates (*Confirm signup*, *Reset password*, *Change email address*,
   *Magic link*) stay as SUPABASE.md words them. The SMTP settings only change how the mail leaves. The
   templates' links, the Site URL and the redirect URLs are separate settings, and this step doesn't touch
   them. A link still goes to `https://<ref>.supabase.co/auth/v1/verify…` and comes back into the app
   through `ryft://auth/callback`.

**Stop if** Supabase refuses to save.

**14a.4 The test: a password reset to an address outside the team.** Supabase's built-in mailer delivers
only to the organisation's team (Supabase → Organization → Team;
[auth-smtp](https://supabase.com/docs/guides/auth/auth-smtp), *(search)*). So the test address must not be
on that team. Use a second address of yours that isn't, written here as `<the test address>`.
1. In the app (the TestFlight build), sign up with `<the test address>`. The confirmation mail arrives.
   Open its link on the iPhone. That proves *Confirm signup* too.
2. In the app: Sign in → Forgot password → `<the test address>`.
3. Within five minutes the mail is in that inbox, not in spam, from `RYFT <no-reply@ryftlab.de>`.
   Don't long-press the link: iOS's preview opens it and spends the one-time token, and the tap then
   fails as "link expired". Read the URL in the mail's source instead (4's original view), and never
   copy it: it is a live token. It must start with `https://<ref>.supabase.co/auth/v1/verify?` and carry
   `redirect_to=ryft://auth/callback`. Then tap it once: the app opens on Set new password. Set one.
4. Open the mail's original (its headers). They show `SPF: PASS`, `DKIM: PASS` with `d=ryftlab.de`, and
   `DMARC: PASS`. If DKIM fails, check the signing selector against the CNAMEs in
   **Mail for ryftlab.de**.
5. Sign in to Outlook on the web as `no-reply@` and open **Sent Items**. It holds a copy: Exchange keeps
   every SMTP AUTH submission there
   ([Learn: SMTP Authenticated Submission](https://learn.microsoft.com/en-us/troubleshoot/exchange/send-emails/smtp-submission-improvements),
   as of 2026-11-18, *(search)*). Each copy holds a tester's address and a one-time link. Delete it for
   good now: Shift+Delete, or empty Deleted Items and then **Recover items deleted from this folder** →
   purge. A plain delete keeps it in Recoverable Items, 14 days by default (the mailbox's
   `RetainDeletedItemsFor`, `Get-Mailbox no-reply@ryftlab.de | Format-List RetainDeletedItemsFor`). Then
   set a retention of 7 days on Sent Items, or empty it every week the same way. C2 must name this
   copy, and both windows.
6. Delete the test account in the app (Settings → delete the account), unless you keep it for tests.

**Stop if** the mail hasn't come after 15 minutes, or DMARC fails in 4. Supabase's Auth logs should show
the SMTP server's reply (not checked). `535 5.7.139` means SMTP AUTH is off for the tenant or the mailbox, or security defaults
are on. `550 5.7.30 Basic authentication is not supported for Client Submission` means Basic auth is off.
Both codes come from search results (*(search)*), not from a page read here. Don't retry in a loop: fix
the setting the reply names, then test once more. If it still fails with Basic auth off, use the fallback
(14a.6).

**14a.5 January 2027: the test again.** Microsoft's default changes at the end of December 2026 (above).
In the first week of January 2027, run 14a.4's steps 2 to 4 again.

**Stop if** it fails with `5.7.30` or `5.7.139`. Enable the mailbox again with 14a.2's switch, where
Microsoft still lets admins do that, and test once. If Microsoft no longer offers it, use the fallback.

**14a.6 The fallback: an EU sender** (nothing is built here). These three EU providers have a free tier
that covers a beta. Each sends through its own SMTP host and credentials, which its console shows (not
checked here). In Supabase only 14a.3's host, port, user name and password change. The sender, the rate
limit, the templates and the URLs stay.

| Provider | Free tier | DNS records it asks for |
| --- | --- | --- |
| Brevo (France) | 300 emails a day ([brevo.com/facts](https://www.brevo.com/facts/), as of 2026-11-18, *(search)*; the pricing page itself not read) | an apex TXT `brevo-code:…`; two DKIM CNAMEs, `brevo1._domainkey` and `brevo2._domainkey`, to targets under `dkim.brevo.com` (the account shows them); a DMARC record (ours is one: don't add a second). Guides disagree on whether Brevo needs an SPF include for this ([Brevo help](https://help.brevo.com/hc/en-us/articles/12163873383186), *(search)*): DMARC passes through the aligned DKIM either way |
| Mailjet (France, part of Sinch) | 6,000 emails a month, at most 200 a day ([mailjet.com/pricing](https://www.mailjet.com/pricing/), as of 2026-11-18, *(search)*) | `include:spf.mailjet.com` in the SPF; a DKIM TXT at `mailjet._domainkey` (Mailjet's pages also show it as a CNAME: use what the account shows); DMARC through DKIM, because SPF aligns only with a custom return path ([Mailjet: SPF and DKIM](https://documentation.mailjet.com/hc/en-us/articles/360049641733-Authenticating-Domains-with-SPF-and-DKIM-A-Complete-Guide), *(search)*) |
| Scaleway Transactional Email (France) | 300 emails a month per organisation, counted per recipient, then €0.25 per 1,000 ([scaleway.com pricing](https://www.scaleway.com/en/pricing/managed-services/), as of 2026-11-18, *(search)*) | an SPF include: the guide shows `include:_spf.tem.scaleway.com`, another page `_spf.scw-tem.cloud`, so use what the console shows; a DKIM TXT under `_domainkey` with the console's name; an MX only for a domain without one (ours is Microsoft's: keep it); DMARC: ours ([Scaleway: authenticate your domain](https://www.scaleway.com/en/docs/transactional-email/how-to/authenticate-domain/), *(search)*) |

Each provider's DPA, subprocessors and log retention are not read here, and neither is whether its free
tier brands the mail.

The zone's records are code in `infra/gcp/dns.tf`. The apex TXT set is `local.apex_txt`: the SPF is one
string of `local.m365_apex_txt` in it, and a provider's verification string (`brevo-code:…`) joins
`local.apex_txt`, not the Microsoft list. The SPF: `v=spf1 include:secureserver.net -all`, plus the provider's include, never a second
SPF. DKIM CNAMEs go into `local.mail_cnames`. A DKIM TXT needs a new `google_dns_record_set` there. DMARC is
`local.dmarc`. `infra/gcp/tests/dns.tftest.hcl` pins those values, so the PR changes it too. SPF allows at
most 10 DNS lookups, and how many `secureserver.net` uses wasn't checked: check it before that PR. The PR is
code, and the apply is yours (`terraform -chdir=infra/gcp plan`, then `apply`).

**The privacy text must name the one chosen.** The text in force (2026-10-26) names Supabase "(database and
sign-in)". For email it names Google Workspace, for `support@`. It names no Microsoft, and no one who sends
the sign-in mails. Whichever route you take, C2 must add three things:
- who sends the sign-up, reset and email-change mails, and what passes: the address, the link and the
  time;
- on this route, Microsoft (Exchange Online, the tenant through GoDaddy) and the Sent Items copy with its
  retention; on the fallback, the provider, where it is, its contract and its log retention;
- Microsoft instead of Google Workspace for `support@` (D214 says so already).

**Stop if** the provider's console asks for a record not in the table above. Then read its page first; the
PR names every record it adds.

**14a.7 The restore drill: Supabase Pro's daily backups, without touching production.** What Supabase
offers today ([Database Backups](https://supabase.com/docs/guides/platform/backups),
[Restore to a new project](https://supabase.com/docs/guides/platform/clone-project),
[Restore Dashboard backup](https://supabase.com/docs/guides/platform/migrating-within-supabase/dashboard-restore),
[Database backups](https://supabase.com/features/database-backups), all as of 2026-11-18, *(search)*):
- Pro keeps the last 7 daily backups. Logical backups are for databases up to 15 GB, physical ones for
  bigger databases and for PITR. Every project on Postgres 15.8.1.079 or newer uses physical backups.
- **Restore to a new project** (Database → Backups → the tab **Restore to a New Project**) needs a paid
  plan with physical backups. The copy gets the source's compute size, disk, SSL enforcement and network
  restrictions. It stays in the source's region. It is a database-only copy: Auth's settings, the keys
  and SMTP don't come along. A cost overview shows before you start.
- **A download** shows in the dashboard only for older projects on logical backups. Physical backups
  can't be downloaded. The CLI route (`supabase db dump`) reads production itself.

**The route: restore to a new project.** The copy stays in Frankfurt with the same processor, Supabase, so
no new place holds Art. 9 data. A download would put the testers' heart rate and sleep on the laptop,
outside Supabase's controls. For a physical backup it isn't offered at all.

**The cost.** Compute is billed by the hour, and a started hour counts as a full one. Micro is $0.01344
an hour (about $10 a month); Small is $0.0206 an hour
([Manage Compute usage](https://supabase.com/docs/guides/platform/manage-your-usage/compute), as of
2026-11-18, *(search)*). Pro includes $10 of compute credits a month, which cover one Micro project.
Production uses them, so you pay for the copy's hours. A two-hour drill on Micro costs about $0.03. Left
running for a month, the copy costs about $10. Disk: a database this small stays inside a project's
included disk (8 GB per project,
[Manage Disk size usage](https://supabase.com/docs/guides/platform/manage-your-usage/disk-size),
*(search)*; not checked for a copy). If production's disk was grown, the copy mirrors it, and the overview
shows the cost.

1. **Before.** In production, open Database → Extensions: `pg_cron` and `pg_net` are off. A physical copy
   starts their jobs at once (Restore to a new project, above). No migration uses either. Then Database →
   Backups: note the newest backup's time, and whether a Download button shows (logical) or not (physical).
   And Project Settings → **Compute and Disk**: note production's compute size, which the copy gets. The
   repository doesn't record it; the cost above assumes Micro, and Small is about half as much again.

   **Stop if** `pg_cron` or `pg_net` is on: the copy would run their jobs too. First find out who turned it
   on.
2. **The restore.** Database → Backups → **Restore to a New Project** → the newest backup. Read the
   overview: the region is Central EU (Frankfurt), and the compute size is production's. Then **Restore**.
   Note the time, wait until the new project is healthy, and note how long it took.

   **Stop if** the tab is missing (no physical backups), the region isn't Frankfurt, or the size is bigger
   than production's. A download instead is your decision (D239), not a step on the way.
3. **Lock the copy.** In the copy, turn the Data API off (Project Settings → Data API, as SUPABASE.md step 4
   says). Migration 0007's revokes hold anyway. Set up no SMTP, keys, users or service. Connect nothing to it:
   no app, no compose stack, no `psql` from the laptop. So this drill replaces **Backups → Restore
   drill, monthly** for RYFT on GCP, its smoke against the copy included.

   **Stop if** the Data API won't turn off. Delete the copy (5) and ask Supabase why.
4. **The check, counts only.** Run the same query in the copy's SQL editor, then in production's. It only
   reads. It returns one row of numbers: no row content, no id. Copy nothing out of either page: no CSV,
   no export, no screenshot into a chat.

   ```sql
   SELECT
     (SELECT max(version) FROM schema_migrations)               AS schema_version,
     (SELECT count(*) FROM schema_migrations)                   AS migrations,
     (SELECT count(*) FROM pg_roles
       WHERE rolname IN ('ryft_api', 'ryft_ingest', 'ryft_scoring', 'ryft_notify')) AS service_roles,
     (SELECT count(*) FROM auth.users)                          AS auth_users,
     (SELECT count(*) FROM users)                               AS users,
     (SELECT count(*) FROM deleted_users)                       AS tombstones,
     (SELECT count(*) FROM consents WHERE revoked_at IS NULL)   AS consents,
     (SELECT count(*) FROM devices)                             AS devices,
     (SELECT count(*) FROM samples)                             AS samples,
     (SELECT count(*) FROM sleep_segments)                      AS sleep_segments,
     (SELECT count(*) FROM workouts)                            AS workouts,
     (SELECT count(*) FROM daily_scores)                        AS daily_scores,
     (SELECT count(*) FROM journal_entries)                     AS journal_entries,
     (SELECT count(*) FROM feedback)                            AS feedback,
     (SELECT count(*) FROM outbox WHERE published_at IS NULL)   AS outbox_pending;
   ```

   It passes when, comparing the copy with production:
   - Use the last successful production migrate as the baseline when no migrate job overlapped the backup
     window. Production's `schema_version` equals the highest number in `backend/internal/db/migrations`
     from that checkout (0115 on 2026-12-16). Find it with
     `ls backend/internal/db/migrations/[0-9][0-9][0-9][0-9]_*.sql | sort | tail -n 1`.
     The copy must match the highest migration applied when the backup was taken. If a deploy ran
     migrate after the backup, use the deploy history to find the version at backup time. Compare
     `migrations` with the number of migration files at the corresponding commit. The numbering has gaps.
     Migrations commit one by one (`backend/internal/db`), so if a migrate job ran during the backup
     window, compare the copy's `schema_migrations` rows with production's and reconcile any migrations
     that committed after the backup.
   - `service_roles` is 4 on both.
   - `tombstones` in the copy is at most production's. Tombstones are never deleted.
   - `users` in the copy is at most production's `users` plus production's `tombstones` minus the copy's
     `tombstones`; the same for `auth_users`. Sign-ups after the backup make production bigger; deletions
     make it smaller by exactly the new tombstones.
   - `samples`, `sleep_segments`, `workouts` and `daily_scores` are not 0 in the copy where production's
     aren't. Each is within about a day's growth of production's. An account deletion or a HealthKit
     deletion can make production's smaller.
   - `outbox_pending` is small on both: the outbox drains within minutes (**Dead letters and the outbox**).

   **Stop if** the query fails in the copy (a missing table: the backup lacks it), a data table is 0
   in the copy but not in production, or a rule above fails. Keep the copy only as long as finding
   the cause takes, then step 5.
5. **Tear it down.** In the copy: Project Settings → General → **Delete project**, then type its name. The
   organisation's project list shows production only. The next day, Billing → Usage shows the copy's
   hours (cents). Note in a status fragment (`docs/status/`) the date, the backup's time, how long the restore took, and pass or
   stop. Don't note the counts: they are the beta's size.

   **Stop if** the delete fails, or the copy is still listed an hour later. Contact Supabase support the
   same day: the copy holds production's health data and bills by the hour.

Run 14a.7 again every month. For RYFT on GCP it replaces **Backups → Restore drill, monthly**, whose
compose stack and `make smoke-supabase` against the copy step 3 forbids.

**14a.8 Where `POST /v1/feedback` lands, and how you hear of it.**
- The report goes into the table `feedback` (migration 0021, `store.AddFeedback`, at most 10 a day per
  account). The api logs one line, `feedback received`. It carries `feedback_id`, `category` (bug, idea,
  data, other) and `request_ids` (a count), plus what every line has (`time`, `severity`, `message`,
  `service`) and what logx adds from the request (`request_id`, `client_request_id` when the app sent
  one, `user_id`, `route`, and the trace, `logging.googleapis.com/trace`). It never
  carries the message, the diagnostics or the device fields (**Data protection (logs)**; `writeLogKeys` in
  `backend/cmd/api/logs_test.go` pins it). The line stays in `ryft-logs` for 14 days.
- **How you hear of it: the sixth alert condition** (built, D244, your decision of 2026-11-19; applied
  and tested in 14a.9). On EKS, Grafana's NewFeedback alert on `ryft_feedback_received_total` told you
  (D83); D236 dropped it, because nothing reads the app's metrics on Cloud Run.
  - A third log-based counter, `ryft_notices` (`infra/gcp/monitoring.tf`), counts this line on api's
    stdout, and two admin lines with it (14a.9). Its one label is `kind`, the line's message, a closed set
    (of three then; seven since D257 added the connection notices, **Direct connections**). No id becomes
    a label, and no category either.
  - The policy **RYFT · Notices: feedback, admin access, connections** (named RYFT · Feedback and admin
    access until D257 added the connection notices; `alerts.tf`, warning, email only since D281) fires on any
    such line in the last 5 minutes, one incident per kind, and notifies the opening only. It closes by
    itself about 5 minutes after the last line, so the next feedback opens a new incident and notifies
    again. Its email names the policy and the kind (`feedback received`), never the report, its
    category or the account.
  - The price (D244 → The price; Google's pricing page through search snippets, *(search)*): $0 until
    2027-09-01, then about $0.35–0.45 a month. D239's proposal's $1.50 was D236's reading A, which the
    page no longer shows.
  - No dashboard panel: one would change the dashboard (a free follow-up). Its logs panel shows ERROR
    lines only, and this line is INFO.
  - Rejected (D244): a log-match condition (its notification may carry the line's fields, the user id
    among them); a counter per line; PromQL over the sparse counter.
- **Where to look**, when it fires or at any time (the alert says only that one came):
  1. `/admin` → Feedback: the last 30 days, each with Resolve (**Beta → Admin sign-in**).
  2. The script, with the admin key from 1Password (item "RYFT ADMIN_API_KEY"), pasted at a hidden prompt:

     ```bash
     read -rs "?ADMIN_API_KEY: " ADMIN_API_KEY; echo; export ADMIN_API_KEY   # zsh: nothing on screen, in the history or on argv
     scripts/beta_report.sh feedback          # the last 7 days: id, when, account (8 characters), category, app, open, message
     scripts/beta_report.sh                   # one line per tester, "open fb" among the columns
     unset ADMIN_API_KEY
     ```
  3. Logs Explorer, `jsonPayload.message="feedback received"`: the count and the categories, no text.

**Stop if** a `feedback received` line in Logs Explorer shows a key that isn't listed above, such as a
message or an email. That is a bug in the api: report it. The counter reads only the line's message, but
the line itself is in `ryft-logs`.

**14a.9 The sixth condition: the plan, the apply, a test** *(D244)*. After the PR with `ryft_notices`
and the api's line `admin signed in` is merged, and `deploy.yml`'s run for that merge has shipped the api
with the line (without it the kind `admin signed in` never comes). What it counts, all on api's stdout:
`feedback received` (14a.8), `admin signed in` (once per operator session per instance: a token whose
TOTP is at most 10 minutes old, so a sign-in on `/admin` or its re-challenge after 12 hours), and `admin
auth rejected` but for `reason` `missing` (no bearer: crawlers) and `expired` (your own page with an old
token; it refreshes once). The key's own use and `admin second factor required` are not counted
(**Beta → Admin sign-in** → Alerts).

1. **The plan**, from main:

   ```bash
   git switch main && git pull
   gh run list --workflow=deploy.yml --branch=main --limit=1      # the merge's run: completed, success
   terraform -chdir=infra/gcp plan -out=notices.tfplan
   ```

   ```text
   # Step 14a.9's plan (alert_app_channel set): 2 to add, 0 to change, 0 to destroy.
   #   read: data.google_monitoring_notification_channel.email[0] (ryft-timkrebs)
   #   + google_logging_metric.notices               ryft_notices, the label kind                 = 1
   #   + google_monitoring_alert_policy.notices[0]   RYFT · Notices: feedback, admin access, connections (WARNING) = 1 (2) to add
   #   Changes to Outputs: monitoring (policies + "RYFT · Notices: feedback, admin access, connections", log_metrics + "ryft_notices")
   # With alert_app_channel unset (the gate off): 1 to add, the metric alone. Under the stop line: the same.
   ```

   Read in the plan: the metric's `filter` names `resource.labels.service_name="api"`, the stdout log,
   the three messages and `NOT jsonPayload.reason="missing" AND NOT jsonPayload.reason="expired"`; its
   `label_extractors` is `kind = "EXTRACT(jsonPayload.message)"`. The policy's `notification_channels`
   is the single existing email channel's name (D281). Its `condition_threshold` is
   `ALIGN_SUM` over `300s`, `REDUCE_SUM` by `metric.label.kind`, `COMPARISON_GT` 0, `duration` `60s`,
   `evaluation_missing_data` `EVALUATION_MISSING_DATA_INACTIVE`; `alert_strategy` is `auto_close`
   `1800s` and `notification_prompts` `["OPENED"]`. No change to the five policies, the uptime checks,
   the dashboard, the other log-based metrics, the log bucket and sink, the edge, DNS, the invokers, the
   secrets, Pub/Sub, WIF or the deployer.

   **Stop if** the counts aren't your gate's line above; anything changes or is destroyed; any other
   policy is in the plan; the plan fails on the email channel (11.2's stop rule); or a 403 on
   `logging.*` or `monitoring.*` (11.2's roles; `logging.configWriter` from step 2d).
2. **The apply**:

   ```bash
   terraform -chdir=infra/gcp apply notices.tfplan
   rm infra/gcp/notices.tfplan
   terraform -chdir=infra/gcp output monitoring        # 6 policies, the new one among them; ryft_notices among log_metrics
   terraform -chdir=infra/gcp plan                     # No changes
   ```

   If the metric is created but the policy fails with `Cannot find metric(s) that match type =
   "logging.googleapis.com/user/ryft_notices"` (Monitoring hadn't seen the new metric yet; likely, since
   the pinned provider doesn't retry that error, and not yet seen here): wait two minutes, plan again with `-out=notices.tfplan` (1 to add, the policy alone), and
   apply that.
   **Stop if** the second plan isn't "No changes" (a field the API rewrites: report the diff, it is this
   PR's bug), or the apply fails otherwise.
3. **The test, each kind once.** In a new zsh, from the repository's root. Note the time.

   **a.** If 14b.6 already posted feedback for this check, do not post again. Otherwise use 14b.6
   to post feedback from a throwaway account. Complete 14b.7 to sign in as an admin, check delivery
   and resolve the feedback, then let the account deletion finish. The `ryft-smoke` token gets
   `403 smoke_route` on `POST /v1/feedback`.

   ```bash
   # b. One wrong admin key (no secret: a made-up value):
   printf 'Authorization: Bearer %s\n' runbook-14a9-not-the-key | curl -sS -o /dev/null -w '%{http_code}\n' -H @- \
     https://api.ryftlab.de/v1/admin/flags              # 401, the line's reason not_a_token

   # The three lines (the time, the message, the reason; no id is printed):
   gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND (jsonPayload.message="feedback received" OR jsonPayload.message="admin signed in" OR jsonPayload.message="admin auth rejected")' \
     --project=ryftlab-prod --freshness=30m --limit=20 --format='value(timestamp,jsonPayload.message,jsonPayload.reason)'
   ```

   One line of each, the reject's reason `not_a_token`. Lines with reason `missing` or `expired` may be
   there too (crawlers, your page): they aren't counted.
4. **Expected:** per kind, within about 5 minutes of its line (the log-based metric's lag of a minute or
   two, the 60 s hold, the evaluation), one email to `ryft-timkrebs`. The three emails identify
   only the policy **RYFT · Notices: feedback, admin access, connections** and the kind. Monitoring →
   Alerting → Incidents lists three, one per kind. Each closes by itself about 5 minutes after its
   line and only the opening is notified. If the subject shows `${metric.label.kind}` as written or
   is empty, use the incident page to identify the kind and record the result in a status fragment (`docs/status/`).
5. **Record it:** in a status fragment (`docs/status/`) note the date and, per kind, the minutes
   from the line to the email.

**Stop if** a kind's email hasn't come 15 minutes after its line. Look in this order:
- **The log line** (3's `gcloud logging read`). No `admin signed in`: the serving api lacks it (the merge's
  `deploy.yml` run), or the code was entered more than 10 minutes before the page's first call (sign in
  again, in a new tab). No line of any kind: a `LOG_LEVEL` above `info` in `deploy/run`.
- **The metric** in Monitoring → Metrics explorer → `logging/user/ryft_notices`, by `kind`. A line but no
  point: the metric's filter doesn't match the line. Report it, with the line's keys (not their values).
- **The incident** in Monitoring → Alerting → **RYFT · Notices: feedback, admin access, connections**, the condition's chart.
  A point but no incident: report it.
- **The delivery.** If the incident opened and the email is missing, verify the email channel attachment and delivery.

### 14b. The beta launch: operations (RFT-235)

Run this checklist for gate G4 on 2027-01-07. Sentry shows the candidate's release and no open crash
from it. Alerts reach your phone. The restore drill is done. Beta wave 2 starts on 2026-12-29.
The public beta opens on 2027-01-12.

| Line | State | Evidence or step |
| --- | --- | --- |
| 1. Alerts to the phone | **owner** | 14b.1, after applying the beta alert policy (PR `infra/beta-alerts`). |
| 2. Scoring-lag budget | **owner** | The 300-second scoring backlog alert (PR `infra/beta-alerts`) is the alarm for the budget. Measure the last 7 days in 14b.2. |
| 3. Rate limits and `Retry-After` | **done** | Every backend `429` sets `Retry-After`. PR `ops/beta-hardening` names the feedback and recompute handler tests that assert it. Cloud Armor's `429` at 300 requests per 10 s per IP has no `Retry-After`. The app waits 1 s ([API → Errors](API.md#errors)). |
| 4. Backups and restore | **owner** | Supabase Pro keeps 7 daily backups. 14b.5, run and record the first restore drill. |
| 5. Cost ceilings and 80 % notices | **owner** | 14b.3, add service budgets and check the usage limits. |
| 6. Deploy smoke and rollback | **done** | Run 49812219435 on 2026-12-16 (#413) passed `deploy.yml`'s “The services, then make smoke-prod, and roll back when either fails”. The EXIT trap restores traffic with `update-traffic --to-revisions=<prev>=100`. After a rollback by hand, run the smoke in [Deploy, roll back, rotate](#deploy-roll-back-rotate). |
| 7. Sentry releases and test errors | **owner** | 14b.4, after PR `ops/beta-hardening` ships. The app lead checks the iOS candidate for G4. |
| 8. Account deletion and export | **owner** | 14b.6, use the throwaway-account script from PR `ops/beta-hardening`. |
| 9. Admin users, feedback and flags | **owner** | 14b.7, check the page and the notices email during the same account run. |

The API and ingest limits are 20 requests/s per IP with a burst of 50. The default per-user limit is
10 requests/s, with 2/s for sync and a per-user burst of 60. These limits live in memory per instance.
The API scales to 3 instances and ingest to 2. Feedback, recompute, imports and meal photos also have
database-backed limits.

**14b.1 The alerts reach the phone.** After the owner applies PR `infra/beta-alerts` using the plan
and apply in its PR body, open HCP Terraform → `ryft-lab` → `ryft-gcp` → **Variables**.
Under Workspace variables, check that `alert_app_channel` holds the phone's channel resource name
from 11.1. Check the deployed policies before triggering an incident.

```bash
gcloud alpha monitoring policies list --project=ryftlab-prod --format='table(displayName,notificationChannels.len())'
```

Each of the seven operational policies must list 2 channels, the email and the phone from 11.1.
**RYFT · Notices: feedback, admin access, connections** must list 1, the email. Confirm the
attachments in Monitoring → Alerting. Then follow step 11.4 to open and clear one controlled
dead-letter incident, including its checks before purging.

**Pass** when both the email and the Google Cloud app notification for that same incident arrive
and 11.4's cleanup passes. **Stop if** a channel is missing or points to the wrong device, or any of
11.4's stop rules applies. Check the channel against 11.1 before retrying.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

**14b.2 The scoring-lag budget.** Measure upload to score over the last 7 days. The
`ryft-logs` bucket keeps 14 days. Before the new field ships, join the `sync` and `scored day`
lines by request ID. The command prints only the sample size and aggregate times.

```bash
(
  set -o pipefail
  gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.request_id:* AND ((resource.labels.service_name="ingest" AND jsonPayload.message="sync") OR (resource.labels.service_name="scoring" AND jsonPayload.message="scored day"))' \
    --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=7d \
    --format='json(timestamp,resource.labels.service_name,jsonPayload.request_id)' --limit=100000 |
  jq -er '
    if length >= 100000 then error("log limit reached") else . end
    | map({id: .jsonPayload.request_id, service: .resource.labels.service_name,
           time: (.timestamp | sub("\\.[0-9]+Z$"; "Z") | fromdateiso8601)})
    | group_by(.id)
    | map(select(any(.[]; .service == "ingest") and any(.[]; .service == "scoring"))
          | ((map(select(.service == "scoring").time) | max)
           - (map(select(.service == "ingest").time) | min))
          | [0, .] | max)
    | sort as $lag | ($lag | length) as $n
    | if $n == 0 then error("no matched syncs")
      else "n=\($n) median=\(($lag[(($n - 1) / 2 | floor)] + $lag[($n / 2 | floor)]) / 2)s p95=\($lag[(($n * 0.95 | ceil) - 1)])s max=\($lag[-1])s"
      end'
)
```

The log join uses whole-second timestamp resolution. One sync can queue several days. The join
measures to its last logged scored day. Ingest logs `sync` after publishing, so a score can appear
first. The join counts those negative differences as zero. Syncs with no matching scored day are
absent from the sample. With about 10 accounts the sample is small.

Once PR `ops/beta-hardening` is deployed, use the `sync scored` line and its `sync_to_score_ms`
field. This measures each scored queue entry from queuing to completion. The first reading covers
only the part of the window since that deploy.

```bash
(
  set -o pipefail
  gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="scoring" AND jsonPayload.message="sync scored" AND jsonPayload.sync_to_score_ms:*' \
    --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=7d \
    --format='json(jsonPayload.sync_to_score_ms)' --limit=100000 |
  jq -er '
    if length >= 100000 then error("log limit reached") else . end
    | map(.jsonPayload.sync_to_score_ms / 1000)
    | sort as $lag | ($lag | length) as $n
    | if $n == 0 then error("no scoring-lag samples")
      else "n=\($n) median=\(($lag[(($n - 1) / 2 | floor)] + $lag[($n / 2 | floor)]) / 2)s p95=\($lag[(($n * 0.95 | ceil) - 1)])s max=\($lag[-1])s"
      end'
)
```

In Monitoring → Alerting → **Incidents**, filter by policy and check the same 7-day window,
including closed incidents. Before the #417 apply, use **RYFT · Event backlog over 15 minutes**.
After the apply, use **RYFT · Event backlog over 5 minutes (scoring) or 15 minutes (others)**.
If the window spans the apply, check both policy names for their part of the window.

**Pass** if the median is at most 30 s, the maximum is at most 120 s, and there was no incident
under the backlog policy in that window. The app's reads after 5, 15 and 45 s assume this budget.
**Stop if** a command fails, there is no sample, either limit is exceeded, or there was a backlog
incident. If a limit is exceeded or there was an incident, open a Platform ticket and record the
median, p95 and maximum if available. Keep the sample count and request IDs out of the fragment.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

**14b.3 Cost ceilings.** Set the budgets by hand. Terraform holds no billing rights (D226).
In Google Cloud Console → **Billing** → **Reports**, select `ryftlab-prod` and the last complete
calendar month. Group by **Service** and include all credits. Set each monthly budget to twice
that service's cost, with a minimum of 5 EUR. Round up to whole euros because the CLI's money
parser misreads fractional euros.

Sign in with `gcloud auth login` and look up the service names and resource names. The access token
goes through stdin, as in **Deploy, roll back, rotate → The site**. Match the names to the report,
including the Networking or Cloud Load Balancing entry that carries the load balancer cost.
The command follows `nextPageToken` until the catalog ends.
[Cloud Billing Catalog API](https://docs.cloud.google.com/billing/docs/reference/rest/v1/services/list).

```zsh
(
  set -o pipefail
  PAGE_TOKEN=''
  while true; do
    CATALOG=$(
      { printf 'Authorization: Bearer '; gcloud auth print-access-token; } |
        curl -fsS -H @- -H 'X-Goog-User-Project: ryftlab-prod' --get \
          --data-urlencode "pageToken=$PAGE_TOKEN" https://cloudbilling.googleapis.com/v1/services
    ) || exit 1
    jq -r '.services[] | select(.displayName |
      test("^(Cloud Run|Cloud Logging|Cloud Monitoring|(Cloud )?Pub/Sub|(Cloud )?Artifact Registry|(Cloud )?Secret Manager|Networking|Cloud Load Balancing|Cloud Scheduler)$"))
      | [.displayName, .name] | @tsv' <<< "$CATALOG" || exit 1
    PAGE_TOKEN=$(jq -r '.nextPageToken // empty' <<< "$CATALOG") || exit 1
    [[ -n "$PAGE_TOKEN" ]] || break
  done
)
```

In the same shell, get the billing account as in step 3.

```bash
BILLING_ACCOUNT=$(gcloud billing projects describe ryftlab-prod --format='value(billingAccountName)')
BILLING_ACCOUNT=${BILLING_ACCOUNT#billingAccounts/}
```

The owner runs this block once per service. Set the catalog display name, the catalog ID and the
whole-euro amount. If the block finds one budget, check and edit it as needed in **Billing → Budgets & alerts**.
If a create's result is unclear, rerun the whole block so the lookup runs again first.

```bash
(
  SERVICE='<catalog display name>'
  SERVICE_ID='<catalog service ID without services/>'
  AMOUNT='<monthly amount in whole euros, digits only>'
  BUDGET=$(gcloud billing budgets list --billing-account="$BILLING_ACCOUNT" \
    --filter="displayName=\"RYFT · $SERVICE\"" --format='value(name)') || exit 1
  if [[ "$BUDGET" == *$'\n'* ]]; then
    printf 'Stop: more than one budget for %s\n' "$SERVICE" >&2
    exit 1
  elif [[ -z "$BUDGET" ]]; then
    gcloud billing budgets create --billing-account="$BILLING_ACCOUNT" \
      --display-name="RYFT · $SERVICE" --calendar-period=month --budget-amount="${AMOUNT}EUR" \
      --filter-projects=projects/ryftlab-prod --filter-services="services/$SERVICE_ID" \
      --credit-types-treatment=include-all-credits \
      --threshold-rule=percent=0.8 --threshold-rule=percent=1.0 --format='value(displayName)'
  else
    printf 'Check the existing budget for %s\n' "$SERVICE"
  fi
)
```

Next add 80 % to the existing `RYFT 50 EUR` project budget. The lookup must match one budget.
Use `0.8`, the fraction the SDK sends to the API. The update help describes it as an integer,
so verify the rule after updating.

```bash
(
  BUDGET=$(gcloud billing budgets list --billing-account="$BILLING_ACCOUNT" \
    --filter='displayName="RYFT 50 EUR"' --format='value(name)') || exit 1
  if [[ -z "$BUDGET" || "$BUDGET" == *$'\n'* ]]; then
    printf '%s\n' 'Stop: expected one RYFT 50 EUR budget' >&2
    exit 1
  fi
  gcloud billing budgets update "$BUDGET" --add-threshold-rule=percent=0.8 --format='value(displayName)' &&
    gcloud billing budgets describe "$BUDGET" --format='yaml(thresholdRules)'
)
```

**Pass** when each service budget shows the right project, service and EUR amount, and actual-spend
notices at 80 % and 100 %. The project budget shows 10 %, 50 %, 80 %, 90 % and 100 %. These GCP
thresholds send notices. Check that the billing recipients are enabled.

Check the usage limits too.

- **Cloud Run.** The revision scaling ceilings in `deploy/run/*.yaml` are api 3, ingest 2, scoring 1
  and notify 1. They cap scaling. Billing continues while instances run.
- **Meal photos.** `MEAL_PHOTO_MONTHLY_CEILING_USD` in `deploy/run/config.env` is 150 USD per UTC
  month. The 80 % notice is already wired. The ceiling refuses new spend at 100 %.
- **Supabase.** Organization → **Billing** → **Cost Control**. Check **Spend Cap** is on for Pro.
  Covered usage stops at its quota. Compute and other excluded charges still accrue.
  [Supabase cost control](https://supabase.com/docs/guides/platform/cost-control).
- **Sentry.** Check the quotas and any pay-as-you-go budget in the subscription. Check
  **Settings → Spike Protection**. Sentry drops events blocked by spike protection or over quota
  once any pay-as-you-go allowance is exhausted. Spike protection alone handles short spikes.
  [Sentry quota and spike protection](https://www.sentry.help/en/articles/13965132-why-am-i-getting-429-too-many-requests-responses-from-sentry).
- **PostHog.** Organization → **Billing** → **Set billing limit** for each product in use. The 80 %
  and 100 % emails are notices. A product billing limit stops ingestion or processing once
  reached. Custom log retention is billed separately. [PostHog billing limits](https://posthog.com/docs/billing/limits-alerts).

**Stop if** the catalog lookup fails, any service or budget is ambiguous, a threshold is missing,
or a usage limit is unset. Fix the setting or open a ticket for the missing control.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

**14b.4 Sentry releases and test errors.** After PR `ops/beta-hardening` ships, open a config PR
setting `SENTRY_TEST_EVENT=on` in `deploy/run/config.env`. The four services share the EU server
project and the `production` environment ([Observability → Sentry](OBSERVABILITY.md#sentry-d388)).

On merge, watch the deploy below. Set `RUN` to the run for this merge.

```bash
gh run list --workflow deploy.yml --branch main --limit 5
RUN='<deploy run ID>'
gh run watch "$RUN" --exit-status &&
  gh run view "$RUN" --json headSha --jq .headSha
```

In Sentry → **Releases**, find that full git SHA in the server project. In **Issues**, select
`production` and find events by that release and the message `sentry test event`. Check for at
least one event for each `service` tag value (`api`, `ingest`, `scoring`, `notify`). More than one
event per service is normal because each instance sends one when it starts with the switch on.
Allow one scheduled tick (up to 15 minutes) for services that have yet to start. Resolve the
matching issues after cleanup.

In a second config PR set `SENTRY_TEST_EVENT=` and watch the cleanup deploy, even if the event
check fails. After the run ends, check the template and `status.traffic` for each service.
`deploy.yml` can restore traffic to previous revisions that still have the switch on.

```bash
(
  set -e
  for svc in api ingest scoring notify; do
    SERVICE=$(gcloud run services describe "$svc" --region=europe-west1 --project=ryftlab-prod --format=json)
    printf '%s template SENTRY_TEST_EVENT=' "$svc"
    jq -r '[.spec.template.spec.containers[0].env[] | select(.name=="SENTRY_TEST_EVENT") | .value] | first // ""' <<< "$SERVICE"
    jq '.status.traffic' <<< "$SERVICE"
  done
)
```

Set `REV` to each named revision with a positive traffic percentage or a traffic tag and read its
switch value.

```bash
(
  set -o pipefail
  REV='<serving revision name from status.traffic>'
  gcloud run revisions describe "$REV" --region=europe-west1 --project=ryftlab-prod --format=json |
    jq -r '[.spec.containers[0].env[] | select(.name=="SENTRY_TEST_EVENT") | .value] | first // ""'
)
```

Both checks must show an empty value. If any serving revision still has `on`, merge nothing else
first. Run `gh workflow run deploy.yml --ref main`, watch the cleanup run and repeat both checks.

**Pass** when all four services have a test event on the enabling release and the cleanup deploy
succeeds with the switch empty in all four templates and every serving revision. **Stop if** the
enabling deploy fails, a release or service event is missing, or cleanup cannot be verified after
the retry. For G4 the app lead checks the candidate release and open crashes in the separate iOS
Sentry project.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

**14b.5 The restore drill.** Run 14a.7 before 2027-01-07. **Pass** when its checks pass and the
restored project is deleted. **Stop if** any of 14a.7's stop rules applies.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

**14b.6 Deletion and export on two throwaway accounts.** Use a checkout of main after PR
`ops/beta-hardening` has deployed. The script creates two users, syncs synthetic data, checks
the export routes and posts one feedback. It then deletes both accounts and checks that their
old sessions get `401` and that Supabase sign-in fails.

The script pauses after posting feedback and before deleting either account. Do 14b.7 while it
waits. Enter, EOF or Ctrl-C at the pause lets the script proceed to deletion. The script also
handles SIGTERM and runs cleanup for each account it created. Run this from the repository root
in zsh. At the hidden prompts, paste the production Supabase project URL and the
publishable and secret keys from **Project Settings → API Keys**, as in step 5. `BETA_GATE` is `off`
in `deploy/run/config.env` today. If it is `on` when you run this, uncomment the hidden prompt
and export for `ADMIN_API_KEY`. The script requires this key when the gate asks for an invite.

```zsh
(
  export API_URL=https://api.ryftlab.de INGEST_URL=https://ingest.ryftlab.de
  read -rs '?SUPABASE_URL (production project URL): ' SUPABASE_URL || exit 1
  echo
  read -rs '?SUPABASE_ANON_KEY (publishable key): ' SUPABASE_ANON_KEY || exit 1
  echo
  read -rs '?SUPABASE_SECRET_KEY: ' SUPABASE_SECRET_KEY || exit 1
  echo
  export SUPABASE_URL SUPABASE_ANON_KEY SUPABASE_SECRET_KEY
  # read -rs '?ADMIN_API_KEY: ' ADMIN_API_KEY || exit 1
  # echo
  # export ADMIN_API_KEY
  CHECK_ACCOUNTS_PAUSE=on python3 scripts/check_accounts.py
)
```

**Pass** when the command succeeds and the script's last line is `account flows passed`. The
pause line appears before the deletions. Keep the script's output local. Do not paste it into
tickets or status fragments.

**Stop if** the script exits non-zero. Let its cleanup finish and note which account (A or B) and
step failed. If the script reports a cleanup failure, rerun the check later. The script keeps the
Supabase sign-in until Platform erasure is confirmed, so erasure remains possible after a failure.
If an account remains, open a Platform ticket with only the account label (A or B) and the date.
The operator finds leftover Platform accounts in `/admin` → **Users** by the `ryft-smoke-` prefix.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

**14b.7 The admin page.** While 14b.6 waits at its pause, sign in at `https://ryftlab.de/admin` and
complete the TOTP challenge. **Users** lists accounts, **Flags** lists the flags, and **Feedback**
shows the new throwaway feedback. Check the notices email for `feedback received` from this run.
Resolve the feedback and sign out.

**Pass** when all three tabs show their rows, the email arrives and the feedback shows as resolved.
**Stop if** a tab fails, the feedback cannot be resolved, or the email is missing after 15 minutes.
Even when this check fails, press Enter in 14b.6's terminal to let cleanup finish. If the notice
is missing, follow 14a.9's read-only checks for the **log line**, **metric**, **incident** and
**delivery**. Do not send another feedback report for this check.

Record it: a fragment in docs/status/ (date, pass or stop, no counts and no IDs).

### 15. Testers

Testers come after step 10's pages load and C2 is in force. C2 is a draft today, and its consent
round runs first. `/privacy` must show C2's version: `scripts/check_policy_in_force.sh` (C1)
reads the live page.

**Stop if** `/privacy` doesn't show C2's version.

### 16. The edge *(D242)*

A global external Application Load Balancer with Cloud Armor in front of api and ingest
(`infra/gcp/edge.tf`). The gate `edge` in `infra/gcp/gates.auto.tfvars` moves one phase per PR of
one line, and back the same way. Never set it as a workspace variable.

| Phase | The PR | What the apply does | One step back (16.8) |
| --- | --- | --- | --- |
| `off` | the D242 PR itself | nothing (16.0) | — |
| `built` | `edge = "built"` | the load balancer, Cloud Armor, the certificates, the sink's exclusions, the metrics and tiles; nothing points at it | `off` |
| `live` | `edge = "live"` | `api.` and `ingest.` become A records at its address | `built` |
| (deploy PR) | ingress and `XFF_TRUSTED_HOPS=2` in `deploy/run`, within the hour after `live` | no Terraform | revert it |
| `locked` | `edge = "locked"`, after 7 clean days | the two domain mappings destroyed | `live` (costly) |

`make cloudrun-check` (CI's `manifests` job, which a change of `gates.auto.tfvars` selects)
enforces the order (D242): the load balancer's ingress only while `edge` is `live` or `locked` and
only with `XFF_TRUSTED_HOPS` above 1, and `locked` only with that ingress on both. A step out of
order is a red PR, not a broken production. But two PRs green on their own can be wrong together
(a `live` → `built` PR opened before the deploy PR merged, say), and no apply runs the check: before
every plan below, right after `git pull`, run `make cloudrun-check`. **Stop if** it is red.
From `built` on the stop line is **€45**, the budget's 90 % mail (the user's decision, D242;
**The €20 stop line** → With the edge).
The address is never written into any file; below it is `<ip>`, and in a shell `$IP`.

Run from the repository root on an up-to-date main, in bash or zsh (zsh: `setopt
interactivecomments` first), logged in to gcloud as the project owner and to `ryft-lab`.

**16.0 Once, after the D242 PR's merge.** The two record sets of `api.` and `ingest.` are now
`google_dns_record_set.host` (moved from `.mapping`):

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=edge-off.tfplan   # Plan: 0 to add, 0 to change, 0 to destroy; the 2 "has moved to" lines
terraform -chdir=infra/gcp apply edge-off.tfplan
rm infra/gcp/edge-off.tfplan
terraform -chdir=infra/gcp plan                        # No changes
```

The two moves: `google_dns_record_set.mapping["api"]` → `.host["api"]`, the same for `ingest`.
**Stop if** anything is added, changed or destroyed, or anything else moves.

**16.1 The roles, once** (before the `built` PR's plan). The apply account gets three predefined
roles, the narrowest that cover the load balancer, the policy and the certificates; the plan
account's `roles/viewer` should cover every read:

```bash
P=ryftlab-prod; APPLY_SA=hcp-terraform-apply@$P.iam.gserviceaccount.com
EDGE_ROLES=(roles/compute.loadBalancerAdmin roles/compute.securityAdmin roles/certificatemanager.editor)
for r in "${EDGE_ROLES[@]}"; do
  gcloud projects add-iam-policy-binding "$P" --member="serviceAccount:$APPLY_SA" --role="$r" --condition=None
done
gcloud projects get-iam-policy "$P" --flatten='bindings[].members' --filter="bindings.members:$APPLY_SA" \
  --format='value(bindings.role)'                   # the nineteen roles of step 2d, never roles/owner

# What the apply calls, as far as known here: every line "ok".
NEED=(compute.globalAddresses.create compute.globalAddresses.use
  compute.regionNetworkEndpointGroups.create compute.regionNetworkEndpointGroups.use
  compute.backendServices.create compute.backendServices.use compute.backendServices.setSecurityPolicy
  compute.securityPolicies.create compute.securityPolicies.use compute.urlMaps.create compute.urlMaps.use
  compute.sslPolicies.create compute.sslPolicies.use compute.targetHttpsProxies.create compute.targetHttpsProxies.use
  compute.targetHttpProxies.create compute.targetHttpProxies.use compute.globalForwardingRules.create
  compute.globalOperations.get compute.regionOperations.get
  certificatemanager.dnsauthorizations.create certificatemanager.dnsauthorizations.use
  certificatemanager.certs.create certificatemanager.certs.use certificatemanager.certmaps.create
  certificatemanager.certmaps.use certificatemanager.certmapentries.create certificatemanager.operations.get)
HAVE=$(for r in "${EDGE_ROLES[@]}"; do gcloud iam roles describe "$r" --format='value(includedPermissions)' | tr ';' '\n'; done)
for p in "${NEED[@]}"; do grep -qx "$p" <<<"$HAVE" && echo "ok $p" || echo "MISSING $p"; done

# The plan account's reads: every line "ok".
VIEW=$(gcloud iam roles describe roles/viewer --format='value(includedPermissions)' | tr ';' '\n')
for p in compute.globalAddresses.get compute.regionNetworkEndpointGroups.get compute.backendServices.get \
         compute.securityPolicies.get compute.urlMaps.get compute.sslPolicies.get compute.targetHttpsProxies.get \
         compute.targetHttpProxies.get compute.globalForwardingRules.get certificatemanager.dnsauthorizations.get \
         certificatemanager.certs.get certificatemanager.certmaps.get certificatemanager.certmapentries.get; do
  grep -qx "$p" <<<"$VIEW" && echo "ok $p" || echo "MISSING $p"
done
unset HAVE VIEW
```

Not verified here: that these permission names are exactly Google's, and that the provider needs no
other (`roles/certificatemanager.editor` holding `certmaps.use` and `dnsauthorizations.create` is
from search results). The apply's first 403 would name what is missing.
**Stop if** a line says `MISSING`: look the name up in the three roles (`gcloud iam roles describe
<role>`); if none holds it, don't add a broader role or `roles/editor`, report it.

**16.2 `built`.** A PR with `edge = "built"` in `infra/gcp/gates.auto.tfvars`, one line, CI green
(`make cloudrun-check` passes: the ingress is still `all`). Merging it runs `deploy.yml`, which
redeploys from unchanged code. Then:

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=edge-built.tfplan
```

```text
# Step 16.2's plan (edge = built): 26 to add, 2 to change, 0 to destroy.
#   2 APIs on the keep list (certificatemanager, compute)                                    =  2
#   + 1 global address (IPv4) + 2 serverless NEGs + 2 backend services                        =  5  (7)
#   + 1 Cloud Armor policy (8 rules) + 1 SSL policy + 1 URL map + 1 HTTPS proxy               =  4 (11)
#   + 2 DNS authorizations + their 2 CNAME record sets + 2 certificates + 1 map + 2 entries   =  9 (20)
#   + 1 forwarding rule (443) + 1 URL map (http) + 1 HTTP proxy + 1 forwarding rule (80)      =  4 (24)
#   + 2 log-based metrics (ryft_edge_denials, ryft_edge_preview_matches)                      =  2 (26)  to add
#   ~ the sink ryft-logs: + 2 exclusions (lb-requests-unflagged, run-requests)                =  1
#   ~ the dashboard RYFT · Overview: + 4 tiles                                                 =  1  (2)  to change
```

In the plan, by eye: the policy's rate rule (`rate_based_ban`, priority 2000, `preview = false`,
`enforce_on_key = "IP"`, 300 per 10 s, `deny(429)`, ban 6000 per 300 s for 600 s); six WAF rules,
`preview = true`; `log_level = "NORMAL"`. No change to `api.` and `ingest.`'s records, the mappings,
the invokers, the uptime checks, the alert policies, the secrets, Pub/Sub, WIF, the deployer or the
bucket. Outputs: `edge_ip` comes (known after apply).
**Stop if** the counts differ; anything is destroyed; anything else changes; or a 403 (16.1).

```bash
terraform -chdir=infra/gcp apply edge-built.tfplan
rm infra/gcp/edge-built.tfplan
terraform -chdir=infra/gcp plan                     # No changes
```

**Stop if** the second plan isn't "No changes" (a resource that differs at every plan is a bug of
the D242 PR: report it, change nothing by hand).

**16.3 Compute Engine's side effects, right after the apply.** Enabling the Compute Engine API on a
project without an organisation makes its default service account with **Editor**, and usually the
network `default` with four firewall rules (D242). Nothing uses either:

```bash
P=ryftlab-prod; PN=$(gcloud projects describe "$P" --format='value(projectNumber)')
CSA="$PN-compute@developer.gserviceaccount.com"
gcloud iam service-accounts list --project="$P" --filter="email=$CSA" --format='value(email,disabled)'     # it, False
gcloud projects get-iam-policy "$P" --flatten='bindings[].members' --filter="bindings.members:serviceAccount:$CSA" \
  --format='value(bindings.role)'                                                                            # roles/editor
gcloud projects remove-iam-policy-binding "$P" --member="serviceAccount:$CSA" --role=roles/editor --condition=None
gcloud iam service-accounts disable "$CSA" --project="$P"
gcloud compute firewall-rules list --project="$P" --filter='network~/networks/default$' --format='value(name)'
for f in $(gcloud compute firewall-rules list --project="$P" --filter='network~/networks/default$' --format='value(name)'); do
  gcloud compute firewall-rules delete "$f" --project="$P" --quiet
done
gcloud compute networks delete default --project="$P" --quiet   # "not found" is fine: there was none
gcloud compute networks list --project="$P"                     # Listed 0 items.
gcloud iam service-accounts list --project="$P" --filter="email=$CSA" --format='value(email,disabled)'     # it, True
gcloud projects get-iam-policy "$P" --format='table(bindings.role,bindings.members)'   # step 1's view
```

Step 1's view now names the default account in no binding. New service agents of the two APIs
(`service-<number>@compute-system.iam.gserviceaccount.com` with `roles/compute.serviceAgent`, and
possibly one of Certificate Manager's) are Google's: leave them.
**Stop if** the Editor binding can't be removed; any other new member appears; or `networks list`
still lists a network (find what made it before deleting anything else).

**16.4 `built`'s checks** (nothing points at the load balancer yet, so `--resolve` sends each
request to it by hand). First the certificates:

```bash
for h in api ingest; do
  gcloud certificate-manager certificates describe "ryft-edge-$h" --project=ryftlab-prod --format='value(managed.state)'
done                                                # ACTIVE, ACTIVE (PROVISIONING until then)
```

**Stop if** either isn't `ACTIVE` 24 hours after the apply (`--format=yaml(managed)` names the
issue; the authorization's CNAME `_acme-challenge.<host>` is in the zone, `dig +short CNAME
_acme-challenge.api.ryftlab.de @1.1.1.1`). Then, once both are ACTIVE:

```bash
IP=$(terraform -chdir=infra/gcp output -raw edge_ip)
for h in api ingest; do
  curl -sS -o /dev/null -w "%{http_code} $h\n" --resolve "$h.ryftlab.de:443:$IP" "https://$h.ryftlab.de/health/ready"   # 200
  curl -sS -o /dev/null -w "%{http_code} %{redirect_url}\n" --resolve "$h.ryftlab.de:80:$IP" "http://$h.ryftlab.de/health/ready"
                                                    # 301 https://<host>:443/health/ready (Google writes the port: the same URL)
  curl -sS -o /dev/null --tlsv1.2 --tls-max 1.2 -w "%{http_code} TLS 1.2 $h\n" --resolve "$h.ryftlab.de:443:$IP" "https://$h.ryftlab.de/health/ready"   # 200
  curl -sS -o /dev/null --tlsv1.0 --tls-max 1.1 --resolve "$h.ryftlab.de:443:$IP" "https://$h.ryftlab.de/health/ready" \
    && echo "TLS 1.1 ACCEPTED $h" || echo "TLS 1.1 refused $h"                                                       # refused
done
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' --resolve "api.ryftlab.de:443:$IP" \
  -H 'Host: unknown.example' "https://api.ryftlab.de/anything"          # 301 https://ryftlab.de/ (no backend)
```

The last one sends api's name for TLS and another host to the URL map. Which certificate a
handshake without a known name gets isn't verified, and doesn't matter: no backend answers it.

Then two of step 9's tests through the load balancer:

```bash
# 1. The body limit: 33 MiB must get OUR JSON 413; 31 MiB must not get Google's (HTML) 413. Step 9's TOKEN
#    (the smoke user's, read the same way; it never reaches argv).
for mib in 33 31; do
  f=$(mktemp); { printf '{"pad":"'; head -c $((mib << 20)) /dev/zero | tr '\0' a; printf '"}'; } > "$f"
  printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sS -H @- -H 'Content-Type: application/json' \
    --resolve "ingest.ryftlab.de:443:$IP" --data-binary @"$f" -w "\n%{http_code} %{content_type} ${mib} MiB\n" \
    https://ingest.ryftlab.de/v1/sync | tail -c 300
  rm -f "$f"
done                                                # 33: "request body over 33554432 bytes", 413 application/json
                                                    # 31: our JSON answer (not a 413, not text/html)
unset TOKEN

# 2. Three forged X-Forwarded-For entries, through the load balancer, hops still 1 (step 9's loop and query).
for i in 1 2 3; do
  for h in api ingest; do
    curl -sS -o /dev/null -w "%{http_code} $h\n" --resolve "$h.ryftlab.de:443:$IP" \
      -H 'X-Forwarded-For: 203.0.113.7, 203.0.113.8, 203.0.113.9' "https://$h.ryftlab.de/health/ready"
  done
  [ "$i" = 3 ] || sleep 61
done
gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.message="client address" AND jsonPayload.xff_entries>=3' \
  --project=ryftlab-prod --freshness=10m --limit=10 \
  --format='value(resource.labels.service_name,jsonPayload.picked,jsonPayload.xff_index,jsonPayload.xff_entries)'
```

- **1. Pass:** 33 MiB is ours (JSON, the message above); 31 MiB is anything of ours (a JSON error is
  fine), never Google's HTML 413. A Google 413 means the hop to Cloud Run is HTTP/1 with its 32 MiB
  cap: **stop** before `live` (a contract change, as step 9's stop rule).
- **2. Pass:** on both services `picked` `xff`, `xff_index` `4`, `xff_entries` `5`: the load balancer
  appends exactly `<client>,<lb-ip>`, and with hops 1 the key is its own address. That is the shape
  `XFF_TRUSTED_HOPS=2` (the deploy PR) expects. If a service's line is missing, run the query again
  after a minute: log entries arrive with a delay. **Stop** on any other shape (report the three
  numbers; no address is in the line).

Then Cloud Armor and the logs (each `gcloud logging read` prints the priority and outcome only,
never `httpRequest`):

```bash
curl -sS -o /dev/null -w '%{http_code}\n' --resolve "api.ryftlab.de:443:$IP" \
  "https://api.ryftlab.de/health/ready?q=1%27%20OR%20%271%27=%271"      # 200: the WAF is in preview
curl -sS -o /dev/null -w '%{http_code}\n' --resolve "api.ryftlab.de:443:$IP" "https://api.ryftlab.de/health/ready"   # 200
sleep 180
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=10m)
gcloud logging read 'resource.type="http_load_balancer" AND jsonPayload.previewSecurityPolicy.outcome="DENY"' "${L[@]}" --limit=10 \
  --format='value(timestamp,jsonPayload.previewSecurityPolicy.priority,jsonPayload.previewSecurityPolicy.outcome)'
                                                    # one line: 1000 (sqli) DENY
gcloud logging read 'resource.type="http_load_balancer" AND NOT jsonPayload.previewSecurityPolicy.outcome="DENY" AND NOT jsonPayload.enforcedSecurityPolicy.outcome="DENY"' \
  "${L[@]}" --limit=100 --format='value(timestamp)' | wc -l             # 0: the plain request is not kept
gcloud logging read 'logName="projects/ryftlab-prod/logs/run.googleapis.com%2Frequests" AND resource.labels.service_name=("api" OR "ingest") AND httpRequest.status<500' \
  "${L[@]}" --limit=100 --format='value(timestamp)' | wc -l             # 0: api's and ingest's request log lands only for a 5xx

# The one enforced rule: 400 requests in a few seconds, past its 300 per 10 s (far below the ban's 6,000 per 300 s).
seq 400 | xargs -P 40 -I{} curl -s -o /dev/null -w '%{http_code}\n' --resolve "api.ryftlab.de:443:$IP" \
  "https://api.ryftlab.de/v1/me" | sort | uniq -c                       # 401s, then 429s (the service's and Cloud Armor's)
sleep 180
gcloud logging read 'resource.type="http_load_balancer" AND jsonPayload.enforcedSecurityPolicy.priority=2000 AND jsonPayload.enforcedSecurityPolicy.outcome="DENY"' \
  "${L[@]}" --limit=1000 --format='value(timestamp)' | wc -l             # more than 0: Cloud Armor's own 429s
unset L
```

The kept entries (the preview match, Cloud Armor's 429s) hold your address, the URL and your user
agent for 14 days: that is what D242 keeps, and only for flagged or denied requests (and, in Cloud
Run's request log, for a 5xx of api or ingest). Cloud Armor
counts approximately, so its 429s are roughly the requests past 300, not exactly 100.
**Stop if** the probe isn't 200 (a WAF rule isn't in preview: check the plan's `preview`); no
preview line appears after 10 minutes; either `wc -l` of the plain request or of Cloud Run's request
log isn't 0 (an exclusion isn't working: every request's IP is being kept; go back to `off`, 16.8,
and report it); or the burst's count is 0 (the rate rule doesn't act).

**16.5 `live`.** Only after every 16.4 check passed. A PR with `edge = "live"`, one line, CI green.
Have the deploy PR (16.6) open before you merge this one: it follows within the hour, but not
before 10 minutes after the apply (twice the TTL), so no resolver still hands out the CNAME to the
mappings, which the new ingress refuses. Its CI goes
green only once `live` is on main (merge main into it then): `make cloudrun-check` refuses the load
balancer's ingress while `edge` is `built`.

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=edge-live.tfplan
```

```text
# Step 16.5's plan (edge = live): 0 to add, 2 to change, 0 to destroy.
#   ~ google_dns_record_set.host["api"]     type "CNAME" -> "A", rrdatas ["ghs.googlehosted.com."] -> ["<ip>"]
#   ~ google_dns_record_set.host["ingest"]  the same                                                  = 2 to change
```

`type` isn't ForceNew in the provider: it writes the change as one Cloud DNS change that deletes the
CNAME and adds the A, with no moment in between. No change to the mappings or anything else.
**Stop if** the plan shows the two as `-/+` (2 to add, 2 to destroy): a delete, then a create, leaves
a gap that resolvers cache as "no such name" for up to the zone's negative TTL. Report it; don't
apply. **Stop** too if anything else changes, or the A's address isn't `terraform -chdir=infra/gcp
output -raw edge_ip`.

```bash
terraform -chdir=infra/gcp apply edge-live.tfplan
rm infra/gcp/edge-live.tfplan
IP=$(terraform -chdir=infra/gcp output -raw edge_ip)
for h in api ingest; do
  [ "$(dig +short A "$h.ryftlab.de" @1.1.1.1)" = "$IP" ] && echo "$h: the edge" || echo "$h: NOT YET"
done                                                                    # both "the edge" within 5 minutes (TTL 300)
dig +short CNAME api.ryftlab.de @1.1.1.1                                # nothing
```

Then the uptime checks `ryft-api-ready` and `ryft-ingest-ready` green (Monitoring → Uptime checks,
within 10 minutes), `make smoke-prod`, and the app (sign in, a sync). From now on, until the deploy
PR, every request through the load balancer shares one per-address bucket per instance (D242):
**merge the deploy PR** as soon as these pass and 10 minutes have gone by since the apply.
**Stop if** a check is red after 15 minutes or the smoke fails: go back to `built` (16.8), which
points DNS at the mappings again with their certificates still valid.

**16.6 The deploy PR, 10 minutes to an hour after `live`'s apply.** In `deploy/run/api.yaml` and `ingest.yaml`
`run.googleapis.com/ingress: internal-and-cloud-load-balancing`, and in `deploy/run/config.env`
`XFF_TRUSTED_HOPS=2`, in one PR (`make cloudrun-check` allows them only while `edge` is `live` or
`locked`). Its merge deploys them. Then:

```bash
PN=$(gcloud projects describe ryftlab-prod --format='value(projectNumber)')
for s in api ingest; do
  curl -sS -o /dev/null -w "%{http_code} $s run.app\n" "https://$s-$PN.europe-west1.run.app/health/ready"   # not 200: Google refuses it
  curl -sS -o /dev/null -w "%{http_code} $s.ryftlab.de\n" "https://$s.ryftlab.de/health/ready"            # 200, through the edge
done
gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.message="tick" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest")' \
  --project=ryftlab-prod --freshness=20m --limit=10 --format='value(timestamp,resource.labels.service_name,jsonPayload.result)'
                                                    # the next tick (every 15 minutes): api ok, ingest ok
```

Then step 9's forged-entry loop and query again, without `--resolve` (DNS points at the edge now):
`picked` `xff`, `xff_index` `3`, `xff_entries` `5` on both, the client's own address is the key
(a service's line missing: the query again after a minute, as in 16.4).
The run's smoke must have passed (`gh run view <run id> -R timkrebs/ryft-platform`). The tick is a
Pub/Sub push to `run.app`; Pub/Sub in the same project counts as internal for this ingress
*(search: docs.cloud.google.com/run/docs/securing/ingress)*, which the tick line proves.
**Stop if** `run.app` still answers 200 (the ingress didn't deploy); no `tick` line with `result`
ok from api or ingest within 20 minutes (Pub/Sub's push is refused: revert the deploy PR at once,
then report); `xff_index` isn't 3; or the smoke failed. The way back is reverting this PR, which
sets both lines back together (16.8).

**16.7 `locked`, after 7 clean days.** Clean: no stop above, no rollback, the uptime checks green,
no 5xx alert, the dashboard's Cloud Armor tiles without denials of real users (429s at priority
2000 for the app's own traffic), no tester locked out. A PR with `edge = "locked"`, one line
(`make cloudrun-check` refuses it unless api and ingest both have the load balancer's ingress).
On the same day, read the WAF rules' preview matches on real traffic, per rule (**Enforcing a WAF
rule**, below). A match there doesn't hold up `locked`. It keeps that rule in preview.

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=edge-locked.tfplan
```

```text
# Step 16.7's plan (edge = locked): 0 to add, 0 to change, 2 to destroy.
#   - google_cloud_run_domain_mapping.host["api"], ["ingest"]                                 = 2 to destroy
```

**Stop if** anything else is destroyed or changes (the A records stay as they are).

```bash
terraform -chdir=infra/gcp apply edge-locked.tfplan
rm infra/gcp/edge-locked.tfplan
terraform -chdir=infra/gcp plan                     # No changes, and no domain_mappings_ready warning
```

Then the uptime checks green and `make smoke-prod`.

**16.8 The way back, one step at a time** (each a PR of one line, its plan, the apply):
- **`locked` → `live`:** 2 to add (the mappings), 0 to change, 0 to destroy. Their certificates
  can't issue while DNS points at the load balancer, so `domain_mappings_ready` warns. Going on to
  `built` points DNS at ghs again, and only then are the certificates issued (15 minutes to 24
  hours): `api.` and `ingest.` fail TLS for that long. This is the one costly step, which is why
  `locked` waits 7 clean days. Take it only if the edge itself is the problem.
- **The deploy PR, reverted** (before `live` → `built`, which `make cloudrun-check` refuses while
  the ingress is the load balancer's; and only after `locked` → `live`, since at `locked` the revert is
  red): ingress `all` and `XFF_TRUSTED_HOPS=1` again. No Terraform. `locked` → `live` costs nothing
  until you go on to `built`.
- **`live` → `built`:** 0 to add, 2 to change (A back to CNAME, `ghs.googlehosted.com.`), 0 to
  destroy (a `-/+` is a stop, as in 16.5). Clients follow within 5 minutes. Clean only while the
  mappings' certificates still hold: in `live` they can't renew.
- **`built` → `off`:** 0 to add, 2 to change (the sink loses its exclusions, the dashboard its
  tiles), 26 to destroy (16.2's 26; the two APIs only leave the state and stay on). Nothing stateful:
  the address is released, and a later `built` gets a new one. Cloud Run's request log is kept again
  in full. 2a's `grep … || KEEP+=` line follows the committed gate by itself.

**Enforcing a WAF rule** (one set at a time, from `live` on, in priority order: 1000 first). After 7
days of real traffic with no preview match at its priority **on a request the backend answered
below 400**. Scanners probe a public host every day, and their probes get 401 (no token) or 404, so
"no match at all" would never come. The app's real requests carry a token and succeed: a match
among those is a false positive that enforcing would turn into a `403` for a tester.

The read covers the last 7 days and all six rules at once. It prints a count and a priority per rule,
never an entry or `httpRequest`. Run it no earlier than 7 days after `live`'s apply: until then the
window still holds requests from before `live`, among them 16.4's probe (a match at 1000 that got a `200`).

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=7d --limit=100000)
# 1. Real traffic: preview matches on requests the backend answered below 400, per priority.
gcloud logging read 'resource.type="http_load_balancer" AND jsonPayload.previewSecurityPolicy.outcome="DENY" AND httpRequest.status<400' \
  "${L[@]}" --format='value(jsonPayload.previewSecurityPolicy.priority)' | sort | uniq -c
                                                    # "<count> <priority>" per rule with a match; a priority not listed: 0
# 2. For context only: every preview match, scanners' 401s and 404s included, per priority.
gcloud logging read 'resource.type="http_load_balancer" AND jsonPayload.previewSecurityPolicy.outcome="DENY"' \
  "${L[@]}" --format='value(jsonPayload.previewSecurityPolicy.priority)' | sort | uniq -c
unset L
```

The priorities: 1000 `sqli`, 1001 `xss`, 1002 `lfi`, 1003 `rce`, 1004 `scannerdetection`, 1005
`protocolattack`. The rule next in order may be enforced once read 1 doesn't list its priority. The
dashboard's "Cloud Armor: denials and preview matches" tile counts all of them, scanners included, so
it is no substitute for read 1. If read 1 lists the rule, it stays in preview for another 7 days.

A PR sets that set's line in `local.edge_waf_preview` (`infra/gcp/edge.tf`) to `false`, and its pin in
`tests/edge.tftest.hcl` (`the_policy`) with it. Its plan: 0 to add, 1 to change (the policy, in
place: that rule's `preview` true → false), 0 to destroy. The way back is the same line back to
`true`. From then on a match is a `403` and a `ryft_edge_denials` point at that priority.

**Before 1000 (`sqli`) or 1001 (`xss`) is enforced:** App Attest's two body routes skip both sets by
path first, in a PR of its own (17.6). Their base64 bodies can read as SQL or as an event handler to
libinjection, and a `403` there means no app token.

**The direct connections' two paths need no step** (D257, design §6.2, §7.5): the six WAF rules already
skip `/v1/connect/<provider>/callback` on api and `/connect/` on ingest (the provider's `code` can read
as SQL, and the hook's body is the provider's; the callback checks its two parameters itself, the hook
verifies before it parses). So no preview match is logged for them, and enforcing any set changes
nothing there. The hook has its own throttle at priority 1900 (6,000 requests per 60 s per address,
then `429`), ahead of the ban at 2000; its denials are a priority of their own on the dashboard's Cloud
Armor tile.

### 17. App Attest *(D245, D247)*

The server checks an app token (`X-RYFT-App-Token`) on api and ingest. The modes are `APP_ATTEST=off`, then
`warn`, then `on` in `deploy/run/config.env`, one PR each. The token ring is the Secret Manager secret
`app-attest-token-key`, rendered as `APP_ATTEST_TOKEN_KEYS` into both services at a pinned version. It holds
1 to 3 lines `<kid>:<base64 of 32 bytes>`: the first line signs (api), and every line verifies (api and
ingest). The server PR ships `off` with no pin. So production answers `501` on the three routes, and the
app sends no header.

| Step | Can run | Changes |
| --- | --- | --- |
| 17.1 | the server PR merged | the ring's container and accessor (Terraform) |
| 17.2 | 17.1, and C2's privacy text naming App Attest in force | the ring's first version (gcloud), pinned nowhere yet |
| 17.3 | 17.2, the attesting build on TestFlight, Apple's root checked | `warn` and the ring's pin (a deploy PR) |
| 17.4 | 7 days after 17.3's deploy | nothing (the reads) |
| 17.5 | 17.4's stop rule held, and 17.6 applied if 1000 or 1001 is enforced | `on` (a deploy PR of one line) |
| 17.6 | before the PR that enforces 1000 or 1001 | the edge: two WAF sets skip the two body routes (Terraform) |

Run from the repository root on an up-to-date main, in bash or zsh (zsh: `setopt
interactivecomments` first), logged in to gcloud as the project owner and to `ryft-lab`. No value of
the ring is ever printed, pasted or written to a file.

**17.1 The container and its accessor** (after the server PR's merge). Before the merge, a plan on main
must say **No changes**. Anything it shows belongs to another step (11.6's second PR, 11.8, 16.7): apply
that first.

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=app-attest.tfplan
```

```text
# Step 17.1's plan: 2 to add, 0 to change, 0 to destroy.
#   + google_secret_manager_secret.this["app-attest-token-key"]                 (europe-west1, 30-day destroy delay)
#   + google_secret_manager_secret_iam_binding.accessor["app-attest-token-key"] (members: ryft-api, ryft-ingest)
```

**Stop if** anything else is added, changed or destroyed, a "has moved to" line appears (#206's moves
were recorded by the applies since: 16.0, `built`, `live`), or the binding names any account but
`ryft-api` and `ryft-ingest`. No change to the other eleven secrets or their bindings, to `otlp-token`
(retired), to the edge, to the services' invokers or to the zone.

```bash
terraform -chdir=infra/gcp apply app-attest.tfplan
rm infra/gcp/app-attest.tfplan
terraform -chdir=infra/gcp plan                     # No changes
gcloud secrets get-iam-policy app-attest-token-key --project=ryftlab-prod --format='value(bindings.members)'
                                                    # serviceAccount:ryft-api@…;serviceAccount:ryft-ingest@…
```

Cost: one active version, one replica, about $0.06 a month, and a few access operations at each instance's
start (Secret Manager's list prices, *unverified*). With 2 or 3 versions enabled during a rotation, up to
$0.18. Disable the old version once the rotation is done.

**17.2 The ring's first version** (only once C2's privacy text names App Attest and is in force: D245 →
Privacy). The value is made and piped in one go: `openssl rand -base64 32` writes the key straight into
the pipe, so it is never a shell word, never in argv, on the screen or in the history; only the `kid` (no
secret) is expanded. Run it with tracing off (`set +x`; zsh: `unsetopt xtrace`). The guard adds it only if
the secret exists and has no version yet:

```bash
set +x
if gcloud secrets describe app-attest-token-key --project ryftlab-prod >/dev/null 2>&1 && [ -z "$(gcloud secrets versions list app-attest-token-key --project ryftlab-prod --format='value(name)' --limit=1)" ]; then { printf '%s:' "$(openssl rand -hex 4)"; openssl rand -base64 32; } | gcloud secrets versions add app-attest-token-key --project ryftlab-prod --data-file=- && echo "OK: version added"; else echo "STOP: the secret is missing or already has a version"; fi
                                                    # Created version [1] of the secret [app-attest-token-key].
                                                    # OK: version added
```

The line's shape is `<8 hex>:<44 base64>` plus a newline. `openssl rand -hex 4` prints 8 lower-case hex
digits (the `kid`). `openssl rand -base64 32` prints 44 characters, 32 bytes with one `=`, on one line.
The services accept one trailing newline. Read back the version number and the shape, never the value:

```bash
gcloud secrets versions list app-attest-token-key --project=ryftlab-prod --format='value(name.basename(),state)'
                                                    # 1 ENABLED   (the <N> for 17.3)
gcloud secrets versions access 1 --secret=app-attest-token-key --project=ryftlab-prod \
  | grep -cE '^[0-9a-f]{8}:[A-Za-z0-9+/]{43}=$'     # 1  (one line of the right shape)
gcloud secrets versions access 1 --secret=app-attest-token-key --project=ryftlab-prod \
  | cut -d: -f2 | base64 -d | wc -c                 # 32
```

Each `access` is a Data Access audit entry (Secret Manager's `DATA_READ`, `project.tf`), which is expected.
**Stop if** the guard says STOP (look with `gcloud secrets versions list`, never `access`), the count isn't
`1`, or the length isn't `32`. A wrong version is fixed by a new one: `gcloud secrets versions disable 1
--secret=app-attest-token-key --project=ryftlab-prod`, then add the new version by hand with the same
pipe (the guard refuses because a version exists), and use its number. Nothing pins the ring yet, so
nothing reads it, and the routes still answer `501`.

**17.3 The `warn` flip: a deploy PR.** It changes exactly three files (`make cloudrun-check` refuses
`warn` unless both services pin the ring, at the same version):
- `deploy/run/config.env`: `APP_ATTEST=off` becomes `APP_ATTEST=warn`, and `APP_ATTEST_EXEMPT_USERS=` gets
  the smoke user's id (the beta gate's step 3 shell: `as_smoke "$API/v1/me" | jq -r .id`; a test
  account's id names nobody and is no secret, D245);
- `deploy/run/api.yaml` and `deploy/run/ingest.yaml`: the row
  `- { name: APP_ATTEST_TOKEN_KEYS, valueFrom: { secretKeyRef: { name: app-attest-token-key, key: "<N>" } } }`
  at 17.2's version, by number (the comment in `api.yaml` shows where it goes).

Preconditions (D245's stop rules for `off` → `warn`). Flip only when all of these hold:
1. **C2's privacy text names App Attest and is in force.** In the beta gate's step 3 shell (`as_smoke`,
   `$API`), `as_smoke "$API/v1/config" | jq -r .privacy_policy_version` names the version that went live
   with it (`PRIVACY_POLICY_VERSION`, set in the same PR as the text).
2. **The ring is set:** 17.2's three checks.
3. **The attesting build is on TestFlight**, and it is the build your own device runs.
4. **Apple's root is the one the server pins.** The download's fingerprint equals both the embedded PEM
   and the pinned constant:

   ```bash
   curl -s https://www.apple.com/certificateauthority/Apple_App_Attestation_Root_CA.pem | openssl x509 -noout -fingerprint -sha256
                                                    # sha256 Fingerprint=1C:B9:82:3B:A2:8B:A6:AD:2D:33:A0:06:94:1D:E2:AE:4F:51:3E:F1:D4:E8:31:B9:F7:E0:FA:7B:62:42:C9:32
   openssl x509 -in backend/internal/appattest/apple_root.pem -noout -fingerprint -sha256   # the same line
   grep -o 'appleRootSHA256 = "[0-9a-f]*"' backend/internal/appattest/root_test.go         # the same, lower case, no colons
   ```

5. **Your own device shows accepted tokens.** The pin comes with this PR (D247's decision 1), so the
   device can attest only from this deploy on. That makes this the first check after the merge (below).
   `warn` refuses nothing, so checking afterwards is safe. If you want it before the flip, pin the ring
   under `off` first in a PR of its own (D247 allows it) and check the same.

**Stop if** any of 1 to 4 fails.

```bash
git fetch origin && git switch -c deploy/app-attest-warn origin/main
# config.env: APP_ATTEST=warn and APP_ATTEST_EXEMPT_USERS=<smoke user id>; api.yaml, ingest.yaml: the ring's row at "<N>"
make cloudrun-check                                  # refuses warn without the ring pinned in both
bash scripts/tests/check_cloudrun_test.sh
git diff --stat                                      # 3 files: config.env, api.yaml, ingest.yaml
git commit -am "deploy: APP_ATTEST warn, the ring at version <N>"
git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
```

Its merge is a normal deploy (**Deploy, roll back, rotate**). api and ingest roll with `warn` and the
ring, and from the first request a new revision serves, the three routes answer and tokens flow.
A revision that can't read the ring doesn't start. Cloud Run then keeps the previous one, and
`deploy.yml` goes red at the rollout. It worked when (in the beta gate's step 3 shell):

```bash
for s in api ingest; do
  echo "$s $(gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format=json \
    | jq -r '[.spec.template.spec.containers[0].env[] | select(.name | startswith("APP_ATTEST")) | "\(.name)=\(.value // .valueFrom.secretKeyRef.key)"] | join(" ")')"
done                                                 # api APP_ATTEST=warn APP_ATTEST_EXEMPT_USERS=<id> APP_ATTEST_TOKEN_KEYS=<N>, ingest the same
as_smoke "$API/v1/config" | jq -r .app_attest      # warn
as_smoke -X POST "$API/v1/app-attest/challenge" -o /dev/null -w '%{http_code}\n'   # 200 (was 501); the challenge expires unused
```

Then open the attesting build on your device, use it for a minute, and read the last hour (counts only,
no ids). `route` is the pattern with its method, as the beta gate's access line shows it:

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1h --limit=100000)
S='resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout"'
gcloud logging read "$S AND jsonPayload.message=\"http\" AND jsonPayload.route:\"/v1/app-attest/\"" "${L[@]}" \
  --format='value(jsonPayload.route,jsonPayload.status)' | sort | uniq -c
                                                     # POST /v1/app-attest/keys 201 (once per install), …/token 200
gcloud logging read "$S AND jsonPayload.message=\"app attest\" AND jsonPayload.code=\"app_attest_required\"" "${L[@]}" \
  --format='value(jsonPayload.app_build,jsonPayload.reason)' | sort | uniq -c
                                                     # no line with your build's number
unset L S
```

**Stop if** the challenge isn't `200`, your device's `keys` or `token` isn't `201`/`200`, or your build's
number has warn lines. Then go back with the line to `off` (a PR; `warn` refused nothing, so nobody noticed)
and find out why (`422 app_attest_invalid` on `keys` with a real device is the case D245 left unverified).

**17.4 The 7-day check** (no earlier than 7 days after 17.3's deploy). The warn line (`message` `app
attest`, one per request without a valid token) has `code`, `reason` (`missing`, `invalid`, `expired`,
`other_account`), `mode`, `service`, `route_group`, `method`, `app_build` (the `X-RYFT-App-Build` header,
or empty), `app_device` (whether `X-RYFT-Device-ID` was sent: every app build sends it, scripts don't) and
`request_id`. It carries no account, key id or token. In Cloud Logging, the services' slog `msg` is
`jsonPayload.message` (`internal/logx`).

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=7d --limit=100000)
Q='resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout" AND jsonPayload.message="app attest"'
# 1. The stop rule: requests from app builds without a token, by build ("<count> <build>"; an empty build: before AA1).
gcloud logging read "$Q AND jsonPayload.reason=\"missing\" AND jsonPayload.app_device=true" "${L[@]}" \
  --format='value(jsonPayload.app_build)' | sort | uniq -c
# 2. Everything else, by reason, device header and route group.
gcloud logging read "$Q" "${L[@]}" --format='value(jsonPayload.reason,jsonPayload.app_device,jsonPayload.route_group)' | sort | uniq -c
# 3. The edge, for 17.6: Cloud Armor's preview matches on the three routes, per priority.
gcloud logging read 'resource.type="http_load_balancer" AND jsonPayload.previewSecurityPolicy.outcome="DENY" AND httpRequest.requestUrl:"/v1/app-attest/"' \
  "${L[@]}" --format='value(jsonPayload.previewSecurityPolicy.priority)' | sort | uniq -c
unset L Q
```

The stop rule before `on`. Flip only when all of these hold:
1. **Read 1 shows no line from a build at or after `<the first App Attest build>`** for 7 days in a row.
   A line there is a request the app sent without a token, which is an app bug.
2. **Read 1 shows no other line either.** A line from an older build, or with an empty build, is a tester
   on a build before App Attest. Under `on`, that build loses its queued Train writes (D245, API.md →
   Old builds). Get them onto the attesting build (TestFlight's list), then 7 more days.
3. **Read 2 shows only known non-app clients:** `missing false` (the Simulator, your own scripts).
   `invalid`, `expired` or `other_account` with `true` is a bug to find first.
4. **Every tester is on the attesting build** (TestFlight → the build → its testers).
5. **`make smoke-prod` is green** (the beta gate's step 3 shell). The smoke user is exempt, so it passes under `on` too.

**Stop if** any of these fails: stay on `warn`, which refuses nothing. Read 3 is input for 17.6, not
for the flip.

**17.5 The `on` flip: a PR of one line.**

```bash
git fetch origin && git switch -c deploy/app-attest-on origin/main
# deploy/run/config.env: APP_ATTEST=warn becomes APP_ATTEST=on (that line only)
make cloudrun-check                                  # refuses off -> on against the base; warn -> on passes
git diff --stat                                      # deploy/run/config.env | 2 +-
git commit -am "deploy: APP_ATTEST on"
git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
```

Before its merge: if 1000 (`sqli`) or 1001 (`xss`) is already enforced, or will be before this merge, 17.6
must be applied first. An edge `403` on `POST /v1/app-attest/token` under `on` means no token, and then
every request is refused.

Its merge is a normal deploy. From the first request a new revision serves, a request without a valid
token gets `403 app_attest_required` outside the exempt routes and users. Ingest rolls before api. It
worked when (in the beta gate's step 3 shell):

```bash
# the env loop of 17.3: api APP_ATTEST=on …, ingest APP_ATTEST=on …
as_smoke "$API/v1/config" | jq -r .app_attest      # on
make smoke-prod                                      # green: the smoke user is exempt
gcloud logging read 'resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout" AND jsonPayload.message="app attest" AND jsonPayload.mode="on"' \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1h --limit=100000 \
  --format='value(jsonPayload.reason,jsonPayload.app_device,jsonPayload.route_group)' | sort | uniq -c
                                                     # nothing with true, or as few as read 2 showed
```

Then the app on your device works as before, and the Simulator gets `403 app_attest_required` outside the
exempt routes.

**Rollback:** a PR of one line, `APP_ATTEST=warn` (or `git revert` of the flip). Its merge serves every
request again from the first one the new revisions take. Faster, while that PR waits: **A rollback → By
traffic** for api and ingest (the hold first; their previous revisions run `warn`), then merge the PR and
release the hold. Leave the ring pinned: `warn` needs it.

**Stop if** after the flip `make smoke-prod` fails, any tester on the attesting build is refused, or the
1-hour read shows `true` lines that read 2 didn't: roll back, then find out why.

**17.6 The edge: App Attest's bodies skip `sqli` and `xss`** (a PR of its own, before the PR that
enforces 1000 or 1001; `docs/work/2026-11-20-app-attest-server/edge.md` has the analysis and the exact
diff). In `infra/gcp/edge.tf`, a map `local.edge_waf_skip_paths` gives `sqli-v33-stable` and
`xss-v33-stable` the path `^/v1/app-attest/(keys|token)$`, and their rules' expressions gain
`&& !request.path.matches('…')`. The four other sets are unchanged. `tests/edge.tftest.hcl`
(`the_policy`) pins both expressions. Ideally the PR comes after a few days of `warn`, with 17.4's read 3
in its description. If sqli's 7 days are clean before `warn` has shipped, it comes first, without that
read.

```bash
git switch main && git pull
terraform -chdir=infra/gcp plan -out=edge-app-attest.tfplan
```

```text
# Step 17.6's plan: 0 to add, 1 to change, 0 to destroy.
#   ~ google_compute_security_policy.edge[0]   the rules at 1000 and 1001: match.expr.expression gains the path clause
#                                              (rule is a set: each shows as one removed and one added inside the ~)
```

**Stop if** anything else changes, or any rule but 1000 and 1001 shows a diff (priority, action and
`preview` stay unchanged).

```bash
terraform -chdir=infra/gcp apply edge-app-attest.tfplan
rm infra/gcp/edge-app-attest.tfplan
terraform -chdir=infra/gcp plan                      # No changes
```

The way back is the PR reverted (0/1/0). The rules no longer evaluate the two paths, so their preview
matches there stop being logged. Any other spelling of the path is inspected as before.

### Decision numbers before a merge (RFT-213, RFT-215)

`scripts/docs_fragments.sh check` checks decision heading and fragment formats and requires unique
decision numbers across the legacy log and decision files. The PR's `docs-guard` compares its head
with its merge base to preserve existing decision numbers and fragments, keep new entries in
fragment files, and allow unchanged fragment text to move into the legacy logs in a fold.

A PR's green check goes stale when main moves. RFT-215 runs `scripts/docs_fragments.sh check <tree>`
on the merge of each open PR with main right before a merge. To check one PR by hand:

```bash
tree=$(git merge-tree --write-tree origin/main origin/<branch>) && scripts/docs_fragments.sh check "$tree"
```

### Deploy, roll back, rotate

`deploy.yml` owns the revisions. It runs on every push to main and by hand (`workflow_dispatch`,
main only), and only while the repository variable `GCP_DEPLOY` is `on`. One run, in order:

1. `wait for ci-ok` waits for `ci.yml`'s own run on main for this commit and its `ci-ok`. A
   check of that name from any other workflow doesn't count. It polls every 30 s, for up to 95
   minutes. Red, or still missing then: the run fails and nothing is deployed. Once it is green,
   the run checks that its commit is still main's head. If it isn't, the run ends green as
   "superseded", and the newer run deploys.
2. `config.env` lints and every template renders. A `FILL_ME_IN` left stops the run here.
3. The five images, each one `linux/amd64` manifest (no provenance, no SBOM), built with the
   runner's own Docker and scanned by Trivy from a tarball (critical, with a fix; no `docker.sock`).
   Nothing has signed in yet.
4. Only when all five pass: the sign-in as `ryft-deployer` (WIF admits only this workflow, on main,
   in the environment `deploy`, on a GitHub-hosted runner), then the push of the same five images,
   tagged with the short SHA and with `<short SHA>-<run id>-<attempt>`. The second tag never moves,
   so the image a later run finds serving still names its commit.
5. `deploy/run` rendered with their digests.
6. Main's head again, just before `migrate`: a commit overtaken during the build ends green as
   "superseded" here, its images pushed and nothing rolled. The smoke authentication preflight
   validates a freshly minted token through `GET /v1/me` before `migrate` and service rollout (D282).
   Then `migrate` runs via `gcloud run jobs replace` and `execute --wait`. If either the preflight or
   migrate fails, the run stops before service rollout. Before both, the run records each service's
   serving revision. It then reads the serving api revision and proves two facts from its image,
   not from labels alone. The registry tags of the image's digest name the commits that built it,
   and these are compared with #249 (`4bca49d`), D285's change and main's last commit before D286.
   - **D286 sign-in.** Yes when the api's env has `SMOKE_OIDC_SA_EMAIL`, `SMOKE_OIDC_SA_ID`,
     `SMOKE_OIDC_AUDIENCE` and `SMOKE_USER_ID`, all as literal non-empty values; the preflight runs.
     No when it has none of the four and the image's commit is #249 or older: a dispatch runs the
     bootstrap check instead, and a push stops here ("the D286 bootstrap is pending", **The smoke
     authentication**). Anything else stops every mode as config drift, below.
   - **D285.** Yes when the revision carries the label `ryft-meal-patch=d285` and the image's
     commit contains #249. Otherwise a commit that writes the meal portion labels stops here
     (**The D285 floor**, below).

   Nothing has changed at that point. A dispatch with `-f migrate_only=true` runs `migrate` and
   stops: no smoke authentication, no rollout, no smoke, and no site.
7. `gcloud run services replace` for scoring, notify, ingest, api, in that order. Each waits until
   its new revision is ready. The startup probe is `/health/live` (`/health/ready` stays the
   uptime checks' target), so ready means the process serves, not that it reaches the database.
   Before the first `replace`, the run records each service's serving revision.
8. `make smoke-prod` always runs after the rollout, with a token it mints itself (no session file
   crosses the rollout). It catches a revision with a broken database config. If it fails, traffic
   goes back to the recorded revisions (api, ingest, notify, scoring) and the run fails: **The smoke
   authentication** below has what that leaves. One EXIT trap does every rollback. A service is
   listed before its `replace` is issued, so a failed replace, a failed smoke or any unexpected
   error sends every listed service back. That includes a failed lookup of a new revision after
   its replace, and the services after it are never replaced. No input skips this smoke.
   `migrate_only` skips the whole rollout.
   The smoke also reads the contract fields the app depends on: `goal_detail` and `focus_metrics` (`/v1/me`),
   `score.drivers` with each entry's `usual` (`/v1/days/{day}`) and `import_coverage` (`/v1/me/sync`). A missing
   field or a wrong type fails it. Look for `→ contract fields:` in the log. The smoke account syncs only steps, so
   it has no drivers, and the line says no `usual` was read. Against an api revision from before this check, main's
   script fails on `/v1/me/sync` (403); smoke a rollback that far with that revision's own commit.
   Before anything moves, the step prints "Restore by hand", one `update-traffic` command per
   service, to its log and its summary. Every gcloud call and the smoke has a deadline. The
   forward calls never run past the job's 60 minutes minus the time the four restores need (90 s
   each, plus 180 s of slack). Every restore is tried, even when one fails or times out.

Every run builds and deploys all five, whatever the merge changed, and runs `migrate` (a no-op
when no file is new). The run summary lists the tag, the digests and each service's new revision.
The site's jobs run next to these (**The site**, below). `ci.yml` only checks: since C1 it builds no
image to deploy and opens no pull request.
One deploy job runs at a time, and a newer run never cancels it. GitHub keeps one run waiting, the
newest. A run in between shows as cancelled. Nobody re-runs an old deploy run: a manual
`gh workflow run deploy.yml --ref main` deploys main's head, and that is the retry everywhere
below.

Every command here is yours. Values go through stdin, never argv.

**Before a merge.** The owner's merge runner checks and merges one PR at a time (D428). From the
`plattform` checkout, fill in the PR number and the head SHA you intend to merge. The launcher fetches
`main`, runs its checker only after reading a non-empty copy into a temporary file, and returns the
checker's exit status.

```bash
pr='<pr>' sha='<sha>'
# premerge-launcher:begin
(
  if ! git fetch origin main >/dev/null 2>&1; then
    printf '%s\n' 'premerge: could not fetch origin main' >&2
    exit 2
  fi
  if ! git cat-file -e origin/main:scripts/premerge-check.sh 2>/dev/null; then
    printf '%s\n' 'premerge: checker is missing from origin/main' >&2
    exit 2
  fi
  if ! tmpfile=$(mktemp 2>/dev/null); then
    printf '%s\n' 'premerge: could not create a temporary file for the checker' >&2
    exit 2
  fi
  trap 'rm -f "$tmpfile"' EXIT
  if ! git show origin/main:scripts/premerge-check.sh > "$tmpfile" 2>/dev/null; then
    printf '%s\n' 'premerge: could not read the checker from origin/main' >&2
    exit 2
  fi
  if [ ! -s "$tmpfile" ]; then
    printf '%s\n' 'premerge: checker on origin/main is empty' >&2
    exit 2
  fi
  bash "$tmpfile" "$pr" "$sha"
)
# premerge-launcher:end
```

The check stops if it cannot verify the PR's fetched head or if the open PR list disagrees with its head
or base. Before reporting success, it fetches `main` again. If `main` moved, it refreshes the open PR list
and reruns every check, declared and derived, once against the new SHA. It discards all results from the
earlier SHA, including the consent read. If `main` moves again, rerun the check. The runner stops on any
non-zero exit and uses `gh pr merge <pr> --match-head-commit <sha>` with the same pinned SHA.

The PR body carries exactly one block (the template has it), `none` or one step per line, each with the
owner's command under it; the check runs a fixed read-only probe per kind and only prints the `run:` text:

````markdown
```premerge
- smoke-consent 2026-12-17
  run: Supabase SQL editor of production, as postgres: scripts/sql/consent_smoke_account.sql with 2026-12-17
- secret-version anthropic-api-key 2
  run: printf '%s' "$VALUE" | gcloud secrets versions add anthropic-api-key --data-file=- --project=ryftlab-prod
- [ ] confirm App Store Connect: the subscription is Ready to Submit
  run: App Store Connect → RYFT → Subscriptions; then tick the box ([x])
```
````

Kinds: `smoke-consent <date>`, `secret-version <id> <n>` (ENABLED), `secret <id>` (the container exists),
`repo-variable <NAME> <value>`, `merged <owner>/<repo>#<n>`, `confirm <text>` (done only when ticked; only you
tick it, never an agent). At most 20 steps. The check reads only `PREMERGE_*` settings (defaults: this repository,
`ryftlab-prod`, `https://api.ryftlab.de`), never `API_URL`, `SMOKE_TOKEN` or `GCP_PROJECT` from your shell, and its
report header names the API host and the project it read. The check pins gcloud to the production Secret Manager
endpoint and the `googleapis.com` universe. It keeps `CLOUDSDK_CONFIG` and `CLOUDSDK_ACTIVE_CONFIG_NAME` for
the login and replaces other inherited `CLOUDSDK_*` settings. It checks the full resource name and requires
versions to be `ENABLED`. The expected project number comes from `GCP_PROJECT_NUMBER` in
`origin/main:deploy/run/config.env` unless `PREMERGE_GCP_PROJECT_NUMBER` is set. A missing or invalid number
blocks the secret probes.

A new `google_secret_manager_secret` must exist before its merge, including a container behind a variable that
is off in production (as in `nutrition.tf`). Apply it first, or take that PR out of the merge run and merge it
by hand after reading the check's output.
The check reads the PR body's `premerge` block and derives checks for production smoke consent, new secret
version pins and containers, and migration and decision number collisions. When consent must move, run
`scripts/sql/consent_smoke_account.sql` with the reported version in the production Supabase SQL editor as
`postgres`, then rerun the check. Merge that PR before any other PR so the deployed version matches consent.
The owner's shell needs `python3`, a signed-in `gh`, and `gcloud` signed in as an account in
`var.smoke_token_creators` with `roles/iam.serviceAccountOpenIdTokenCreator` on `ryft-smoke`. It also needs
Secret Manager metadata read access on the project, for example `roles/secretmanager.viewer`.
The deploy authentication preflight remains the second check for consent, before migration or rollout.

**The first deploy (step 8).** First the four prerequisites:

```bash
R=timkrebs/ryft-platform
git fetch origin
# 1. The config PR (step 7a) is merged: no placeholder on main.
git show origin/main:deploy/run/config.env | grep -c FILL_ME_IN          # 0
# 2. Every version deploy/run pins exists and is enabled (step 5's 1, or a pin a PR moved).
git grep -ho 'name: [a-z0-9-]*, key: "[0-9]*"' origin/main -- deploy/run/ | tr -d ',"' | sort -u |
  while read -r k s k v; do
    echo "$s $v $(gcloud secrets versions describe "$v" --secret="$s" --project=ryftlab-prod --format='value(state)')"
  done                                                                    # 11 lines, each ENABLED
# 3. The environment deploy admits main only.
gh api "repos/$R/environments/deploy" --jq '.deployment_branch_policy'   # protected_branches false, custom_branch_policies true
gh api "repos/$R/environments/deploy/deployment-branch-policies" --jq '.branch_policies[] | [.name,.type]'   # ["main","branch"], nothing else
# 4. The smoke's identity is two values in deploy/run/config.env, no secret (D286, The smoke authentication below).
git show origin/main:deploy/run/config.env | grep -c '^SMOKE_\(USER\|SA\)_ID=[^F]'        # 2 (neither is FILL_ME_IN)
gcloud iam service-accounts describe ryft-smoke@ryftlab-prod.iam.gserviceaccount.com \
  --project=ryftlab-prod --format='value(uniqueId)'                                       # equals SMOKE_SA_ID
gh secret list --env deploy -R "$R"                                                       # no SMOKE_* and no SUPABASE_ANON_KEY left
```

The deploy's smoke authentication holds no secret: see **The smoke authentication** below. Email
sign-in is off in Supabase for good, so `SMOKE_EMAIL`, `SMOKE_PASSWORD`, `SUPABASE_ANON_KEY` and a
hand-set `SMOKE_TOKEN` are not used any more; delete them from the `deploy` environment if they are still there.

"Allow administrators to bypass" stays unchecked (Settings → Environments → `deploy`). If the
environment is missing, create it as step 10a.1 creates `site`, with `deploy` in its place.

Then switch the workflow on and run it by hand. A serving api from before D286 makes a dispatch
run the bootstrap check (**The smoke authentication** below). Nothing is public before step 9, and
the post-rollout smoke always runs: on a project that has never served, it rolls traffic back to
the recorded revisions and fails, which is expected here.

```bash
gh variable set GCP_DEPLOY --body on -R "$R"
gh variable list -R "$R"                                         # GCP_DEPLOY on, no DEPLOY_HOLD_SERVICES
gh workflow run deploy.yml --ref main -R "$R"
gh run list --workflow=deploy.yml -R "$R" --limit=3              # the new run on top, workflow_dispatch
gh run watch <run id> -R "$R" --exit-status
```

It worked when `migrate` succeeded and the four services rolled (read the summary and the services
loop below; the smoke's verdict is the run's, and a rollback it triggered is in the summary). `migrate`
and the four services look like this:

```bash
EXEC=$(gcloud run jobs executions list --job=migrate --region=europe-west1 --project=ryftlab-prod \
  --sort-by=~metadata.creationTimestamp --limit=1 --format='value(metadata.name)')
gcloud run jobs executions describe "$EXEC" --region=europe-west1 --project=ryftlab-prod \
  --format='yaml(status.succeededCount,status.failedCount,status.completionTime)'   # succeededCount: 1, no failedCount
gcloud logging read "resource.type=\"cloud_run_job\" AND resource.labels.job_name=\"migrate\" AND labels.\"run.googleapis.com/execution_name\"=\"$EXEC\"" \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --order=asc --limit=200 \
  --format='value(timestamp,severity,jsonPayload.message,jsonPayload.file,jsonPayload.role,jsonPayload.err)'
for s in scoring notify ingest api; do
  gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod \
    --format='value(metadata.name,status.latestCreatedRevisionName,status.latestReadyRevisionName)'
done                                         # each line: the same revision twice, the one the run summary lists
```

`migrate`'s log, in order (`jsonPayload.message` is the message field of A's logger, design §6;
the strings are `backend/cmd/migrate` and `internal/db`'s):
- `migration applied` with its `file`, once per migration Supabase hasn't seen yet (A's among them).
- `built-ins seeded`, with the counts, on every run.
- `role password set` for `ryft_api`, `ryft_ingest`, `ryft_notify` and `ryft_scoring`, in that
  order: step 5's values. A later deploy logs `role password unchanged` for each role whose pin
  didn't move. A warning `no password given; role left unchanged` means a `DB_PASSWORD_<SVC>` is
  missing: stop.
- `schema current`, last: `migrate` is done. With no new file there is no `migration applied`
  line, so `schema current` is the only schema line ("nothing to do").

A revision that isn't ready says why here:

```bash
REV=<latestCreatedRevisionName from above>
gcloud run revisions describe "$REV" --region=europe-west1 --project=ryftlab-prod --format='yaml(status.conditions)'
gcloud logging read "resource.type=\"cloud_run_revision\" AND resource.labels.revision_name=\"$REV\" AND severity>=WARNING" \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --order=asc --limit=50 \
  --format='value(timestamp,severity,jsonPayload.message,jsonPayload.err,textPayload)'
```

**Stop if** the run fails before the push (a placeholder or a wrong shape: a config PR; the
sign-in after the scan: the WIF condition's IDs, the ref or the environment); Trivy finds a critical (nothing was
pushed: fix forward, never skip the scan); `migrate`'s execution failed or its log lacks `schema
current`; or a revision isn't ready. A failed `migrate` rolled nothing, and Cloud Run didn't
retry it (`maxRetries: 0`: a retry is a second failed owner login, which feeds Supavisor's circuit
breaker). Read its log and fix the cause. Then run
`gh workflow run deploy.yml --ref main -R "$R"` once (never a re-run of the red run). If `ECIRCUITBREAKER`
appears anywhere, wait it out (rotation step 4 below).

Until step 9's apply and certificates are done, a push to main deploys and then fails at the
smoke (and rolls traffic back). Step 9's `serve = true` merge is such a push. Set the hold (below)
before you merge it. Delete the hold once apply 2's mappings are Ready, then run `deploy.yml` by
hand (step 9 has the commands). Merge nothing else in between.

**A normal deploy** (from step 9 on). A merge to main is the deploy, in the order above. Watch it:

```bash
R=timkrebs/ryft-platform
gh run list --workflow=deploy.yml -R "$R" --limit=5
gh run watch <run id> -R "$R" --exit-status
gh run view <run id> -R "$R" --log-failed                # after a red run: the failed step
git fetch origin && git rev-parse --short=7 origin/main  # the newest deploying run's "Images (<tag>)"
```

Then run step 8's services loop (four ready revisions, the summary's), and watch "RYFT · 5xx over
2 %", "RYFT · Uptime check failing" and "RYFT · Event backlog over 15 minutes" (Monitoring →
Alerting; the dashboard RYFT · Overview) for 30 minutes. What each outcome leaves:
- Green as "superseded": nothing rolled (its images may be pushed). No failure: the newer run,
  for main's head, deploys.
- `ci-ok` red or late: nothing deployed. Red is fixed by a new commit, which deploys itself.
  Late: once ci is green on main's head, `gh workflow run deploy.yml --ref main -R "$R"`.
- Smoke auth preflight failed: migrate and rollout have not started. The message names the stage
  (gcloud, generateIdToken with its HTTP status and Google status, a claim of the minted token,
  `GET /v1/me`, or the smoke account's consent); **The smoke authentication** below says what each
  one means.
- "the D286 bootstrap is pending": a push while the serving api predates D286 (the merge of D286,
  or the first push after a traffic rollback to such a revision). Nothing changed. Follow **The
  bootstrap**, below.
- "… is not proven D285 …": **The D285 floor**, below. Nothing changed.
- "… is not proven to predate D286 … config drift, never a bootstrap": the serving api runs an image
  built after #249, but its smoke settings are missing, empty, partial or secret-backed (the message
  names each). It stops every mode, `migrate_only` too, and nothing changed. Put all four settings
  back in `deploy/run` and `config.env`, or move the api's traffic to a revision that has them
  (**A rollback**, below), then dispatch. The same message with "commit(s) none proven" on an
  api-00044-era revision means the registry no longer has that image's tags (**The D285 floor**).
- The job died during the rollout (its 60 minutes ran out, or the runner was lost) and no "Rolled
  back" section was written: run the commands under "Restore by hand" at the top of the rollout
  step's log (also in the run summary, when it was saved), api first, then check `status.traffic` as in
  **A rollback**, step 3.
- "not enough of the job's 60 minutes is left to roll out and still restore: nothing was rolled":
  the build or `migrate` took too long. The migrations are applied; dispatch again.
- `migrate` failed: nothing rolled. Read its log as in step 8.
- A revision isn't ready: Cloud Run keeps routing that service to its last ready revision
  (`latestRevision` means the latest *ready* one). The services before it run the new code, the
  ones after it the old. Fix forward or revert.
- The smoke is red: all four rolled, and every new revision was ready. With the startup probe on
  `/health/live`, a revision whose database config is broken is ready and serving: the smoke is
  what catches it. The run has already put traffic back on the recorded revisions (api, ingest,
  notify, scoring) and failed: check `status.traffic` of the four (step 8's loop, and the run's
  summary), then run `make smoke-prod` once yourself against that state (step 9's environment). The
  new revisions stay, unrouted, until the next deploy. If the recorded revisions predate D286, the
  next push stops as "bootstrap pending": dispatch (**The bootstrap**, below). If the recorded api predates
  #434, main's smoke ends with `contract, GET /v1/me/sync: the request failed` (403) although that api is
  healthy: run `make smoke-prod` from a checkout of that revision's own commit.

Merges close together are safe. A run deploys only while its commit is main's head (checked
when `ci-ok` is found and again before `migrate`), so an older commit never deploys over a newer
one. The runs in between end green as superseded, and the newest ships every merge at once.

**Stop if** the smoke fails twice (roll back); once every run has ended, the newest deploying
run's tag isn't main's tip (then `gh workflow run deploy.yml --ref main -R "$R"`); or a run failed
and you don't know why. Don't re-run to find out.

**The smoke authentication** (D286). Supabase's email sign-in is off for good, so the smoke never
signs in with a password. It is the service account `ryft-smoke@ryftlab-prod.iam.gserviceaccount.com`
(no roles of its own), and api and ingest accept a Google ID token of that account (audience
`ryft-smoke`) as the smoke user, `SMOKE_USER_ID`, and as nobody else. Both identifiers are in
`deploy/run/config.env` (`SMOKE_USER_ID`, `SMOKE_SA_ID`, neither a secret).

- **The one-time binding.** The services also require the account to be bound in the database
  (table `smoke_account`, which api and ingest may only read, and no service role may write). Bind
  it once, in the Supabase SQL editor as `postgres`, with `scripts/sql/bind_smoke_account.sql`
  (its header has the rest):

  ```bash
  git show origin/main:deploy/run/config.env | grep '^SMOKE_USER_ID='   # the UUID to bind
  # Supabase dashboard → SQL editor: paste the WHOLE file with <SMOKE_USER_ID> replaced by that UUID → Run.
  # Expect 1 row (the bound user_id and bound_at). The script refuses, and changes nothing, for an account
  # with a non-email identity, without a public.users row, or in deleted_users: stop and look.
  ```

  The script also resolves the account on its own, by its email in `auth.users`
  (`smoke@ryftapp.de`, id `671779e8-9634-4964-b3a6-4445c6ad1c5f`, in `public.users` since
  2026-10-20). It refuses unless exactly one row has that email (case-insensitive) and that
  row's id is the pasted UUID. A wrong UUID copied from `config.env` therefore stops here: "… is not
  the account with the email smoke@ryftapp.de (that is <id>)". Then fix `SMOKE_USER_ID` in a config
  PR, not the SQL. (`smoke@ryftlab.de`, created 2026-11-26 and never used, is not the smoke account:
  #250 first named it and its bind was refused, "not in public.users".)

  The email lives in one named constant per language: `v_email` in each of the two SQL files
  (`bind_smoke_account.sql`, `consent_smoke_account.sql`; each is pasted alone, so neither can import
  the other) and `smokeEmail` in `backend/internal/db/migrate_smoke_test.go`, whose tests fail unless
  both files carry exactly that value. To move the smoke account to another address, change all three
  in one PR.

  Until the row exists, every smoke request is refused `401 smoke_unbound`, the preflight and the
  post-rollout smoke included. The migration creates the table, so the bind comes after a `migrate`
  and before the first rollout: **The bootstrap**, below.
- **The smoke account's consent.** A smoke token never writes consent: `POST` and `DELETE
  /v1/me/consent` are `403 smoke_route`. Consent is a person's act, and a machine credential neither
  gives nor withdraws it. So the smoke no longer probes the consent gate (it reports `not probed`),
  and `SMOKE_EXPECT_GATES=on` checks the invite gate only. The consent gate is an exact match: the
  account's newest unrevoked consent must equal the serving revision's `PRIVACY_POLICY_VERSION`, or
  the smoke sync gets `403 consent_required`. So the preflight (before migrate, against the commit's
  `config.env`) and the smoke fail, with the operator's hint, when the account has no unrevoked
  consent ("the smoke account has no consent for <version>: record it with
  scripts/sql/consent_smoke_account.sql") and when its consent is for any other version ("the smoke
  account's consent is for <old>, the commit being deployed asks for <new> … run
  scripts/sql/consent_smoke_account.sql with <new>"). A failed preflight changes nothing; a failed
  post-rollout smoke rolls the deploy back. The script makes the version you give the account's only
  current consent: it revokes the account's other unrevoked rows and adds one for that version
  (the smoke account is synthetic, D286; nobody's consent is withdrawn). Run it in the SQL editor
  as `postgres`, replacing `<PRIVACY_POLICY_VERSION>` with `YYYY-MM-DD`, pasting the whole file.
  Expect `1 row`: that `policy_version`, `revoked_at` empty, `app_version` `operator-sql`. It acts
  only on the bound account, re-checks its email, and a rerun changes nothing.
  - **Forward**, for a PR that moves `PRIVACY_POLICY_VERSION`: run it with the NEW version right
    before the merge, and merge nothing else in between. Until the new revision serves, the old one
    refuses the smoke sync (its gate sees a consent for a version it does not serve), so a push that
    deploys something else in that window fails its smoke and rolls back.
  - **Back**, after a rollback or a revert of that merge (the old revision serves the old version):
    run it with the OLD version. The old version becomes current again as a new row and the newer one
    is revoked. Until then every smoke against the old revision fails.
- **What a smoke token can reach.** Only the routes `smoke_prod.sh` calls with it. Anything else is
  `403 smoke_route` (`DELETE /v1/me`, consent, export, merge, train import, nutrition, the admin
  routes), and an unbound or missing account is `401 smoke_unbound`. If a new smoke step calls a
  route, add it to the api's or ingest's smoke allowlist in the same PR.
- **Where it is sent.** `scripts/lib/smoke_auth.py` mints and sends a Google smoke token only when
  `API_URL` is exactly `https://api.ryftlab.de` and `INGEST_URL` exactly `https://ingest.ryftlab.de`
  (scheme and host in any case, no port or `:443`, no path). A lookalike host, another port, `http`
  or a path is refused before gcloud or any request, for `SMOKE_TOKEN` and a session file too. For
  any other remote target (a staging copy), `SMOKE_TOKEN` must be a Supabase access JWT whose `sub`
  is `SMOKE_USER_ID`.
- **In `deploy.yml`**, the preflight (step 6) and `make smoke-prod` (step 8) run as `ryft-deployer`,
  which holds `roles/iam.serviceAccountOpenIdTokenCreator` on `ryft-smoke`. `scripts/lib/smoke_auth.py`
  takes the runner's access token from `gcloud auth print-access-token`, asks iamcredentials for the
  ID token (`generateIdToken`, `includeEmail: true`), checks its claims (issuer Google, audience,
  email and its verification, `sub` == `SMOKE_SA_ID`, expiry at most 3700 s ahead) before any API
  call, and requires `GET /v1/me` to return `SMOKE_USER_ID`. The preflight keeps nothing: the smoke
  after the rollout mints its own token (one hour at most), so no session file crosses the rollout
  (`SMOKE_AUTH_FILE` still works for `run` when set, for compatibility). No repository or environment
  secret is involved.
- **From your shell**, `gcloud auth login` once. Your account needs
  `roles/iam.serviceAccountOpenIdTokenCreator` on `ryft-smoke` (list it in Terraform's
  `smoke_token_creators`; the user's apply). Then `make smoke-prod` mints by itself through the helper.
  Don't use `gcloud auth print-identity-token --impersonate-service-account`: it asks for an access
  token first (`generateAccessToken`), which needs `roles/iam.serviceAccountTokenCreator`, and the
  smoke account is granted only the OpenID one. For a token by hand, the helper mints it the same
  way (gcloud access token, then `generateIdToken`), runs the same claim checks, prints nothing and
  writes only the token to a new `0600` file:

  ```bash
  d=$(mktemp -d); python3 -I scripts/lib/smoke_auth.py mint "$d/token"   # the file must not exist yet
  TOKEN=$(cat "$d/token"); rm -rf "$d"
  printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -fsS -H @- https://api.ryftlab.de/v1/me | jq .id   # SMOKE_USER_ID
  unset TOKEN
  ```

  `SMOKE_TOKEN` (`SMOKE_TOKEN=$(cat "$d/token") make smoke-prod`, then `rm` the file, or a Supabase
  access JWT whose `sub` is `SMOKE_USER_ID`) skips the minting for `make smoke-prod`.
- **Failures**, as the script prints them (never a token or a response body): `gcloud auth
  print-access-token gave no access token`: run `gcloud auth login`. `generateIdToken … HTTP 403
  (PERMISSION_DENIED)`: the caller lacks the role on `ryft-smoke`, or `ryft-smoke` is disabled (the
  revocation below). `… HTTP 404 (NOT_FOUND)`: the account is gone. `minted token has the wrong
  subject (SMOKE_SA_ID)`: `SMOKE_SA_ID` isn't `ryft-smoke`'s unique ID (it changes if the account
  is deleted and created again: `terraform output -raw smoke_sa_unique_id`, then a config PR).
  `SMOKE_USER_ID is still FILL_ME_IN`: the config PR isn't merged. `GET /v1/me returned HTTP 401`:
  the running api doesn't accept the token (a revision from before D286, **The bootstrap** below;
  `SMOKE_OIDC_*` missing from its revision; or the account isn't bound: `smoke_unbound`, the
  binding above). `HTTP 403`: `smoke_route`, the smoke called a route that isn't on the allowlist.
  `HTTP 503`: the smoke's Google keys aren't loaded yet (`smoke_jwks_unavailable`) or the database
  is down: retry after a minute. `no smoke token is minted for this target` / `a Google smoke token
  is only used against …`: `API_URL`/`INGEST_URL` isn't the canonical pair, above.
- **Rotate: nothing.** Google signs and rotates the keys, and every token is minted for one run and
  expires within the hour. There is no password, key or secret to replace.
- **Revoke.** Remove the IAM binding (`roles/iam.serviceAccountOpenIdTokenCreator` on `ryft-smoke`
  for the one member, in Terraform: the user's apply) and nobody can mint a token any more. To stop
  at once, disable the account: `gcloud iam service-accounts disable ryft-smoke@ryftlab-prod.iam.gserviceaccount.com
  --project=ryftlab-prod` (a hand change to the production identity, yours; Terraform's next apply
  puts it back unless you set the account disabled there). Tokens already minted work until they
  expire (an hour), and only as the smoke account. Emptying `SMOKE_OIDC_*` in the templates turns
  the route off in the services (a deploy).
- **The bootstrap: the first deploy after D286's merge.** The serving api doesn't know the Google
  token. The deploy reads that from the serving revision, not from an input: none of the four smoke
  settings in its env, and an image whose registry tag names #249 or an older commit. api-00044-5lh
  is 3ceca58's image. The push run of the merge stops before `migrate`: "the D286 bootstrap is pending:
  dispatch with migrate_only, bind the smoke account (scripts/sql/bind_smoke_account.sql), then
  dispatch". Nothing changed. Then:

  ```bash
  gh workflow run deploy.yml --ref main -f migrate_only=true -R "$R"   # migrate only: no smoke auth, no rollout
  gh run watch <run id> -R "$R" --exit-status                           # green; notice "migrate_only: …"
  # Supabase SQL editor as postgres: scripts/sql/bind_smoke_account.sql (The one-time binding, above) → 1 row
  # Same editor: the bound account's consent. Expect 1 row, revoked_at empty (no row: consent_smoke_account.sql, above)
  #   select policy_version, revoked_at from public.consents where kind = 'health_processing' and revoked_at is null
  #     and user_id = (select user_id from public.smoke_account) order by granted_at desc limit 1;
  gh workflow run deploy.yml --ref main -R "$R"                         # the checked deploy
  gh run watch <run id> -R "$R" --exit-status                           # green
  ```

  The checked dispatch runs `scripts/smoke_prod.sh --auth-bootstrap` in place of the preflight,
  because the serving api still predates D286. It mints the token (the IAM binding works), checks
  the claims, and requires `GET /v1/me` on the running api to answer 401. Then `migrate` (nothing
  new), the rollout, and the post-rollout smoke with a fresh token, now bound. If the smoke fails,
  the traffic goes back and the run fails. From then on the serving api has the D286 sign-in, and
  every run uses the preflight by itself. No input switches it back.
- **After a rollback to a revision from before D286.** (The deploy's own rollback, or **A rollback**
  below by hand.) The next push stops as "bootstrap pending". Dispatch `gh workflow run deploy.yml
  --ref main -R "$R"`: the binding is already there, so no migrate-only run is needed. A rollback
  to a D286 or later revision needs nothing special.
- **Replacing the smoke account** *(untested; normal operation never re-creates it)*. Every run's
  preflight requires the serving api to map the token to the commit's `SMOKE_USER_ID`. The api maps
  it to its own `SMOKE_USER_ID`, which must also be the bound account. Only a rollout changes the
  api's value, and a rollout needs that preflight first. So a config PR with the new UUID stops at
  the preflight ("did not identify the expected smoke account" or `401 smoke_unbound`). Nothing
  changes, and `migrate_only` alone doesn't help, because it rolls nothing. The way through:
  1. The new account: `smoke@ryftapp.de` (change the old account's email or delete it first),
     email identity only, with its `public.users` row (the bind script's check 3).
  2. The config PR with `SMOKE_USER_ID=<new>` merges. Its push run stops at the preflight, and
     nothing changes. If the commit carries migrations: `gh workflow run deploy.yml --ref main -f
     migrate_only=true -R "$R"`.
  3. Rebind: `scripts/sql/bind_smoke_account.sql` with `v_rebind` true and the new UUID (expect 1
     row), then its consent with `scripts/sql/consent_smoke_account.sql`. From here until step 4,
     smoke tokens get `401 smoke_unbound`. No user is affected.
  4. api and ingest onto the new UUID, by hand (a production change, yours: the same image, so the
     D285 and D286 proofs still hold):

     ```bash
     for S in api ingest; do
       gcloud run services update "$S" --update-env-vars=SMOKE_USER_ID=<new> --region=europe-west1 --project=ryftlab-prod
       gcloud run services describe "$S" --region=europe-west1 --project=ryftlab-prod --format='yaml(status.traffic)'   # 100 on the new revision
     done
     make smoke-prod                                   # from main's checkout: config.env has the new UUID
     gh workflow run deploy.yml --ref main -R "$R"     # the preflight passes; a normal rollout
     ```

  To back out, rebind the old account (`v_rebind`) and set the old UUID the same way.

**The D285 floor.** An api from before D285 (api-00044-5lh and older) PATCHes a meal by deleting
and reinserting its items, which erases `portion_label_snapshot` and `portion_short_label_snapshot`.
Every api built since #250 carries the revision label `ryft-meal-patch=d285` (`deploy/run/api.yaml`;
`check_cloudrun.py` requires it). A label can outlive its image, though (a hand `gcloud run services
update --image` keeps it). So the deploy also requires the serving image to be built from a commit
that contains #249 (`4bca49d`), as the registry tags of its digest show. The serving api is the
automatic rollback's target, and the deploy refuses before `migrate`, in every mode, when that api
isn't proven D285 and the commit writes those columns. The test is a `git grep` of `backend/` without
tests and without 0053/0054, and a failed grep counts as a writer. The error: "the serving api <rev>
is not proven D285 (label ryft-meal-patch=d285: <yes|no>; image <digest>, commit(s) <sha…|none
proven>; …) and this commit writes the meal portion labels (<file>) … Nothing was changed." The grep
errs on the safe side: a `testdata/` fixture or a read-only query that names the columns counts as a
writer too.
The proof lasts as long as the image's tags. The registry deletes every version older than 30
days unless it is one of the 5 newest (`infra/gcp/registry.tf`). An api left serving that long
past five newer builds loses its proof, and then its image too, so new instances can't pull it. Deploy
before that happens. A tag list that can't be read is a warning, and the floor then refuses a writer.
So the snapshot writer (#248) ships only once a labelled api serves, as D285 orders. Fix: deploy a
commit without the writer first (or revert it), then this one. Never move traffic by hand to an
unlabelled api once the labels hold data.

**A rollback.** There are two ways. Moving traffic takes seconds and builds nothing. A revert
ships the old code through a normal deploy. Migrations are additive and stay either way: the older
code runs on the newer schema (**Lockouts and rolling back across releases**, no down-migrations).

For goal profiles (D381), clients currently send neither `If-Match` nor `If-None-Match`. The app adopts them
with CB12. Keep the 0102 column, default and trigger on rollback so settings writes rotate versions under any
API revision. Revisions before #333 ignore `If-Match` on `DELETE`. Once clients rely on conditional writes, use
#333's merge or a later revision as the rollback target for the goal-profile API.

By traffic:
1. Set the hold first (below), and let a running deploy end. Every `deploy/run/<svc>.yaml` sends
   all traffic to the latest revision, so without the hold the next push to main (any merge) or
   run by hand deploys and undoes the rollback.
2. Find the previous ready revision. The summary of the run that deployed before the bad one
   names it. Or:

   ```bash
   S=api                                                 # the service to roll back
   gcloud run services describe "$S" --region=europe-west1 --project=ryftlab-prod \
     --format='value(status.latestReadyRevisionName)'    # the bad one
   gcloud run revisions list --service="$S" --region=europe-west1 --project=ryftlab-prod \
     --sort-by=~metadata.creationTimestamp --limit=5     # newest first; a check mark is ready, ACTIVE yes has traffic
   REV=<the ready revision before the bad one>
   gcloud run revisions describe "$REV" --region=europe-west1 --project=ryftlab-prod \
     --format='yaml(status.conditions,spec.containers[0].env)'   # Ready True; the secret versions it reads
   ```

3. Before moving API traffic, read the persisted Plus cutover and run the guard in
   [App Store release cutover](#app-store-release-cutover). After cutover, the target requires literal
   `PLUS_SANDBOX=allowlist` and `PLUS_SANDBOX_SCHEMA=testers`. If the guard fails, keep the current
   API traffic in place.
   Move the traffic, and check it:

   ```bash
   gcloud run services update-traffic "$S" --to-revisions="$REV=100" --region=europe-west1 --project=ryftlab-prod
   gcloud run services describe "$S" --region=europe-west1 --project=ryftlab-prod --format='yaml(status.traffic)'   # percent: 100 on $REV
   ```

   For more than one service, go api, ingest, notify, scoring: the deploy's order reversed.
4. From the repository root, sign in with `gcloud auth login` once. Your account needs
   `roles/iam.serviceAccountOpenIdTokenCreator` on `ryft-smoke` (see **The smoke authentication**).
   Use the production hosts and let the smoke helper mint the token as it does in `deploy.yml`.

   ```bash
   (
     unset SMOKE_AUTH_FILE SMOKE_TOKEN ADMIN_API_KEY
     API_URL=https://api.ryftlab.de INGEST_URL=https://ingest.ryftlab.de make smoke-prod
   )
   ```

   Pass when the last line starts with `✓ smoke-prod:`. A revision from before D286
   (api-00044 or older) rejects the smoke token (`GET /v1/me returned HTTP 401`): that is expected,
   not a failed rollback. The next push then stops as "bootstrap pending": dispatch
   `gh workflow run deploy.yml --ref main -R "$R"` (it runs the bootstrap check by itself, **The smoke
   authentication**), and its post-rollout smoke runs as always. Once #248 has written meal labels,
   don't roll the api back to such a revision at all (**The D285 floor**). An api revision from before
   #434 refuses `GET /v1/me/sync` to the smoke token (403, `contract, GET /v1/me/sync: the request failed`):
   that is expected too. Run the smoke from a checkout of that revision's own commit.
5. Merge the fix or the revert. With the hold set, nothing deploys. Delete the hold and run
   `deploy.yml` by hand. That deploy ends the traffic pin.

By revert:

```bash
git fetch origin && git switch -c fix/revert-<sha> origin/main
git revert --no-edit <sha>                               # main's commits are squash merges: one parent
git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
```

Its merge deploys the old code to all four services and ends any traffic pin. With a hold set,
delete it, then run `gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform`. A reverted
migration stays applied (`schema_migrations` keeps its number). Re-land it unchanged, or fix it in
a new migration.

**Stop if** `$REV` isn't Ready; a version it pins is disabled (enable it, or revert instead);
`$REV`'s `PGPASSWORD` version differs from the latest revision's (a rotation lies between: revert
instead, because the role has the new password, `$REV` logs in with the old one, and the breaker
trips for the whole role); or the smoke still fails on `$REV` (the cause isn't the code: the
database, Supabase, Pub/Sub).

For Train progression (D349, D352), roll forward; don't roll back past #305 (`e894ffc`). That older revision
compares every attempt with the unrounded target and deloads 10 % off it. Sessions started while it runs are shown
targets under that rule, but once #305 or later is back they replay under the shown rule: the 0092 cutoff
(`plans.progression_as_shown_from`) is one instant per plan and stays where 0092 put it (a plan created in the window
has `-infinity`). Those plans' next targets can then move by up to one 2.5 kg step, or a deload can come one miss
early or late. Don't move the cutoff to cover the window: it is plan-wide, so it would reclassify the plan's attempts
from before the window too, and move targets the user has already been served. This runbook has no repair for it: a
rollback past #305 is the owner's decision. Write down the window (`<start>` and `<end>`, ISO 8601 UTC) and tell the
owner. Replaying the window correctly needs a separate record of rollback intervals that the replay reads, and
nothing records them yet. Once the app sends `shown_target_kg`, also never roll back past RFT-188: an older API
rejects the unknown field with `400` on `PUT /v1/sessions/{id}`. The replay stores the field but doesn't use it yet
(D352).

**The hold.** It replaces D175's hold on EKS:

```bash
gh variable set DEPLOY_HOLD_SERVICES --body '#<issue>' -R timkrebs/ryft-platform   # the reason: an issue number, nothing else
gh variable list -R timkrebs/ryft-platform                                         # DEPLOY_HOLD_SERVICES #<issue>
```

While it is set, no run builds or deploys a service, by push or by hand. `wait for ci-ok` runs as
always, and a red `ci-ok` still fails the run. `held` is green, with the notice
"DEPLOY_HOLD_SERVICES is set (#<issue>): no service was built or deployed (the site has its own
switch, SITE_DEPLOY)" and "Deploy held" in the summary. `deploy` is skipped. The site isn't held: its jobs run as always
(**The site**, below), with one exception while the hold is set. `site` refuses a deploy that moves
`PRIVACY_POLICY_VERSION`, and any deploy while the live release's commit is unknown; a run by hand
is refused too. To stop the site too, set `SITE_DEPLOY` off. The reason
shows in every run, so keep it to the issue number. Merges pile up on main. Nothing tracks the
hold's age (the old deploy watch is gone, C1), so write the release into the issue. To release it:

```bash
gh variable delete DEPLOY_HOLD_SERVICES -R timkrebs/ryft-platform
gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform     # smoke on: main's tip, every held merge at once
```

Deleting the variable deploys nothing by itself.

**Stop if** `gh variable list` doesn't show the variable as you set it. A misspelt or empty one
holds nothing.

**A database password rotation** (design §4). `migrate` sets every role's password from its
`DB_PASSWORD_<SVC>` on every run, so both pins move in one commit.

1. Add version N+1. Nothing reads it yet.

   ```bash
   S=api                                                 # api, ingest, scoring or notify
   gcloud secrets versions list "db-password-$S" --project=ryftlab-prod --format='value(name.basename(),state)'   # N ENABLED on top
   openssl rand -base64 32 | tr -d '\n' | gcloud secrets versions add "db-password-$S" --project=ryftlab-prod --data-file=-
   #                                                       Created version [N+1] of the secret [db-password-<svc>].
   ```

2. One PR moves both pins:

   ```bash
   git fetch origin && git switch -c "chore/rotate-db-password-$S" origin/main
   scripts/rotate_db_password.sh "$S" <N+1>
   gcloud secrets versions describe <N+1> --secret="db-password-$S" --project=ryftlab-prod --format='value(state)'   # ENABLED
   make cloudrun-check
   git diff --stat                                       # deploy/run/$S.yaml and deploy/run/migrate.yaml, one line each
   git commit -am "deploy: db-password-$S at version <N+1>"
   git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
   ```

   CI's `manifests` job runs `make cloudrun-check`, which fails when the two pins differ.
3. Merge outside the testers' hours. The deploy's `migrate` sets `ryft_<svc>` to N+1, then the
   service rolls onto it. In between, its old instances keep their open connections but can't open
   new ones. scoring rolls first and api last, so api's gap spans three rollouts. Check:

   ```bash
   gcloud logging read 'resource.type="cloud_run_job" AND resource.labels.job_name="migrate" AND jsonPayload.message:"role password"' \
     --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1h \
     --format='value(timestamp,jsonPayload.message,jsonPayload.role)'   # set for ryft_<svc>, unchanged for the other three
   gcloud run services describe "$S" --region=europe-west1 --project=ryftlab-prod --format=json \
     | jq -r '.spec.template.spec.containers[0].env[] | select(.name == "PGPASSWORD") | .valueFrom.secretKeyRef.key'   # N+1
   ```

4. If `ECIRCUITBREAKER` appears, wait at least two minutes. Supavisor's breaker trips for the
   whole role. Never re-run the deploy, `migrate` or a login in a loop.

   ```bash
   gcloud logging read "resource.type=\"cloud_run_revision\" AND resource.labels.service_name=\"$S\" AND \"ECIRCUITBREAKER\"" \
     --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=30m --limit=5 \
     --format='value(timestamp,resource.labels.revision_name)'
   ```

   Then find the login that fails (a revision still pinned at N gets traffic: `yaml(status.traffic)`),
   and check Supabase → Database → Settings → Network Bans.
5. After a day, with all traffic on the latest revision, disable N:

   ```bash
   gcloud run services describe "$S" --region=europe-west1 --project=ryftlab-prod --format='yaml(status.traffic)'   # latestRevision: true, percent: 100
   gcloud secrets versions disable <N> --secret="db-password-$S" --project=ryftlab-prod
   gcloud secrets versions list "db-password-$S" --project=ryftlab-prod --format='value(name.basename(),state)'   # N+1 ENABLED, N DISABLED
   ```

To undo a rotation, run `gcloud secrets versions enable <N> --secret="db-password-$S"
--project=ryftlab-prod`, then `scripts/rotate_db_password.sh "$S" <N>`, and open the same kind of
PR. Never move traffic back across a rotation.

**Stop if** `make cloudrun-check` fails; the diff holds more than the two lines; `migrate` doesn't
log `role password set` for `ryft_<svc>`; or `ECIRCUITBREAKER` appears (step 4).

**Another secret's pin.** The same move, without `migrate`. For example, `admin-api-key`:

```bash
# A new value from 1Password's generator (item "RYFT ADMIN_API_KEY"), copied:
pbpaste | gcloud secrets versions add admin-api-key --project=ryftlab-prod --data-file=-   # Created version [N+1]
pbcopy < /dev/null
git fetch origin && git switch -c chore/rotate-admin-api-key origin/main
git grep -n 'name: admin-api-key,' -- deploy/run/        # every pin: api.yaml only; set its key "N" to "N+1" by hand
make cloudrun-check
git commit -am "deploy: admin-api-key at version <N+1>"
git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
```

The merge's deploy rolls api onto N+1. `migrate` doesn't read it. The old key works until api's
new revision serves. After a day, disable N as in step 5.
- `supabase-secret-key` moves the same way (api only). `otlp-token` is pinned nowhere since D236
  (step 11.6 removes it): never rotate it.
- A new `.p8` comes with a new key ID. Change `APPLE_KEY_ID` or `APNS_KEY_ID` in `config.env` in
  the same commit.
- `db-password-owner` is `migrate`'s own login, pinned by hand in `migrate.yaml`. Set the hold,
  reset the password in Supabase (Database → Settings), add the version, merge the pin, then delete
  the hold and run `deploy.yml` by hand. After a day, disable the old version as in step 5.
- Never rotate `data-key`. A new value leaves every sealed Apple token undecryptable (D211).

**Stop if** `git grep` shows a pin you didn't move, or `make cloudrun-check` fails.

**PostHog's project key (D231), once.** `GET /v1/config` serves the app's analytics target from
the api's `POSTHOG_PROJECT_KEY`; without it, `analytics` is `null` and the app sends nothing. The
secret `posthog-project-key` (api only) comes with `infra/gcp`. Its pin in `api.yaml` follows its
first version, never the other way round: a revision that reads a missing version doesn't start, and
the deploy goes red at api. In this order:

1. The container and its accessor:

   ```bash
   terraform -chdir=infra/gcp plan -out=posthog.tfplan
   # Plan: 2 to add, 0 to change, 0 to destroy:
   #   google_secret_manager_secret.this["posthog-project-key"]
   #   google_secret_manager_secret_iam_binding.accessor["posthog-project-key"]   (members: ryft-api only)
   terraform -chdir=infra/gcp apply posthog.tfplan
   rm infra/gcp/posthog.tfplan
   ```

2. The value: PostHog (EU Cloud) → Project settings → **Project API key** (`phc_…`), copied. Never a
   personal API key (`phx_…`): the api refuses to start with one. In the same settings, check that
   **Discard client IP data** is on (no IP, D231).

   ```bash
   put() { read -rs "?Value for $1: " V; echo; printf '%s' "$V" | gcloud secrets versions add "$1" --project=ryftlab-prod --data-file=-; unset V; }
   put posthog-project-key                                   # Created version [1] of the secret [posthog-project-key]
   pbcopy < /dev/null                                        # clear the clipboard you pasted from
   gcloud secrets versions list posthog-project-key --project=ryftlab-prod --format='value(name.basename(),state)'   # 1 ENABLED
   ```

3. The pin, a PR of one line. If `put` printed another number than 1, pin that one.

   ```bash
   git fetch origin && git switch -c deploy/posthog-pin origin/main
   # deploy/run/api.yaml: right after the PUSH_SA_ID line, with its indentation, add
   #   - { name: POSTHOG_PROJECT_KEY, valueFrom: { secretKeyRef: { name: posthog-project-key, key: "1" } } }
   make cloudrun-check
   bash scripts/tests/check_cloudrun_test.sh                 # CI's smoke job runs it on a deploy/run change
   git commit -am "deploy: posthog-project-key at version 1"
   git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
   ```

   Its merge's deploy is the first that reads the key. Then:

   ```bash
   gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND jsonPayload.message="analytics"' \
     --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1h --limit=1 \
     --format='value(timestamp,jsonPayload.configured)'      # True
   # The service's template pins the version, so every new revision gets it (names only, never the
   # value; after a rollback the serving revision can be an older one, which /v1/config below shows):
   gcloud run services describe api --region=europe-west1 --project=ryftlab-prod --format=json \
     | jq -c '.spec.template.spec.containers[0].env[] | select(.name == "POSTHOG_PROJECT_KEY") | .valueFrom.secretKeyRef'   # {"key":"1","name":"posthog-project-key"}
   # GET /v1/config as the smoke user. It prints the shape of `analytics`: the host, the key's
   # prefix and its length, never the key. The token (a Google ID token of ryft-smoke, D286) goes through stdin.
   d=$(mktemp -d); python3 -I scripts/lib/smoke_auth.py mint "$d/token" && TOKEN=$(cat "$d/token"); rm -rf "$d"
   printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -fsS -H @- https://api.ryftlab.de/v1/config \
     | jq -c '.analytics | if . == null then "null" else {host, key: (.project_key | .[0:4] + "… " + (length | tostring) + " chars")} end'
   #   {"host":"https://eu.i.posthog.com","key":"phc_… <n> chars"}; "null" means the revision has no key
   unset TOKEN
   ```

A new key moves as **Another secret's pin** above (api only). To turn analytics off at once, use the
flag (Feature flags): the app stops at its next config, within six hours, at its next launch sooner.
Removing the pin turns `analytics` to `null` with the next deploy.

**Stop if** the plan holds anything else; the key you copied starts with `phx_` or `phs_`; PostHog's
**Discard client IP data** is off (the only thing that keeps the IP out, D231); or the api's new
revision doesn't become ready (the old one keeps serving; `gcloud run revisions list --service=api
--region=europe-west1 --project=ryftlab-prod`).

**Deploys off.**

```bash
gh variable set GCP_DEPLOY --body off -R timkrebs/ryft-platform    # anything but on
gh variable list -R timkrebs/ryft-platform
```

Every job's `if` is then false. A push run shows its jobs skipped and builds nothing. Cloud Run
keeps serving the last revisions: this is no stop (for that, see **The €20 stop line**). A run that
had already started may still deploy. Cancel it only while it is in `wait for ci-ok`
(`gh run cancel <run id> -R timkrebs/ryft-platform`). Once its `deploy` job runs, let it end:
`migrate` and the rollouts go on in Cloud Run either way. Switched back `on`, nothing deploys until
a merge or a run by hand. For a pause, use the hold instead: its runs say why.

**Stop if** a push run after the switch has a `deploy` job that ran.

**The site** (design §8, C1). `deploy.yml` also ships `web/` to Firebase Hosting in the project
`ryftlab-site`. The repository variable `SITE_DEPLOY` switches it, separately from the services'
hold; runbook step 10 sets it to `on`. Its jobs, in every run:
- `site-off`: when `SITE_DEPLOY` isn't `on`. A notice ("SITE_DEPLOY is not on") and "Site off" in
  the summary. Nothing is built or deployed, and the run stays green.
- `site-build`: `npm ci`, `npm run build` (the export in `web/out`, `web/firebase.json`, the brand
  check), then `SUPPORT_EMAIL` on `/beta`. It has no token and no environment. It hands `web/out`
  and `web/firebase.json` on as the artifact `site`, kept for a day. Without `SUPPORT_EMAIL` it
  stops: `gh variable set SUPPORT_EMAIL`, then run `deploy.yml` by hand.
- `site`: environment `site` (main only, no secrets). It checks main's tip first, as `deploy` does:
  superseded, it ends green and deploys nothing. Then it signs in as `site-deployer@ryftlab-site`
  (WIF, the same pool as `ryft-deployer` but the `site` principal set, which only `site-deployer`
  binds; D233). It deploys when `web/` differs from the commit of the live release (the
  release's message is `web <sha>`), on every run by hand, and when the live release can't be read
  or names no commit of main's history. Otherwise "Site unchanged: the live site is `<sha>`".
  - **The hold:** while `DEPLOY_HOLD_SERVICES` is set, `site` refuses ("site held", red) a deploy
    that moves `PRIVACY_POLICY_VERSION` (`deploy/run/config.env` at the live release's commit
    against main's). It also refuses every deploy while that commit is unknown, a run by hand
    included. Otherwise `/privacy` could show a version the held api doesn't ask for. Lift the hold,
    then `gh workflow run deploy.yml --ref main`: both ship.
  - **The deploy:** `firebase deploy --only hosting --message "web <sha>"` with the firebase-tools
    of `web/.firebase-tools-version`. It runs from `site-build`'s artifact, unpacked beside the
    checkout. The artifact must hold `firebase.json` and `out/` and nothing else, with no links.
  - **The live check:** `web/scripts/check-hosting.mjs` against `https://ryftlab.de` only (`www` is
    Framer's, D463) with `PRIVACY_POLICY_VERSION` from `deploy/run/config.env`. It runs
    `web-e2e`'s assertions with production's expectations (`web-e2e` passes `--emulator`; the two
    differ on the admin redirects and on `//`, web D21), on every run from main's tip, deployed or
    unchanged.

A run by hand always deploys the site, except while the services are held (**The hold**, above). Use
one after `SUPPORT_EMAIL`, `TESTFLIGHT_URL` or `BETA_OPEN` changed,
because those aren't in `web/`. The beta pages and `/open` show the join steps and the TestFlight
button only when the build has both `BETA_OPEN=1` and `TESTFLIGHT_URL` (web D27); either alone keeps
the pre-launch page. It also builds and deploys the five services from main's tip.
`ci.yml` doesn't check the site again for a variable, so start a manual ci run before it:
`gh workflow run ci.yml --ref main -R timkrebs/ryft-platform`. That run executes every check.
Start `deploy.yml` only once that run is green. A red one doesn't stop later pushes from skipping the web
jobs.

**What CI checks on main (D243).** A push to main runs every check of `ci.yml`, with one
exception: `web-checks` and `web-e2e` run only when the web paths changed since main's last green
commit. That's the newest commit whose `ci` run, from a push or by hand, is green. The web paths
are `ci.yml`'s `web` filter: `web/**`, `docs/SCORING.md`, `ci.yml`, `.githooks/**`,
`scripts/check_bytes.sh` and `scripts/lib/charpolicy.py`. `manifests` checks main's commit message
against the brand denylist on every push.
- Not since the parent. A red web commit followed by a non-web commit would otherwise ship the red
  `web/` through `site`.
- When the web jobs are skipped, the `changes` job's step "The web paths since main's last green
  commit" shows the notice **web checks skipped**, with the base commit and its run. Both web jobs
  show as skipped, and `ci-ok` is green.
- They run anyway when the lookup or the compare fails, when no run is green, when the base isn't
  an ancestor, or when 300 or more files changed. The step's log says why.
- When `web-e2e` fails on a web commit (a Lighthouse flake), re-run the failed jobs:
  `gh run rerun <run id> --failed -R timkrebs/ryft-platform`. Until a run is green, every later
  push to main runs the web jobs again, because the web paths still differ from the last green
  commit.

```bash
gh variable set SITE_DEPLOY --body on -R timkrebs/ryft-platform     # runbook step 10
gh variable set SITE_DEPLOY --body off -R timkrebs/ryft-platform    # anything but on: only site-off runs
# The live release (you own ryftlab-site; the token goes through stdin):
{ printf 'Authorization: Bearer '; gcloud auth print-access-token; } | curl -fsS -H @- \
  https://firebasehosting.googleapis.com/v1beta1/sites/ryftlab-site/channels/live | jq -r '.release.message, .release.releaseTime'   # web <sha>, when
```

What each outcome leaves:
- `firebase deploy` failed: the run is red, and the live release is still the old one. Hosting
  releases a version only once all of it is uploaded. Read the step's log. A missing permission
  gets only that role (runbook step 10). Then `gh workflow run deploy.yml --ref main`.
- The live check is red: the **new** release is live. Look at the step's findings. If the site is
  broken, roll back.

**A site rollback.** The console's release history takes seconds and builds nothing:
1. `gh variable set SITE_DEPLOY --body off`. With the switch on, the next run compares main's
   `web/` with whatever the rolled-back release's message names, or finds none, and deploys main's
   `web/` over the rollback *(the message a console rollback carries is unchecked)*.
2. Firebase console → `ryftlab-site` → Hosting → Release history → the release before the bad one
   → Roll back.
3. Check the pages (runbook step 10's checks).
4. Open the revert (as for the services, above) and merge it **with `SITE_DEPLOY` still off**. With
   it on, a merge landing before the revert would deploy the bad `web/` again. Its run deploys the
   services (unchanged) and says "Site off".
5. `gh variable set SITE_DEPLOY --body on -R timkrebs/ryft-platform`, then
   `gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform`. A run by hand always deploys,
   so this one deploys the reverted `web/` (and the services again) and runs the live check.

**Stop if** the live check fails twice on the same release on a header, a page, a redirect, the
AASA or the policy version: roll back. A timeout or a TLS or DNS error is not the release (the check
no longer reads www, D463): the check runs on every push and doesn't retry, so dispatch again, and look at the
domain in the console if it persists. Also stop if `firebase deploy` fails for a reason other than
a missing permission, or if `site` deployed in a run whose summary says superseded.

**The app pin** (D234). The site's drift checks read the app: the tokens, the Swift licences, the
AASA's paths, the admin config, the mark and the icon. CI's `web-checks` checks out `timkrebs/ryft-app` at
the commit in `web/.app-ref`: one line, a full SHA, nothing else. App merges don't reach platform main
until a PR moves the pin, and that PR carries what the app's change implies. Nothing moves the pin
automatically. Move it when the app changed something the site follows (a colour, the type, the
mark, the wordmark, the app icon, a Swift package, the AASA's routes), from an up-to-date main (in zsh,
`setopt interactivecomments` first: the block carries comments):

```bash
git switch main && git pull --ff-only
git switch -c web/app-<short sha>
# The app at that commit, read-only. Not ../app: its branch is whatever the app session is on.
git clone --quiet https://github.com/timkrebs/ryft-app ~/ryft-app-pin   # once; later: git -C ~/ryft-app-pin fetch --quiet origin
git -C ~/ryft-app-pin switch --detach <sha>                             # a commit on the app's main
APP=$HOME/ryft-app-pin
git -C "$APP" rev-parse HEAD > web/.app-ref
RYFT_APP_DIR=$APP make web-tokens                       # src/styles/tokens.{css,json}, swatches.css
# When the app icon, the wordmark's R, the onboarding tile or a colour moved (web D22; the icon test fails until both
# ran; the OG card needs the fonts). icons writes the touch and manifest icons from the app icon and the tab icons
# (favicon.svg, favicon-16/32/48.png, favicon.ico) from the R of DirectionWordmark.swift; og writes the OG card:
(cd web && npm run fonts -- --if-missing && RYFT_APP_DIR=$APP npm run icons && RYFT_APP_DIR=$APP npm run og)
RYFT_APP_DIR=$APP make web-test web-build web-e2e       # the build's prebuild also rewrites the Swift licence snapshot
git status --short                                      # web/.app-ref and the files the app's change implies
git add web && git commit -m "web: the app at <short sha>"
git push -u origin HEAD
gh pr create --fill
gh pr checks --watch                                    # web-checks green: tokens:check, licenses:check and the icon test against the new pin
```

**Stop if** `make web-tokens` throws (the app changed a source file's shape: `web/scripts/tokens.mjs`
needs a change in the same PR), if `npm run icons` or `npm run og` exits 1 (the icon's tile isn't one
colour or isn't the tokens' background, its word reaches the edge, or the OG card's tile meets the
copy: the icon's design moved, which is the user's call; web D22; or the R can't be read from
`DirectionWordmark.swift` or the tile from `DirectionOnboardingMetrics.swift`: `web/scripts/lib/monogram.mjs`
needs a change), if the icon test's pinned box of the R fails (another R: look at the new tab icon first),
or the diff asks for a design change
beyond the tokens (that's the user's call, in its own PR). To roll back, revert the bump PR: the pin and its outputs go back together.

### The €20 stop line

The budget "RYFT 50 EUR" emails, but it caps nothing (design §7). Max-instances is the hard cap.
At €20 actual spend in a month (Billing → Reports, project `ryftlab-prod`), and **from
`edge = "built"` on at €45**, the budget's own 90 % mail (the user's decision, D242; **With the
edge**, below):

```bash
for svc in api ingest; do
  gcloud run services remove-iam-policy-binding "$svc" --region=europe-west1 --project=ryftlab-prod \
    --member=allUsers --role=roles/run.invoker
done
gcloud scheduler jobs pause ryft-tick --location=europe-west1 --project=ryftlab-prod
```

api and ingest then answer 403 to everyone: the app fails, and "RYFT · Uptime check failing" fires
for `ryft-api-ready` and `ryft-ingest-ready` until the apply below removes both checks. scoring and notify
still drain what Pub/Sub holds. The tick stops, and with it everything that only a tick runs:
each service's outbox sweep (rows an inline flush missed wait, and published rows are no longer
deleted after 7 days), scoring's pass, notify's stale check and its deferred pushes, and api's
retention jobs. These include purging a code's bound email 30 days after the code stopped
being redeemable (D161), pruning hydration tombstones and tag erasure metadata after 90 days (D396),
and retrying account deletions whose Apple revoke or Supabase deletion failed. That Supabase user, email
included, stays until a retry succeeds. Run the tick by hand while it is paused (**While the tick is paused**,
below).

Then open a PR that sets `public_invokers = false` in `infra/gcp/gates.auto.tfvars`. Otherwise
the next apply would add `allUsers` back: the invoker bindings are authoritative. Set the hold
first (**Deploy, roll back, rotate** → The hold): the merge is a push to main, and while api and
ingest refuse everyone, every deploy's smoke fails. Once it is merged:

```bash
terraform -chdir=infra/gcp plan -out=stop.tfplan
terraform -chdir=infra/gcp apply stop.tfplan
rm infra/gcp/stop.tfplan
```

Expected: 0 to add, 0 to change, 2 to destroy (3 with alerting on): the uptime checks
`ryft-api-ready` and `ryft-ingest-ready`, and with alerting on the policy "RYFT · Tick missing"
(D236: nothing to check on hosts nobody may call, no tick to miss). Terraform reports api's and
ingest's invoker bindings (without `allUsers`) and the tick's pause as changes outside Terraform.
If the gcloud commands haven't taken effect:

```text
# The stop line: 0 to add, 3 to change, 2 to destroy (3 with alerting on).
#   2 run.invoker bindings (api, ingest): members lose allUsers, keep ryft-push               =  2
#   + ryft-tick: paused false -> true                                                         =  1 (3) to change
#   2 uptime checks (ryft-api-ready, ryft-ingest-ready) [+ the policy RYFT · Tick missing]    =  2 (3) to destroy
```

Any other destroy: stop. None of these destroys is stateful. scoring's and notify's bindings, the
mappings, the deployer's bindings and the site's checks don't change.

Find the cause in the billing report (Billing → Reports, group by SKU) before undoing either.
The undo is a PR with `public_invokers = true`. Its apply puts `allUsers` back into api's and
ingest's bindings and resumes the tick: 2 to add (the two checks; 3 with alerting on, the tick
policy), 3 to change (2 bindings + the tick), 0 to destroy. Then delete the hold and run
`deploy.yml` by hand (step 9's commands; the smoke always runs).

**While the tick is paused**, run one by hand at least once a day, so no email outlives its 30
days and no failed deletion waits more than a day. Publish one tick message. Each service's tick
subscription pushes it with `ryft-push`'s token, which keeps `run.invoker` on api and ingest under
the stop line:

```bash
CLOUDSDK_API_ENDPOINT_OVERRIDES_PUBSUB=https://europe-west1-pubsub.googleapis.com/ \
  gcloud pubsub topics publish ryft-tick --project=ryftlab-prod --message='{}' --attribute=ryft-key=tick
```

That is one tick of all four services, scoring's pass included (at most 240 s). api's log names
a failed step: `invite email purge failed` or `reconcile deletions`. Don't resume the Scheduler
job on its own: the pause follows `public_invokers`, so the next apply pauses it again. The tick
resumes with the undo above.

The €20 line has no email of its own: you read it off Billing → Reports. The budget's rules stay
step 3's `0.1, 0.5, 0.9, 1.0`. If a `0.4` rule was added earlier (an older version of this page
offered one), remove it: Billing → Budgets & alerts → "RYFT 50 EUR" → Edit → Actions, delete the
40 % row, Save. Then step 3's `describe` must show `0.1, 0.5, 0.9, 1.0` again.

**With the edge** (step 16, from `edge = "built"` on). The load balancer and Cloud Armor cost about
€28 a month on their own, whatever the traffic (D242 → Cost, accepted by the user on 2026-11-19), so
the edge alone would cross €20. **From `built` on the line is €45** (the user's decision, D242): that
is the budget's existing 90 % mail, so no new rule. Back at `off` the line is €20 again. The
commands above still close api and ingest: the load balancer calls Cloud Run without a token, as
`allUsers`, so through it too everyone gets 403. But the load balancer keeps billing under the stop
line. Cutting its cost is the edge's way back, one PR a step: `locked` → `live` (only if it is
`locked`; 16.8's costly step), the deploy PR reverted, `live` → `built`, `built` → `off` (16.8).

### Dead letters and the outbox

**Dead letters** (D218, design §2.2). An event that fails its 20 delivery attempts is forwarded by
Pub/Sub from its push subscription to the consumer's dead-letter topic, `ryft-dlq-scoring`,
`ryft-dlq-notify` or (D257, ingest's consumer of the inbox) `ryft-dlq-ingest`, with the
`CloudPubSubDeadLetterSource*` attributes added. An event the consumer can never handle (its data
doesn't decode, or its `ryft-key` isn't the push path's) is filed there by the consumer itself, with
`ryft-error`, and acked. The hold subscriptions `dlq-scoring-hold`, `dlq-notify-hold` and
`dlq-ingest-hold` keep each letter **14 days**; then Pub/Sub drops it. "RYFT · Dead letters held"
fires while one holds a letter. The cause is in the consumer's log (`handle event failed`, its `err`), around the
letter's time.

`scripts/dlq.sh` runs `gcloud` as you, in the project you name: `--project` has no default, and no call
uses gcloud's configured project. Its calls go through the regional endpoint.

```bash
scripts/dlq.sh --project ryftlab-prod list               # per hold subscription, one line per letter: key, by, source, attempts, error, verdict
scripts/dlq.sh --project ryftlab-prod show scoring 5     # in full, the data decoded (n: 1 to 1000, or all)
scripts/dlq.sh --project ryftlab-prod replay scoring 1   # after fixing the cause: back to its topic as a redelivery, then acked
scripts/dlq.sh --project ryftlab-prod purge notify       # notify's: a push hours late is wrong (replay refuses without --force)
scripts/dlq.sh --project ryftlab-prod replay ingest 1    # ingest's (inbox.received, D257): Direct connections → The inbox's dead letters
```

`list` and `show` pull without acking and hand the letters back at once, so nothing moves. One pass
returns at most 1000 letters, and may return fewer than the subscription holds. The count is the hold
subscription's `num_undelivered_messages` in Monitoring (the dead-letter policy's value; the
dashboard's "Dead letters held"). Against compose's
emulator: `PUBSUB_EMULATOR_HOST=localhost:8085 scripts/dlq.sh --project ryft-local list`.

**Before a replay**, all of these:

1. The cause is fixed and deployed: the `deploy.yml` run of the fix is green, and no hold is set.
2. "RYFT · Event backlog over 15 minutes" is quiet for the consumer, so the replay doesn't queue
   behind a backlog.
3. `list` shows the letters you expect (count, keys, one cause in the log). `show` a few.
4. Start with `replay scoring 1`, watch it (below), then the rest.

**What a replay does.** For each letter it decides the key and the topic (below). It publishes the
letter's data there with the letter's attributes, minus Pub/Sub's `CloudPubSubDeadLetter*` and
`ryft-error`, plus `ryft-key` and `ryft-replayed=true`. On `ryft-ingested` and `ryft-session-completed`
it also sets the ordering key, the event's `user_id`. Only then does it ack the letter. The consumer
handles it as a redelivery (`events.Redelivered`, logged as `handling a replayed dead letter`): a
scoring letter re-scores the days after its days and finishes what its failed attempts left half-done
(D112). It gets its 20 attempts again. If it fails them, it is back in the hold subscription and `list`
shows `"replayed_before": true`. That takes about 10 minutes under push backoff, longer under the retry
policy (design §2.2). Call it done when `list` is empty 30 minutes later and the consumer's 5xx
(the dashboard's "5xx per second") are flat.

**Which letters are replayed** (D150). Only the keys the consumer handles: scoring `ingested`,
`session.completed`; notify `scored`, `session.scored`, `refresh`; ingest `inbox.received` (to
`ryft-inbox-received`, unordered). The script reads them from
`infra/gcp/pubsub.auto.tfvars.json`. The key is read where a publisher can't write it:

- **Pub/Sub forwarded it** (`CloudPubSubDeadLetterSourceSubscription` is set; `list` says
  `"by": "pubsub"`). The key is its source subscription's (`scoring-ingested` → `ingested`), and its
  `ryft-key` must be absent or equal to that key. From `notify-wait` the key is its `ryft-key`, which must
  be one of notify's. It goes back to the source subscription's topic (`notify-wait`'s to
  `ryft-notify-wait`). The source must be one of this consumer's subscriptions, in this project.
- **The consumer filed it** (`ryft-error`, no source; `"by": "consumer"`). The key is its `ryft-key`,
  which the consumer set from the push path, and it goes to that key's topic.

Only the consumer and Pub/Sub's service agent may publish to a dead-letter topic, and the consumer
copies no `CloudPubSub*` attribute, so a publisher can't forge either reading. Anything else is refused,
named on stderr and left in the hold subscription, and the script exits 1. That covers a source of
another consumer or project, a key the consumer doesn't handle, a `ryft-key` that contradicts its
source, no key, data that isn't text, an ordered topic's event without a `user_id`, and a letter that is
neither Pub/Sub's nor the consumer's.

**A refused letter that must go through** (`show` it first, and be sure of its key): publish it by hand
with the original data and the key's attributes. The original stays in the hold subscription until its
14 days end (`purge` removes every letter of the consumer). `--ordering-key` only on `ryft-ingested` and
`ryft-session-completed`:

```bash
CLOUDSDK_API_ENDPOINT_OVERRIDES_PUBSUB=https://europe-west1-pubsub.googleapis.com/ \
  gcloud pubsub topics publish ryft-ingested --project=ryftlab-prod --ordering-key='<user_id>' \
  --message='<the data as show prints it, compact>' \
  --attribute='ryft-key=ingested,ryft-replayed=true,ryft-message-id=<its ryft-message-id>'
```

**Nothing is lost.** A letter is acked only after its publish succeeded. A failed publish or ack stops
the run, and what it didn't replay is handed back at once (Pub/Sub would redeliver it after its lease,
at most 10 minutes, anyway). An ack that fails after its publish leaves the letter in place, so the next
replay sends it again; handlers are idempotent (D100). Every argument is checked before `gcloud` runs. A
letter names a user and a day or days (and a session id, the reason, the request id). No scores or
other health values: `scored` carries only `user_id`, `day` and `request_id`. Its `ryft-message-id`
names the user and day too. So the script hands `gcloud` the data, the attributes and the ordering key
in a flags file (mode 600, in its own temporary directory, deleted after each call). `ps` shows only
the topic, and `gcloud`'s file log is off.

notify's letters are listed and purged, not replayed (D84). `--force` replays them anyway. scoring's
letters only name a user and days, so `POST /v1/recompute` repairs the same if a letter is gone.

**The outbox** (D101, D219): events not yet published are rows of `outbox` in Supabase (SQL editor, as
the owner). Every row is due when it is written, except notify's deferrals. Those wait for their
`available_at` (the end of quiet hours) and are not a backlog:

```sql
SELECT publisher, count(*), min(created_at) FROM outbox WHERE published_at IS NULL AND available_at <= now() GROUP BY 1;   -- the backlog
SELECT count(*), min(available_at) FROM outbox WHERE publisher = 'notify' AND published_at IS NULL AND available_at > now();  -- deferrals, not due yet
SELECT id, publisher, routing_key, attempts, last_error FROM outbox WHERE published_at IS NULL AND attempts >= 50;
UPDATE outbox SET attempts = 0 WHERE id = 1234;   -- a stuck row, once its cause is fixed: the next tick's sweep sends it again
UPDATE outbox SET attempts = 0 WHERE published_at IS NULL AND attempts >= 50 AND last_error LIKE 'rejected, set aside:%';   -- every row Pub/Sub refused (a missing topic or binding after a deploy), once the cause is fixed
```

A row is published inline after the commit that wrote it. What that misses (a Pub/Sub error, an
instance gone) goes with the next tick's sweep, every 15 minutes. A sweep that fails makes its tick
`result` error, so a lasting backlog is "RYFT · Tick missing" (D236; the app metrics' OutboxBacklog
and OutboxStuck went with Grafana Cloud). A row set aside (refused by Pub/Sub at once, or after 50
failed tick sweeps; `last_error` says which) raises no alert: the queries above find it. It is
usually a key without its topic: a topology change that isn't applied yet (`infra/gcp`).

An account deletion deletes the user's outbox rows, but `outbox` has no foreign key to `users`, so
a row written just after the deletion stays. One is a deferral of notify's (an event it held for
quiet hours while the account went), another a row of scoring's. Its body is the user's id and a
day (and a session id). When it is due it is published, and its consumer drops it because the user
is gone. The tick's clean deletes it 7 days after it was published.

### When an alert fires

Seven of Cloud Monitoring's eight policies (`infra/gcp/alerts.tf`, D236, D244, D441) reach the email `ryft-timkrebs`
and the Google Cloud app. The sixth policy, Notices, sends to the email only (D281). Each notification
links its incident (Monitoring → Alerting → Incidents), which names the check, service, subscription or
kind. The dashboard **RYFT · Overview** has the context of the seven; **RYFT · Connections**
(D257) that of the inbox's backlog and dead letters and of the connection notices. An incident closes by
itself once its query returns nothing, or 30 minutes after its data stops; the sixth's when its
data stops, without a closing notice.

| Policy | Fires when | First look |
| --- | --- | --- |
| RYFT · Uptime check failing (critical) | a check fails from 2 of its 3 locations for 10 minutes | the check's page (which location, which status or TLS error). `ryft-site-*`: Firebase Hosting and the `site` job of `deploy.yml` (Deploy, roll back, rotate → The site). `ryft-api-ready`, `ryft-ingest-ready`: the service's revisions and its log; `/health/ready` is the database behind it, so Supabase's status next |
| RYFT · 5xx over 2 % (api, ingest) (critical) | 5xx above 2 % of a service's requests over 10 minutes, at least 3, held 10 minutes | Logs Explorer: `resource.type="cloud_run_revision" resource.labels.service_name="<service>" httpRequest.status>=500` (Cloud Run's request log; from `edge = "built"` on it keeps api's and ingest's 5xx only, which is all this needs, D242), then the service's ERROR lines (the dashboard's logs panel). Garmin request entries are excluded even on 5xx. Read [the ingest push lines](#verify-garmin-direct). A deploy just before: roll back (Deploy, roll back, rotate) |
| RYFT · Tick missing (critical; only while the tick runs) | a service without a tick of `result` ok for 45 minutes (three ticks), held 5 | Logs Explorer `jsonPayload.message="tick"` for the service: `result` error and its `err` name the step (the outbox sweep, the purges, the reconcile, a database that is down); `jsonPayload.message="tick: step failed"` names it in `step`, and `step="ryft age sweep"` is OPERATIONS → RYFT Age (the grant check and the canary after a deploy). No line at all: the Scheduler job `ryft-tick` (`gcloud scheduler jobs describe ryft-tick --location=europe-west1 --project=ryftlab-prod`), then the subscription `tick-<service>`. A `LOG_LEVEL` above `info` silences the line, and this policy with it |
| RYFT · Dead letters held (warning) | a hold subscription (`dlq-*-hold`) holds a letter, held 5 minutes | `scripts/dlq.sh --project ryftlab-prod list`, the cause in the consumer's log by `messageId` (**Dead letters and the outbox**; `dlq-ingest-hold`: **Direct connections → The inbox's dead letters**) |
| RYFT · Event backlog over 5 minutes (scoring) or 15 minutes (others) (warning) | an event subscription's oldest unacked event is over 5 minutes old for scoring or 15 minutes old for other consumers, held 5 | the consumer's request log (429, 5xx) and its max instances; it dead-letters after 20 attempts, and then the policy above fires. `ingest-inbox-received` is ingest's own consumer of the provider inbox (D257): its 5xx are a database error, and the rows wait `pending` (**Direct connections → Connected but no data**) |
| RYFT · Notices: feedback, admin access, connections (warning; D244, D257) | a line of one kind in the last 5 minutes, held 1: on api `feedback received`, `admin signed in` (an operator session begun, per instance), `admin auth rejected` but for `reason` `missing` and `expired`, `connect capacity`, `connect no data`, `connect deregistration stuck`; on ingest `connect inbox failed`. The four connection kinds come at most once a day each (the tick of 06:00–06:14 UTC) while their condition holds. One incident per kind; it stays one while the lines keep coming | by the kind in the subject. **feedback received**: `/admin` → Feedback, or `scripts/beta_report.sh feedback` (GCP 14a.8); Resolve it once read. **admin signed in**: if it wasn't you, **Beta → Admin sign-in → Lost phone, or any doubt about the admin account**, at once, then `/admin` → Audit. **admin auth rejected**: Logs Explorer `resource.labels.service_name="api" jsonPayload.message="admin auth rejected"`, its `reason`: `not_a_token` a scanner or a wrong key; `signature`, `unknown_key` a forged or foreign token; `role`, `not_admin`, `not_allowed` a valid token that isn't an operator's; any other reason (`malformed`, `issuer`, `audience`, `key_mismatch`, …, `internal/auth/supabase.go`) a token that isn't one of the project's. Many, or ongoing: the admin routes' per-address limit answers them with `429` (**Beta → Admin sign-in**). **connect capacity**: **Direct connections → The cap**. **connect no data**: **Direct connections → Connected but no data** (the dashboard RYFT · Connections first). **connect deregistration stuck**: **Direct connections → The deregistration queue**. **connect inbox failed**: **Direct connections → Failed inbox rows** |
| RYFT · Notify failing (critical) | at least 3 APNs refusals with status 403, 429 or 5xx in 30 minutes, or at least 3 notify Cloud Run 5xx responses in 10 minutes | In Metrics Explorer, group `ryft_apns_refusals` by `status`. For 403s check the deployed APNs provider credential configuration. For 429s or APNs 5xx check provider availability. Check notify's Cloud Run request 5xx and service errors in Logs Explorer. |
| RYFT · Instances at the limit (warning) | a service's active instance count is at or above the committed `maxScale` for 15 minutes. Scoring and notify have CPU throttling and `maxScale` 1, so one busy instance for 15 minutes fires the alert | In **RYFT · Overview**, check the named service on **Instances, by service and state** against `deploy/run/<service>.yaml`. After a traffic rollback to a revision with a different `maxScale`, compare the count with the serving revision's limit using the commands below. Check its request rate, latency, 429s, 5xx and any Pub/Sub backlog to identify the load. If the backlog is growing, raise `maxScale` by a config PR. Otherwise, treat it as a burst. |

The first command shows the service template's annotations. After a traffic rollback, use
`status.traffic` to find the revision receiving traffic and read its `autoscaling.knative.dev/maxScale`
annotation.

```bash
gcloud run services describe <service> --region=europe-west1 --project=ryftlab-prod --format='value(spec.template.metadata.annotations)'
gcloud run services describe <service> --region=europe-west1 --project=ryftlab-prod --format='yaml(status.traffic)'
gcloud run revisions describe <revision> --region=europe-west1 --project=ryftlab-prod --format='value(metadata.annotations)'
```

What no policy covers since D236 (OBSERVABILITY → Cloud Monitoring → What D236 dropped): a slow
sync (ingest's p95 panel), 429s (their panel), the admin page's other events (`admin second
factor required`, `admin auth unavailable`: **Beta → Admin sign-in** → Alerts), `www` (Framer's since
D463) and
the certificate's days left (its panel; Google renews it, and a failed renewal fails TLS, which the
uptime checks see). Feedback and the admin sign-ins have the sixth policy since D244, and the direct
connections' four notices since D257. D441 added conditions 7 and 8.

### A deploy: what the old pod logs

On Cloud Run an old instance gets SIGTERM when its revision stops serving, and SIGKILL 10 s later.
Every service (`internal/app`) logs its shutdown, in this order: `shutting down` (`reason`
`signal`), one `shutdown step` per step (`drain` when a drain delay is set, `http`, `push` when a
metrics push is configured, `pool`; `dur_ms` each), and `shut down` with `exit` 0. An instance that
logs `shutting down` but never `shut down` was killed at 10 s, or ended by the watchdog at 9 s (a
`shutdown overdue` line, then exit 1, or 2 after a panic): the last `shutdown step`, or the `step`
of `shutdown overdue`, names the step it was in. Exit codes: 0 clean; 1 a start failed, a task
failed or a step overran its bound; 2 a task panicked (recovered, then a normal shutdown). A SIGTERM
while the service still waits for the database is a clean stop: `start interrupted by the signal`
(info, `step` `db`), then `shutting down` and `shut down`, exit 0. A push or a tick in flight when
the `http` step ends is cut; Pub/Sub delivers the push again (D100), and the next tick comes in 15
minutes.

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs)
# the shutdown timeline of the last hour, per instance
gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.message=("shutting down" OR "shutdown step" OR "shut down" OR "shutdown overdue")' \
  "${L[@]}" --freshness=1h --order=asc --limit=500 \
  --format='value(timestamp,resource.labels.service_name,labels.instanceId,jsonPayload.message,jsonPayload.reason,jsonPayload.step,jsonPayload.dur_ms,jsonPayload.exit,jsonPayload.err)'
# panics of the last 7 days: a goroutine's (task), a ready check's (check), a tick step's (step) or a handler's (none of the three)
gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.message="panic"' "${L[@]}" --freshness=7d --limit=20 \
  --format='value(timestamp,resource.labels.service_name,jsonPayload.task,jsonPayload.check,jsonPayload.step,jsonPayload.panic)'
```

The stack is in the expanded entry (Logs Explorer), the one place a stack is logged (**Data
protection (logs)**): read it there, copy nothing out. No policy watches exits or panics since D236:
a handler's panic answered `500` (the 5xx policy may see it), an event handler's is retried and at
its 20th attempt dead-lettered (**Dead letters and the outbox**).

### Lockouts and rolling back across releases

**The database refuses every connection** (`ECIRCUITBREAKER: too many authentication failures`
in every service's log, `/health/ready` answers 503): Supabase's pooler blocks a role for 120 s
after 10 failed logins in 150 s, and repeated failures get the address banned on the database host.
**Do not re-run the deploy, `migrate` or a login in a loop.** Wait two minutes, find the failing login
(**Deploy, roll back, rotate → A database password rotation**, step 4, has the query; a revision
pinned at an older password version that still gets traffic is the usual cause), and look at Supabase
→ Database → Settings → Network Bans (or `supabase network-bans get --project-ref <ref>`) and remove
the bans. The instances reconnect on their own (incident of 2026-10-20 20:43, `STATUS.md`).

**No down-migrations.** Migrations only add (tables, nullable or defaulted columns, grants,
backfills; never a drop or a rename), so the previous release runs on the newer schema: it ignores
what it does not know, and its `migrate` skips every file it has and does not mind newer rows in
`schema_migrations`. A rollback is therefore never a schema change.

**A rollback target must preserve what it does not know.** On every write path that rewrites rows, it
keeps the columns and JSON fields it has no model for. Since D285 a meal PATCH copies retained items
as stored. Roll the catalog selection release (D284) back only to the D285 build or later, never to an
older one: that build would erase the portion labels and source attribution on the next meal edit.
While the D285 build runs, its merge guard does not count Nutrition favourites: don't merge an account
whose only Nutrition data is favourites until D284 is live again.

**A migration that hits the lock timeout.** The migrator sets `lock_timeout` to 5 s in every
migration's transaction (`internal/db`, `lockTimeout`; a migration may set its own `SET LOCAL`,
which wins; 0027 does, also 5 s). A migration that cannot get its lock in that time fails with
`apply 00NN_name.sql: hit the lock timeout ...` (SQLSTATE 55P03). Its transaction rolls back:
`schema_migrations` and the schema stay as they were, the earlier migrations of the run stay
applied. The `migrate` job fails (no retry: `maxRetries` 0 in `deploy/run/migrate.yaml`),
`deploy.yml` stops before any service rolls, and the running revisions keep serving. The wait for
the migration lock itself (a second migrator, e.g. a run by hand next to a deploy) is not cut by
this timeout; it ends with the job's 600 s. The services never migrate, they only wait for the
schema (`WaitMigrated`). `statement_timeout` is not set: a migration that runs long (a backfill) is
not killed, but it holds its locks while it runs. `Seed` (the built-in exercises and plans, after
the migrations) gets the same 5 s timeout; its error is the raw `55P03` ("canceling statement due to
lock timeout") without the `apply ...` wrapper, on the line `seed`. The job's log: the `migrate`
query of **Deploy, roll back, rotate → The first deploy**, with the failed execution's name.

Find the blocker (as the database owner, in the Supabase SQL editor or `psql`):

```sql
-- sessions holding or waiting for locks on the table the migration names
SELECT a.pid, a.state, a.xact_start, now() - a.xact_start AS open_for, a.wait_event_type,
       l.mode, l.granted, left(a.query, 120) AS query
FROM pg_locks l JOIN pg_stat_activity a USING (pid)
WHERE l.relation = 'public.daily_scores'::regclass       -- the migration's table
ORDER BY a.xact_start;
-- long-open transactions (the migrator has given up by now, so nobody is blocked any more)
SELECT pid, backend_type, state, wait_event, xact_start, now() - xact_start AS open_for,
       left(query, 100) AS query
FROM pg_stat_activity
WHERE xact_start < now() - interval '5 seconds' AND pid <> pg_backend_pid()
ORDER BY xact_start;
```

Usually the blocker is a long transaction (`state = 'idle in transaction'`, or a long read). Let
it finish, or end it if it is safe. `idle in transaction`: only `SELECT pg_terminate_backend(pid)`
helps; `pg_cancel_backend(pid)` returns true but the session keeps its lock. `pg_cancel_backend`
ends a running query (`state = 'active'`) only. Never kill an autovacuum worker whose query says
"to prevent wraparound"; it can be the blocker, and the migration waits for it or goes first.

Each attempt queues every query on the target table for up to 5 s, so rerun once the blocker is
gone, not blindly: `gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform` (it runs
`migrate` again, then the services), at a quiet time. Nothing needs undoing.

### The beta gate: warn, then on (D238)

> **`BETA_GATE` is `off`** (D241, the user's decision on 2026-11-18): the beta has no invite codes.
> Every signed-in account is served and nothing is flagged; consent stays `on`. Access on the server is
> to come with App Attest, which is still to be decided. The steps below are kept for later. A gate
> starts again with a one-line PR to `warn`, never straight to `on` (it would refuse every account
> without a code), and then follows steps 1–6. The two
> unused codes (`beta 1 operator`, `beta 1 smoke`) are revoked. Their rows stay listed as `revoked`, and
> nobody can redeem them. With the gate off, `make smoke-prod` passes without the admin key; for a smoke
> user without access it prints "! the smoke user has no beta access: fine while BETA_GATE is off".

`BETA_GATE` (D79, D87) is a line of `deploy/run/config.env`, rendered into api and ingest only
(scoring reads only the consent mode). D238 set it to `warn`; step 6's one-line PR sets `on`;
`config.env` holds the mode in force. `CONSENT_ENFORCE` isn't in
`config.env`, so the services' default `on` holds in every step here: a sync without consent to the
current policy is `403 consent_required` throughout. This is how **Beta → The gates and their
modes** are set; the rest of **Beta** (codes, bound codes, the users list, the audit) uses the
admin key from step 1 below.

| `BETA_GATE` | An account without beta access (no redeemed code, no operator grant) |
| --- | --- |
| `off` | served, nothing flagged |
| `warn` | served; the answer carries `X-RYFT-Gate: invite_required`, the access line `gate`, and `GET /v1/me/sync` → `gate` says `invite_required` |
| `on` | `403 invite_required` on every `/v1/*` route but `GET /v1/me`, `GET /v1/me/sync`, `GET /v1/config`, `GET /v1/model`, `POST /v1/me/invite`, `POST`/`DELETE /v1/me/consent`, `POST /v1/feedback` and `DELETE /v1/me` (API.md → Errors) |

The app (API.md → Errors): under `warn` its Today screen shows "Action needed: enter your invite
code to use RYFT." with **Enter code**, and everything keeps working. Under `on` a `403
invite_required` stops every call but onboarding's until a code is redeemed.

**What D238's merge did.** A normal deploy (**Deploy, roll back, rotate**): api and ingest roll with
`BETA_GATE=warn`; scoring and notify roll with the new images, their env unchanged. Nothing is refused
that was served before. The run's `make smoke-prod` has no admin key, so for a smoke user without
access it says "! the smoke user has no beta access: fine while BETA_GATE is off" (off or warn), its
requests are served with the header, and it ends `gates: invite unknown (no ADMIN_API_KEY), consent on`.
The mode in force, from the repository root:

```bash
for s in api ingest; do
  echo "$s $(gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format=json \
    | jq -r '.spec.template.spec.containers[0].env[] | select(.name == "BETA_GATE") | .value')"
done                                                    # api warn, ingest warn
gcloud logging read 'resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND jsonPayload.message="beta"' \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=4 \
  --format='value(timestamp,resource.labels.service_name,resource.labels.revision_name,jsonPayload.gate,jsonPayload.consent)'
                                                        # the newest revisions: gate warn, consent on
```

The `beta` line is each instance's start (min instances 0: one at the deploy, then one per cold start).

**1. The admin key, never on screen.** The api reads `admin-api-key` at the version `api.yaml` pins.
In zsh, from the repository root on an up-to-date main:

```bash
V=$(sed -n 's/.*name: admin-api-key, key: "\([0-9]*\)".*/\1/p' deploy/run/api.yaml)   # the version the api reads
ADMIN_API_KEY=$(gcloud secrets versions access "$V" --secret=admin-api-key --project=ryftlab-prod) && export ADMIN_API_KEY
echo "admin key: ${#ADMIN_API_KEY} characters"          # a length, never the key
API=https://api.ryftlab.de
adm() { printf 'Authorization: Bearer %s\n' "$ADMIN_API_KEY" | curl -sS --fail-with-body -H @- -H 'Content-Type: application/json' "$@"; }
```

`adm` keeps the key off argv (`printf` is a builtin; curl reads the header from stdin). Without
`gcloud`, the 1Password item "RYFT ADMIN_API_KEY" at a hidden prompt does the same:
`read -rs "ADMIN_API_KEY?ADMIN_API_KEY: "; echo; export ADMIN_API_KEY` (zsh's `name?prompt`). `make smoke-prod`,
`scripts/beta_report.sh` and `scripts/user.sh` take it from the environment (`scripts/lib/admin.sh`).
`unset ADMIN_API_KEY` when you're done.

**2. Codes** (`POST /v1/admin/invites`, API.md → Invites for a person). Each one unbound, single
use, with an expiry, and a note that names nobody: an unbound code's note is never cleared and has
no hard delete. No `email` (a bound code) until the privacy text names the stored address (U3,
**Beta → Before the first bound code**). One code per account: yours, the smoke user's, one per
tester. The loop makes yours and the smoke user's. Run it again with `tester-1 tester-2 …` when the
testers' TestFlight invites go out (step 15), so their 14 days start then (without the `rm` line).
The links go into a file only you can read, never to the screen. The whole loop runs under `umask
077`, so the file is `0600` whichever run creates it:

```bash
EXP=$(date -u -v+14d +%Y-%m-%dT%H:%M:%SZ)               # 14 days from now (macOS date)
rm -f ~/ryft-invites.txt                                # the first run only: no old line left
(umask 077
for n in operator smoke; do                             # later: tester-1 tester-2 …, one per tester; never a name
  adm -X POST "$API/v1/admin/invites" -d "{\"note\": \"beta 1 $n\", \"max_uses\": 1, \"expires_at\": \"$EXP\"}" \
    | jq -er --arg n "$n" 'select(.link != null) | "\($n) \(.link)"' >> ~/ryft-invites.txt \
    || echo "no code made for $n: stop (curl's error is the line above)" >&2
done)
ls -l ~/ryft-invites.txt                                # -rw------- (0600)
wc -l < ~/ryft-invites.txt                              # one line per code
adm "$API/v1/admin/invites" | jq -c '.[] | select(.note | startswith("beta 1 ")) | {note, status, uses, expires_at}'
                                                        # status open, uses 0; no code, no email, no account
```

A tester gets their line's link (`https://ryftlab.de/invite/RYFT-…`) with the TestFlight invite.
On the iPhone it opens the app's invite screen, or they type the code at **Enter code**. `rm
~/ryft-invites.txt` once every link is sent. The operator's page (`https://ryftlab.de/admin` →
Invites) makes the same codes, if your operator account is set up on this project (**Admin
sign-in**). A code that isn't needed is revoked:
`adm -X DELETE "$API/v1/admin/invites/<code>" -w '%{http_code}\n'` (`204`).

**3. Redeem yours and the smoke user's.** Yours in the app, which also proves that the TestFlight
build takes a code: on the Today screen, **Enter code** under "Action needed", and paste the code
(on the Mac, `sed -n 's#^operator .*/invite/##p' ~/ryft-invites.txt | pbcopy`, Universal Clipboard to
the iPhone, then `pbcopy < /dev/null`), or send yourself the link and open it on the iPhone. No
"Action needed" line means your account has access already (it existed at migration 0017, or has an
operator grant): revoke that code instead.

The smoke user's, with its token, a Google ID token of `ryft-smoke` (**Deploy, roll back, rotate →
The smoke authentication**; the token and the code never reach argv or the screen; zsh, in step 1's shell):

```bash
d=$(mktemp -d); python3 -I scripts/lib/smoke_auth.py mint "$d/token" && TOKEN=$(cat "$d/token"); rm -rf "$d"
as_smoke() { printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sS --fail-with-body -H @- -H 'Content-Type: application/json' "$@"; }
as_smoke "$API/v1/me" | jq .beta_access                 # false: redeem below; true: revoke its code instead
C=$(sed -n 's#^smoke .*/invite/##p' ~/ryft-invites.txt)
as_smoke -X POST "$API/v1/me/invite" --data-binary @<(C="$C" jq -nc '{code: env.C}') -w '%{http_code}\n'   # 204
as_smoke "$API/v1/me" | jq .beta_access                 # true
unset C TOKEN
```

`make smoke-prod` with the key in the environment does the smoke user's half by itself: for a
smoke user without access it makes a one-use code (note `smoke-prod`, no expiry) and redeems it. Run
it once now, with the key, in the shell above, and not while a `deploy.yml` run is going (`gh run
list -w deploy.yml -L 1`): its probe takes the smoke user's access away for one request, and under
`on` a deploy's smoke in that second goes red:

```bash
make smoke-prod                                        # … gates: invite warn, consent on
```

With the key, its gate probe takes the smoke user's access away for one `GET /v1/days`, then gives it
back by operator grant (`POST /v1/admin/users/{id}/access`, audited). So each such run writes one
warn line on purpose: `api GET /v1/days invite_required`. The smoke in `deploy.yml` has no key and
never probes. If the probe fails half way ("it is left without"), run `make smoke-prod` with the key
again: it redeems a new one-use code.

**4. The warn lines.** The access line (`message` `http`, `internal/httpx.Instrument`) of a request
the gate let through carries `gate`. Its fields: `time`, `severity`, `message`, `service`, `method`,
`path`, `status`, `bytes`, `dur_ms`, `code` (a refused request's), `gate`, `request_id`,
`client_request_id` (when the client sent one), `user_id`, `route` and `logging.googleapis.com/trace`.
It holds no IP (D222). Cloud Run's own request log (`run.googleapis.com/requests`) does, in
`httpRequest.remoteIp` (from `edge = "built"` on, for api and ingest only a 5xx is kept, D242), so both queries read only the services' stdout. The print leaves out
`user_id`, `request_id`, `client_request_id`, `path` (dates and resource ids), the trace, `status`,
`bytes` and `dur_ms`. `route` is the pattern with its method (`GET /v1/days/{day}`).

Logs Explorer on `ryft-logs` (project `ryftlab-prod`, scope: the bucket's `_AllLogs` view):

```text
resource.type="cloud_run_revision"
(resource.labels.service_name="api" OR resource.labels.service_name="ingest")
logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout"
jsonPayload.message="http"
jsonPayload.gate:*
```

An expanded entry shows the whole payload, `user_id` included. Add `jsonPayload.route` and
`jsonPayload.gate` as summary fields, read the histogram, and copy nothing out of an expanded entry.
The same lines in a shell, printed without an id:

```bash
Q='resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout" AND jsonPayload.message="http" AND jsonPayload.gate:*'
gcloud logging read "$Q" --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs \
  --freshness=7d --limit=500 --format='value(timestamp,resource.labels.service_name,jsonPayload.route,jsonPayload.gate)'
                                                        # the newest 500 of 7 days, newest first
# How many lines and how many accounts over the same 7 days, as counts: the ids go into sort and wc,
# never to the screen.
gcloud logging read "$Q" --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs \
  --freshness=7d --limit=100000 --format='value(jsonPayload.user_id)' | wc -l
gcloud logging read "$Q" --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs \
  --freshness=7d --limit=100000 --format='value(jsonPayload.user_id)' | sort -u | wc -l
```

`ryft_gate_refusals_total` is counted in each instance, but nothing reads it on Cloud Run (no scrape,
no push, D236; OBSERVABILITY → The OTLP push (dormant)). The access line's `gate` (warn) and `code`
(on) are the only signal on GCP.

**5. The stop rule before `on`.** Flip only when all of these hold:
1. The 7-day print in step 4 (`--freshness=7d`, inside `ryft-logs`' 14 days) shows no line but the
   probe's (`api GET /v1/days invite_required` at the minutes of your own `make smoke-prod` runs with
   the key), its line count is under 500 (else the print shows only the newest 500: read them all
   before you trust it), and its account count is 0, or 1 when you ran the probe (the smoke user):
   for a whole week your account and the smoke user's were served without a flag, and so was every
   tester who is in.
2. Every code you handed out is used, yours and the smoke user's included:
   `adm "$API/v1/admin/invites" | jq -c '.[] | select(.note | startswith("beta 1 ")) | {note, status}'`
   shows `used` for each one you sent (revoke the rest).
3. No account that should keep access lacks it:
   `adm "$API/v1/admin/users" | jq '{accounts: length, without_access: ([.[] | select(.beta_access | not)] | length)}'`.
   Every account counted in `without_access` is refused at the flip. That's right for one you don't
   know, and wrong for anyone you invited: they redeem first.
4. The testers' TestFlight build is the one whose **Enter code** took your code in step 3, or a newer
   one. The app sends a `403 invite_required` to that same screen (API.md → Errors); the throwaway
   check after the flip proves it on production.
5. `make smoke-prod` is green: the newest `deploy.yml` run, and once from your shell with the key
   (step 3), ending `gates: invite warn, consent on`.

**Stop if** any of these fails: stay on `warn`, which refuses nothing.

**6. The flip: a PR of one line.**

```bash
git fetch origin && git switch -c deploy/beta-gate-on origin/main
# deploy/run/config.env: BETA_GATE=warn becomes BETA_GATE=on (that line only, the comment stays)
make cloudrun-check
bash scripts/tests/check_cloudrun_test.sh
git diff --stat                                          # deploy/run/config.env | 2 +-
git commit -am "deploy: BETA_GATE on"
git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
```

Its merge is a normal deploy. api and ingest roll with `BETA_GATE=on`, and scoring and notify with the
new images. From the first request a new revision serves, an account without access gets `403
invite_required` outside the open routes, and its app shows the invite screen. Ingest rolls before
api, so for a minute or two an account without access can be refused by one and served by the other.
`deploy.yml`'s smoke passes only if the smoke user has access (step 3). Without it, it fails with
"BETA_GATE is on and the smoke user has no access".

It worked when (in a new zsh: step 1, then step 3's three `read` lines, its `REF=` line and its
`export` line, first; not while another `deploy.yml` run is going, step 3):

```bash
for s in api ingest; do
  echo "$s $(gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format=json \
    | jq -r '.spec.template.spec.containers[0].env[] | select(.name == "BETA_GATE") | .value')"
done                                                     # api on, ingest on
# the beta line as above, --freshness=1h: gate on, consent on
SMOKE_EXPECT_GATES=on make smoke-prod   # … gates: invite on, consent on
# the refusals since (api's route is /v1/, its gate runs before the inner routes):
gcloud logging read 'resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout" AND jsonPayload.message="http" AND jsonPayload.code="invite_required"' \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --order=asc --limit=200 \
  --format='value(timestamp,resource.labels.service_name,jsonPayload.method,jsonPayload.route)'
```

`SMOKE_EXPECT_GATES=on` fails unless both gates refused in the probe; it needs the key (without it the
invite gate reads `unknown`). Then the throwaway check: sign out in the app, sign up with an email
address you use for nothing else, and the app shows the invite screen and nothing loads. Delete that
account in the app (`DELETE /v1/me` is open under `on`), then sign in to yours again.

**Rollback:** a PR of one line, `BETA_GATE=warn` (or `git revert` of the flip, **Deploy, roll back,
rotate → By revert**). Its merge serves every account again from the first request the new revisions
take. Faster, while that PR waits: **A rollback → By traffic** for api and ingest (the hold first;
their previous revisions run `warn`), then merge the PR and release the hold. One tester refused by
mistake needs no rollback: a new code, or `scripts/user.sh <id> --grant` (**Beta**).

**Stop if** after the flip `deploy.yml`'s smoke fails at "the smoke user has no access" (step 3 for
the smoke user, then `gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform`), a tester who
redeemed is refused (roll back, then find out why), or the `beta` line says anything but `gate on`.

### The per-IP limit (D53, D240)

api and ingest limit each client address to 20 requests a second, bursts of 50, per instance, before
any token is checked (`internal/app/iplimit.go`; Traefik did it on EKS). It covers every route except
`/health/live`, `/health/ready` (and compose's `/healthz`, `/readyz`) and `POST /internal/tick`. On
api, a `/v1/admin/*` request that bears `ADMIN_API_KEY` passes it too. Over the limit, the answer is
`429`, the plain-text body `Too Many Requests`, `Retry-After: 1` and `X-Retry-In: <the wait, e.g.
37.5ms>`. The refusal is logged only on the access line (`code` `ip_limit`) and counted in
`ryft_rate_limited_total{class="ip"}`; the address appears nowhere (D222). The client is the
`XFF_TRUSTED_HOPS`-th `X-Forwarded-For` entry from the right, not counting Google's front-end hops.
`deploy/run/config.env` sets it, and it is 1 while Cloud Run's front end is all that is in front.

**After the deploy that brings it** (or any later change to `XFF_TRUSTED_HOPS`). Run this from your
Mac, on your own network: it needs `curl` 7.84 or newer for `%header{}` (`curl --version`), `jq` and
`gcloud`. The burst goes over IPv4 (`-4`), so the address the logs must not hold is one you know. In
zsh, run `setopt interactivecomments` first: stock zsh doesn't treat `#` as a comment at the prompt,
and the blocks below end lines with one.

```bash
# 1. The value in force, on both services:
for s in api ingest; do
  gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format=json \
    | jq -r '.spec.template.spec.containers[0].env[] | select(.name == "XFF_TRUSTED_HOPS") | .value'
done                                                          # 1, then 1

# 2. The burst: 300 requests without a token, 20 at a time, one host after the other.
for H in api.ryftlab.de ingest.ryftlab.de; do
  curl -4 -s -o /dev/null -w "%{http_code} warm-up $H\n" "https://$H/v1/me"   # wakes an instance (scale to zero)
  sleep 3                                                     # the bucket is full again after 2.5 s
  t0=$(date +%s)
  seq 300 | xargs -P 20 -I{} curl -4 -s -o /dev/null \
    -w '%{http_code} retry-after=%header{retry-after} x-retry-in=%header{x-retry-in} bytes=%{size_download} %{content_type}\n' \
    "https://$H/v1/me" > "burst-$H.txt"
  t=$(( $(date +%s) - t0 )); [ "$t" -gt 0 ] || t=1
  echo "$H: 300 in about $t s ($(( 300 / t )) a second): about $(( 50 + 20 * t )) 401s for each instance that served it"
  cut -d' ' -f1,2 "burst-$H.txt" | sort | uniq -c             # the summary
  grep -m 2 '^429' "burst-$H.txt"                             # two refusals in full
  sleep 3; curl -4 -s -o /dev/null -w "%{http_code} after 3 s $H\n" "https://$H/v1/me"
done
rm -f burst-api.ryftlab.de.txt burst-ingest.ryftlab.de.txt
```

What it should show, per host (the counts vary from run to run):

```text
401 warm-up api.ryftlab.de
api.ryftlab.de: 300 in about 9 s (33 a second): about 230 401s for each instance that served it
 224 401 retry-after=
  76 429 retry-after=1
429 retry-after=1 x-retry-in=41.3ms bytes=17 text/plain; charset=utf-8
429 retry-after=1 x-retry-in=12.9ms bytes=17 text/plain; charset=utf-8
401 after 3 s api.ryftlab.de
```

- The `401`s are the first 50 (the burst) plus about 20 for every second the burst took, for each
  instance that served it: the printed `50 + 20 × t`. So the split depends on how fast your
  connection sends the 300, not on a fixed range. The counts above are from the run of 2026-11-19 at
  about 33 a second (api 224 and 76, ingest 176 and 124). With api's concurrency of 40 one instance
  usually takes all of it, so api's `401`s are about the printed number or fewer. Ingest's
  concurrency of 4 can start its second instance, so up to twice that there (never more than 300).
  Every other line is a `429`.
- Every `429` has `retry-after=1`, an `x-retry-in` under `50ms`, `bytes=17` (`Too Many Requests`) and
  `text/plain`. The `401`s are the ordinary answer to a request without a token (JSON).
- `after 3 s` is `401` again: the limit has let go.

```bash
# 2b. Forged entries don't buy a bucket. The same burst, on api only, with two X-Forwarded-For lines of
#     your own: a fixed one and a different IPv6 /64 per request. Google appends your real address; if a
#     forged entry were the key, every request would have a fresh bucket and nothing would be refused.
H=api.ryftlab.de; sleep 3; t0=$(date +%s)
seq 300 | xargs -P 20 -I{} curl -4 -s -o /dev/null \
  -H 'X-Forwarded-For: 192.0.2.1' -H 'X-Forwarded-For: 2001:db8:{}::1' \
  -w '%{http_code} retry-after=%header{retry-after}\n' "https://$H/v1/me" | sort | uniq -c
t=$(( $(date +%s) - t0 )); [ "$t" -gt 0 ] || t=1; echo "about $t s: about $(( 50 + 20 * t )) 401s"
```

About the same split as step 2's api line at the same pace (`401`s about `50 + 20 × t` for the
seconds this burst took, the rest `429 retry-after=1`).

```bash
# 3. No line of either service holds your address (D222). Cloud Run's own request log
#    (run.googleapis.com/requests) does hold it, in httpRequest.remoteIp: that is Google's log, and
#    the filter leaves it out. Only the services' stdout and stderr are ours.
MYIP=$(dig +short -4 myip.opendns.com @resolver1.opendns.com); echo "$MYIP"   # your IPv4 address
F='resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND (logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout" OR logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstderr")'
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1h --limit=20000)
gcloud logging read "$F AND jsonPayload.code=\"ip_limit\"" "${L[@]}" --format='value(resource.labels.service_name)' | sort | uniq -c
#   about as many as step 2's 429s, on api and on ingest: the refusals are on the access lines
gcloud logging read "$F" "${L[@]}" --format=json | grep -c -F "$MYIP"           # 0
gcloud logging read "$F" "${L[@]}" --format=json | grep -c -F "${MYIP%.*}."     # 0 (the /24)
unset MYIP F L
```

The same in Logs Explorer, on `ryft-logs` (project `ryftlab-prod`, the bucket's `_AllLogs` view),
over the last hour, with your address in place of `203.0.113.7`. The quoted string on its own
searches every field:

```text
resource.type="cloud_run_revision"
(resource.labels.service_name="api" OR resource.labels.service_name="ingest")
(logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstdout" OR logName="projects/ryftlab-prod/logs/run.googleapis.com%2Fstderr")
"203.0.113.7"
```

Expected: no entries. Drop the last line and add `jsonPayload.code="ip_limit"`: you get the
refusals, each with `method`, `path`, `status` 429, `code`, `request_id` and no address.

**Stop if:**
- **No `429` at all.** The limit isn't running: check step 1 and that the revision is the merge's.
  Or the burst was too slow: when the printed `50 + 20 × t` is 300 or more (about 24 a second or
  less, for each instance), nothing is refused. Run it again from a wired connection.
- **2b refuses nothing, or far less than step 2.** A forged entry became the key: anyone can dodge
  this limit and `/v1/admin`'s (which read the header the same way before) by sending a new address
  each time. Report it with the two splits (no address needed): a PR that reads the header the way
  Google writes it follows. A revert doesn't help here.
- **`429`s from the start, far fewer than 50 `401`s, or `after 3 s` still `429`.** Every client shares
  one key. Run step 9's forged-entry loop and its `client address` query. `picked` `fallback` means
  the hop count is above what Google appends. `xff_index` 4 or more means a Google hop `ClientKeys`
  doesn't skip. Either way testers share 20 a second, so revert the PR (**Deploy, roll back, rotate
  → By revert**) and report it.
- **Any `grep -c` above 0.** A line holds your address. Find it (the same read, `--format=json`,
  `grep -F`), don't copy it anywhere, and revert. That breaks the privacy text in force.

**Behind the external Application Load Balancer** (the Cloud Armor PR, not built). That PR sets
`XFF_TRUSTED_HOPS=2` in `deploy/run/config.env` **and** ingress `internal-and-cloud-load-balancing`
on api and ingest, in the same PR. The LB appends `<client>,<lb-ip>`. With ingress `all`, a caller
that reaches `run.app` or a domain mapping directly would get its own forged entry taken as the key,
and `make cloudrun-check` refuses that combination. After its deploy:
- step 9's forged-entry loop through the LB's host: `picked` `xff`, `xff_index` 3, `xff_entries` 5;
- this burst test through it;
- a direct request to the service's `run.app` URL is refused by Google (ingress).

Undo: revert that PR, which sets both back together.

### Launch controls (D469)

Three levers for the public beta: pause one part of the service, put one account on hold, and require
a newer app build. The contract is `docs/API.md` → Conventions → **Launch controls**, and the admin side is
API.md → Admin → **Account block and maintenance (D469)**. All three are **open unless you turn them on**.
None of them deletes data. A pause or a block is stored in the database and read on every request, with no
cache, so a change reaches the next request. Nothing has to be restarted.

Every call here uses `adm` and `API` from **GCP → The beta gate: warn, then on → 1** (the admin key off
argv; `unset ADMIN_API_KEY` when done). Every change writes an audit row with you as the actor and your
reason. A reason is for you: a ticket or a short why, **no personal data at all** (no name, email or health value): the audit row outlives the
account's deletion. In zsh, run
`setopt interactivecomments` first. The SQL below is read-only: run it in Supabase's SQL editor as the
owner (or `psql` as the owner, GCP 7), inside `BEGIN READ ONLY; … ROLLBACK;`. It prints user ids, so keep
it off shared screens. Never select `scoring_deferred.event` or `provider_inbox.payload`. The log reads use:

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs)
```

**A probe as the smoke user** (it stores nothing, open or paused). It mints a token as in **Deploy, roll
back, rotate**, under **The smoke authentication**:

```bash
d=$(mktemp -d); python3 -I scripts/lib/smoke_auth.py mint "$d/token" && TOKEN=$(cat "$d/token"); rm -rf "$d"
sm() { printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sS -H @- -H 'Content-Type: application/json' "$@"; }
sm "$API/v1/config" | jq '{invite_required, maintenance, app_update}'      # what the app reads
sm -X POST https://ingest.ryftlab.de/v1/sync -d '{' -o /dev/null -w '%{http_code}\n'
                                       # 503 while sync (or all) is paused; 400 when open (a broken body)
sm -X PUT "$API/v1/sessions/00000000-0000-4000-8000-000000000000" -d '{' -o /dev/null -w '%{http_code}\n'
                                       # 503 while training (or all) is paused; 400 when open
unset TOKEN
```

**Don't merge to `main` while `sync`, `scoring` or `all` is paused, or while the smoke user is blocked.**
`deploy.yml` runs `make smoke-prod` after each rollout. The smoke sends a sync and waits 60 s for its score.
Under those pauses it fails, and the deploy rolls back. The `training`, `imports`, `connections` and `push`
pauses don't touch the smoke. **Never block the smoke user** (`SMOKE_USER_ID` in `deploy/run/config.env`).

#### Pause a scope, list, resume

| Scope | What stops | What the app sees |
| --- | --- | --- |
| `sync` | ingest `POST /v1/sync`, `POST /v1/wearables/healthkit/sync` | `503 maintenance`. It keeps the data on the device, retries after `Retry-After`, and shows "Uploads are paused for maintenance." |
| `training` | `PUT /v1/sessions/{id}`, `POST /v1/sessions/{id}/complete`, `POST /v1/exercises`, `PATCH /v1/exercises/{id}`, `PUT /v1/plans/{id}`, `POST /v1/plans/{id}/enroll` (never the Train `DELETE`s) | `503 maintenance`. The edits stay queued, in order. |
| `imports` | `POST /v1/train/import` | `503 maintenance`. "Imports are paused for maintenance." |
| `connections` | `POST /v1/me/connections/{provider}/start` and `/confirm`; the processing of the provider inbox (ingest), the token refresh, and the partner pilot's wearable inbox (api) | `503 maintenance` on Connect. **Partner pushes are still accepted into the inbox**: they wait `pending` and are processed after the resume. A paused row never expires. |
| `scoring` | scoring: each event is kept in `scoring_deferred` and acked, and the timer pass is skipped | Uploads still answer `200`. Scores arrive late, and `GET /v1/me/sync` shows the days as pending. |
| `push` | notify: nothing is claimed or sent | Nothing. **A push that falls due in the pause is skipped, not sent late.** A stale-sync or no-night reminder whose window is still open after the resume can still go out. |
| `all` | every scope above | everything above |

**Never paused:** the health paths, `POST /internal/tick`, every `/v1/admin/*` route, the webhooks and a
provider's deliveries, every `DELETE` (`DELETE /v1/me` included), the consent routes, `POST /v1/me/ai-consent`,
the exports and every `GET`. A route that no scope lists is never paused (the journal, check-ins, Hydration,
`PATCH /v1/me`, `POST /v1/feedback`).

**Before** you pause:

```bash
adm "$API/v1/admin/maintenance" | jq                           # {"paused": []}: nothing is paused
# the probe above: config's maintenance.paused is [], the sync probe is 400
```

Pause a scope. `retry_after_sec` is 30–3600 and defaults to 300. It is the app's next try, not the end of the
pause. A repeat on a paused scope keeps `since` and replaces the reason and `retry_after_sec`.

```bash
adm -X POST "$API/v1/admin/maintenance/sync" \
  -d '{"reason": "Database maintenance, ticket OPS-31", "retry_after_sec": 300}' -w '%{http_code}\n'   # 204
adm "$API/v1/admin/maintenance" | jq                           # the row: scope, retry_after_sec, since, reason, paused_by
```

`422` means a scope this build doesn't know (`sync`, `training`, `imports`, `connections`, `scoring`, `push`,
`all`), a reason missing or over 200 characters, or `retry_after_sec` out of range. Nothing was paused.

**After** you pause: the probe gives `503` for the scope, and config lists it. The refusals show on the access
lines:

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND jsonPayload.message="http" AND jsonPayload.code="maintenance"' \
  "${L[@]}" --freshness=1h --limit=50 --format='value(timestamp,resource.labels.service_name,jsonPayload.route,jsonPayload.status)'
```

Expect **RYFT · 5xx over 2 %** to fire for api or ingest while `sync`, `training`, `imports`, `connections`
or `all` is paused and testers are active. The app's `503`s count as 5xx. That is the pause, not a fault.
A `connections` pause of over 36 hours can raise the notice `connect no data`, because `last_data_at` waits
for the resume.

Resume (a reason is required here too; `204` also when the scope wasn't paused):

```bash
adm -X DELETE "$API/v1/admin/maintenance/sync" -d '{"reason": "Maintenance done, ticket OPS-31"}' -w '%{http_code}\n'   # 204
adm "$API/v1/admin/maintenance" | jq                           # {"paused": []}
```

**After** you resume: the probe is back to `400`, and config's `maintenance.paused` is `[]`. The app's next
retry goes through. A repeat of something stored before the pause answers `200` with
`X-RYFT-Already-Stored: true`, so one copy is kept.

**Scoring catches up by itself.** The next tick after the resume (every 15 minutes) drains `scoring_deferred`
first, oldest first, in batches of 100, through the same idempotent handler (D100), before its own pass.
Events that arrive after the resume are scored at once. Check that the queue is drained (only a blocked
account's rows stay):

```sql
BEGIN READ ONLY;
SELECT u.blocked_at IS NOT NULL AS blocked, count(*) AS waiting, min(d.received_at) AS oldest
  FROM scoring_deferred d JOIN users u ON u.id = d.user_id GROUP BY 1;
-- drained: no row with blocked = false. Rows that sit through two ticks: the log read below
ROLLBACK;
```

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="scoring" AND (jsonPayload.message="tick" OR jsonPayload.message="replay a deferred scoring event" OR jsonPayload.message="a deferred scoring event does not decode")' \
  "${L[@]}" --freshness=1h --limit=20 --format='value(timestamp,jsonPayload.message,jsonPayload.result,jsonPayload.err)'
                                       # tick result ok and no replay errors: the drain went through
```

A row that keeps failing stays and is retried once per tick. Don't delete it: it is an event the handler
can't score (**When a tester's scores do not appear**). For `push`, the skipped pushes show as notify's
`push decision` lines with `reason` `paused`. For `connections`, the inbox shows the rows waiting and then
draining:

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="notify" AND jsonPayload.message="push decision" AND jsonPayload.reason="paused"' \
  "${L[@]}" --freshness=1d --limit=50 --format='value(timestamp,jsonPayload.trigger,jsonPayload.category)'
```

```sql
BEGIN READ ONLY;
SELECT provider, state, count(*), min(received_at) AS oldest FROM provider_inbox
 WHERE state = 'pending' GROUP BY 1, 2;      -- grows during a connections pause, falls after the resume's ticks
ROLLBACK;
```

#### Block and unblock an account

A block puts one account on hold. From its next request on, also in a session already signed in, every user
route of api and ingest answers `403 account_blocked`. **Nothing is deleted.** While the block lasts, no push is
sent to the account, and its scoring, coaching and provider processing wait (kept, processed after the
unblock). Retention purges, the erasure after a withdrawal and account deletion keep running.

**The narrow path** is all a blocked account can still do: every `DELETE` on api (account deletion, the consent
withdrawal, a connection, each per-item delete), `POST /v1/me/ai-consent` with `declined` only, `POST
/v1/me/apple-authorization` (for the deletion), the exports (`GET /v1/me/nutrition-export`, `GET
/v1/me/hydration-export`, `GET /v1/coach/decisions`, `GET /v1/coach/notes`) and the three App Attest routes.
`GET /v1/config`, `GET /v1/me` and every sync are refused. The app shows the block screen with export,
withdrawal and deletion.

**Old builds** don't know `account_blocked`. A build from before the public beta build may drop its queued
edits on the code-less `403`. The server keeps everything, but edits held only on the device can be lost.
Block such an account only when that is acceptable, and tell the tester.

**Before:** find the account and note its id (`GET /v1/admin/users/{id}` takes the first 8 hex digits; `409`
when they are ambiguous). The user view doesn't show the block, so read it from the database:

```bash
adm "$API/v1/admin/users/<first 8 digits>" | jq '{id, created_at, provider}'
```

```sql
BEGIN READ ONLY;
SELECT id, blocked_at FROM users WHERE id = '<user uuid>';     -- blocked_at null: not blocked
ROLLBACK;
```

Block, and unblock. The reason is required both ways (1–200 characters). The change and its audit row commit in
one transaction. A repeat is `204` and is audited again.

```bash
adm -X POST   "$API/v1/admin/users/<id>/block" -d '{"reason": "Abuse of the feedback form, ticket 2026-118"}' -w '%{http_code}\n'   # 204
adm -X DELETE "$API/v1/admin/users/<id>/block" -d '{"reason": "Resolved with the tester, ticket 2026-118"}' -w '%{http_code}\n'  # 204
```

`404` means no such account, and `422` means the reason is missing or too long. Nothing changed.

**After:** `blocked_at` is set, or null again after an unblock (the SQL above). The account's refusals show on
the access lines (`jsonPayload.code="account_blocked"`, the read above with that code; the line has no user
id). After an unblock, the app sends `GET /v1/config`, `GET /v1/me`, then its outbox in order. The next tick
drains the account's deferred scoring events (the queue SQL above: its `blocked = true` row goes), and held
inbox rows are processed.

**The audit** (read-only). Every block, unblock, pause and resume, with actor, status, request id and reason:

```bash
adm "$API/v1/admin/audit?since=2026-12-25" \
  | jq -c '.[] | select(.action | test("/block$|^(POST|DELETE) /v1/admin/maintenance/")) | {at, actor, action, target_user, status, details}'
```

```sql
BEGIN READ ONLY;
SELECT at, action, target_user, status, request_id, key_fingerprint, actor_user, details
  FROM admin_audit
 WHERE action LIKE '% /v1/admin/users/{id}/block' OR action LIKE '% /v1/admin/maintenance/{scope}'
 ORDER BY at DESC LIMIT 50;
ROLLBACK;
```

#### Minimum build

`APP_MIN_BUILD_SOFT` and `APP_MIN_BUILD_HARD` are compared with the app's `X-RYFT-App-Build` (CFBundleVersion,
for example `20261224.101500`), component by component. A request without the header, with a malformed one, or
while the minimum is empty is always admitted. **Soft** never refuses: `GET /v1/config` → `app_update.state`
says `soft` and the app shows a dismissable hint. **Hard** answers `403 update_required` on every user route
except `GET /v1/config` and the narrow path. The app shows the update screen.

**Git is the only way.** Set them in `deploy/run/config.env` in a PR. Its merge makes `deploy.yml` roll api
and ingest. Never `gcloud run services update`. Both lines are in `config.env` and empty by default.
`make cloudrun-check` (CI's `manifests` job) refuses a value that isn't a build, and a hard minimum above the
soft one. So a hard minimum always comes with a soft one at or above it.

**Soft first, always.** Set `APP_MIN_BUILD_SOFT` to the fixed build once it is in TestFlight. Let testers update.

**Hard only for a critical problem** (data loss, wrong scores, a privacy fault in an old build), and only when
both hold:
1. the fixed build is **available to the affected testers in TestFlight now** (they can install it), and
2. it is **at or above the first build that handles `update_required`** (the public beta build).

Otherwise don't set it. An older build reads `update_required` as a `403` without a code and **may drop its
queued edits**. Tell the affected testers before the merge.

```bash
# the PR: one line each in deploy/run/config.env
#   APP_MIN_BUILD_SOFT=20260119.090000
#   APP_MIN_BUILD_HARD=                 # empty unless the two conditions above hold; never above the soft one
make cloudrun-check                     # green, then the PR; its merge rolls api and ingest
```

**After the deploy:** each api and ingest instance logs the minimums at start. An ERROR line `app min build`
means a malformed value, which counts as empty (no minimum). Fix it in a PR.

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND jsonPayload.message="app min build"' \
  "${L[@]}" --freshness=1d --limit=6 --format='value(timestamp,severity,resource.labels.service_name,resource.labels.revision_name,jsonPayload.soft,jsonPayload.hard,jsonPayload.err)'
# the probe's sm, with a build header: app_update.state soft or hard below the minimum, none at or above it
sm -H 'X-RYFT-App-Build: 20260101.000000' "$API/v1/config" | jq .app_update
```

`make smoke-prod` sends no build header, so a minimum never fails it. **Roll back** by emptying the value in a
PR (`APP_MIN_BUILD_HARD=`). The merge rolls the services, and the next request is admitted.

#### When the state can't be read

A failed or slow (over 3 s) read of the pause state **pauses that scope**: its routes answer `503 maintenance`
with `state: "unknown"` and `Retry-After: 30`. Other scopes and the never-paused routes still answer. Scoring
skips its pass and lets Pub/Sub redeliver the event. Notify sends nothing and lets Pub/Sub retry. So **RYFT ·
5xx over 2 %** fires, and after 5 minutes **Event backlog** fires too. A failed block read fails that request
as before (`503`).

What to check, in order:

```bash
# 1. Which service, which scope, which error:
gcloud logging read 'resource.type="cloud_run_revision" AND jsonPayload.message="maintenance state unknown"' \
  "${L[@]}" --freshness=1h --limit=20 --format='value(timestamp,resource.labels.service_name,jsonPayload.scope,jsonPayload.err)'
# 2. Whether the api reads it (500 here when it can't):
adm "$API/v1/admin/maintenance" -w '\n%{http_code}\n'
# 3. The database behind it: /health/ready, then Supabase's status (Supabase pause or outage)
curl -sS -o /dev/null -w '%{http_code}\n' "$API/health/ready"
```

```sql
-- 4. The table and its grants (as the owner, read-only):
BEGIN READ ONLY;
SELECT scope, retry_after_sec, paused_at FROM maintenance_pauses;
SELECT grantee, privilege_type FROM information_schema.role_table_grants WHERE table_name = 'maintenance_pauses';
--   SELECT for ryft_ingest, ryft_scoring, ryft_notify; all four for ryft_api (migration 0124)
SELECT policyname, roles FROM pg_policies WHERE tablename = 'maintenance_pauses';
ROLLBACK;
```

A timeout or connection error is the database (Supabase, the pooler). A `permission denied` is a grant or a
policy, after a migration or a role change: restore it with a new migration, never by hand. A row with a
scope this build doesn't know is ignored and never causes this.

**Never "fix" it by deleting rows.** Don't delete from `maintenance_pauses` (the resume does that, with its
audit), don't touch `users.blocked_at` (only the block routes do, with their audit), and never delete from
`scoring_deferred` (those are events not yet scored: deleting them loses scores). When the admin routes can't
answer, the api or the database is the problem: fix that first. Then resume or unblock through the routes. If
you think a row must change by hand, stop and decide it with a decision file first.

#### Invite and the Garmin cap

- **The invite stays off.** `BETA_GATE=off` in `deploy/run/config.env`, so `GET /v1/config` →
  `invite_required` is `false`, and no one is asked for a code. Switching it on goes through **The beta gate:
  warn, then on** above (a PR to `warn` first, never straight to `on`).
- **The Garmin cap** is `CONNECT_GARMIN_USER_CAP` in `deploy/run/config.env`, currently `1` (the owner's account,
  D457). The owner's decision is 100. That is a PR, not done here. `check_cloudrun.py` requires `1` while
  `CONNECT_GARMIN_PREVIEW=on`, so the raise goes with, or after, the publication PR that sets the preview `off`
  (and its privacy text, **Direct connections**). A full cap is not an error: the app sees
  `available[].accepting: false` and keeps Apple Health (**Direct connections → The cap**).

## Workout copies (RFT-216)

1. Run [workout_copies_counts.sql](../scripts/sql/workout_copies_counts.sql) in the Supabase SQL editor.
   It returns aggregate counts of accounts, account-local days and extra visible recordings by pair shape.
   The fingerprint matches split at 2026-11-05 00:00 UTC using the newer upload's creation time. The
   ambiguous shape counts D146 candidate pairs outside the fingerprint. The maximum is the largest group
   linked by D146 or D147 on one account's local day. The dry run evaluates every pair in each candidate
   component and reports the groups that can actually be folded.
2. Keep the production correction disabled until the reviewed matcher and sync ordering have deployed.
   After `deploy.yml` succeeds and migration 0108 is live, create a one-off job from the live ingest
   service image. Cloud Run sets `CLOUD_RUN_JOB`. The job uses ingest's database role and defaults to
   enforcing consent.

```bash
P=ryftlab-prod R=europe-west1
IMG=$(gcloud run services describe ingest --region=$R --project=$P --format='value(spec.template.spec.containers[0].image)')
DBURL=$(gcloud run services describe ingest --region=$R --project=$P --format=json \
  | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="DATABASE_URL") | .value')
PWV=$(sed -n 's/.*name: db-password-ingest, key: "\([0-9]*\)".*/\1/p' deploy/run/ingest.yaml)
gcloud run jobs create fold-workouts --region=$R --project=$P --image="$IMG" \
  --service-account=ryft-ingest@ryftlab-prod.iam.gserviceaccount.com \
  --set-env-vars="^|^DATABASE_URL=$DBURL|LOG_LEVEL=info" \
  --set-secrets="PGPASSWORD=db-password-ingest:$PWV" \
  --args=fold-workouts,-dry-run --max-retries=0 --task-timeout=3600s --cpu=1 --memory=512Mi
gcloud run jobs execute fold-workouts --region=$R --project=$P --wait
```

3. In Logs Explorer, filter on `resource.type="cloud_run_job" AND resource.labels.job_name="fold-workouts"`.
   Read the last application line, `would fold <n> workouts in <g> groups on <d> days of <a> of <N> accounts,
   <m> ambiguous groups left intact, <s> skipped without consent, <t> skipped deleted, <f> failed`.
   Days count distinct local start dates of the kept workouts per account. Review the dry-run counts,
   including ambiguous groups and deleted-account skips, before running the correction with `-all`.
   Proceed when there are zero failures.

```bash
gcloud run jobs update fold-workouts --region=$R --project=$P --args=fold-workouts,-all
gcloud run jobs execute fold-workouts --region=$R --project=$P --wait
```

4. Read the corresponding `folded` summary. A failed account rolls back its changes and the job continues
   with the other accounts. An execution with failures exits 1. Rerun the same execution command after
   resolving the failure. Ingest's outbox sweep sends the queued work for rescoring. Delete the job when done.

```bash
gcloud run jobs delete fold-workouts --region=$R --project=$P --quiet
```

Use `-user` only for a local run. A local scoped run can print the date and count of each group.

## Recovery stuck low (RL D.2)

Run [low_recovery_counts.sql](../scripts/sql/low_recovery_counts.sql) in the Supabase SQL editor.
The read-only query returns counts by date only (class 8). It excludes deleted accounts and the smoke
account. No account identifiers or individual scores leave the query.

| Column | Meaning |
| --- | --- |
| `day` | One of the last 28 dates through `current_date`, using each account's local score date. |
| `scored` | Accounts with Recovery of at least 1 that day. A missing or zero score never counts. |
| `low_5_of_7` | Accounts with Recovery of 1–33 on at least five of the seven calendar days ending that day, including days still calibrating. |
| `never_left_low` | Accounts with a score in the seven days ending that day and at least seven calibrated scored days in their entire history through that date, all below 34. |

The SQL editor uses UTC for `current_date`, while `day` is local to each account. East of UTC, a new
local date appears only after midnight UTC. The last row is partial while morning syncs arrive.
Read the trend from the preceding rows.

For the last column, count days out of calibration and days marked `no_hrv` or `no_rhr`. Waiting alone
cannot fill those gaps. Rows marked `calibrating` before migration 0027 have a NULL `calibrating_reason`
and count as still calibrating until [rescored](#rescoring). Both low counts can include an account
with no score on the report date. An account drops out of `never_left_low` seven days after its last score.

If `never_left_low` is non-zero, investigate with the owner. For an account identified separately, run
`scripts/user.sh <id>` and check how its nights were scored, including missing signals and the baselines
behind each low score. Scoring constants require the owner's approval.

## Rescoring

**After a scoring rule or constant changed** (`SCORING.md`), history is rescored per account:
`POST /v1/recompute` with that account's own access token (API.md; up to 400 days, one request a
minute), as in **Upgrading** below. `scripts/rescore_all.sh` runs `scoring rescore` through kubectl
only (the cluster is gone, D246). Locally: `RESCORE_LOCAL=1 scripts/rescore_all.sh 30` (each user's
last 30 days, oldest first; the log shows `user rescored … n of N`, then `rescore done`).

Model 2026.12.3 needs the same one-off 455-day rescore after deploy as 2026.12.2. So does model 2026.12.4 (D434: no
recovery without a night, carried resting HR out of the baseline); until it has run, older days keep their recovery
and the next sync's days are scored under the new rule against baselines the rescore has not moved yet.

Model 2026.12.5 (D257, D468 step 4: overnight HRV per method, SDNN and RMSSD apart) needs the same one-off 455-day
rescore for every account, with its own approval from the owner. Until it has run, older days keep their HRV, baseline
and recovery under 2026.12.4, and new days choose their method against the stored, unlabelled (SDNN) history. Only
accounts with direct Garmin HRV (`hrv_rmssd` rows) can move; every other account rescores to the same numbers
(`TestOvernightMetricEffect`).

**Rolling 2026.12.5 back to 2026.12.4.** The 2026.12.4 image reads the stored rows (an RMSSD `hrv_ms` reads back as
stored; drivers and N2R read the `rmssd` label), but its upsert does not write `hrv_metric`, and its baseline counts
every `hrv_ms` as SDNN. So, in this order: revert the PR and let `deploy.yml` roll the services; then, once the
2026.12.5 revisions of scoring and api have no traffic left (`gcloud run services describe scoring --region=$R
--project=$P --format='value(status.traffic)'`, and the same for `api`: 100 % on the new revision; a push still in flight to the old one
could write a label again), in the Supabase SQL editor of production, as postgres:
`UPDATE public.daily_scores SET hrv_metric = NULL WHERE hrv_metric = 'rmssd';`; then the 455-day rescore above. A
2026.12.4 rescore without the clear writes the SDNN value under the old `rmssd` label, and N2R then reads an SDNN as
RMSSD. After clear and rescore every `daily_scores` row equals a 2026.12.4 run from scratch (proved on main at
2026.12.4, throwaway PR #499). N2R's stored `nutrition.daily_biometric_baselines` are not rebuilt by the rescore: the
ones written under 2026.12.5 keep the RMSSD nights they read then, until N2R next writes them.

**Checking 2026.12.5 after the deploy and the recompute (D479).** Read only. Status and counts, never a value or an
account. Never request a Garmin re-delivery (D475) because a screen is empty: a missing night is reported as missing.

Every run of this check, the first and any later re-check, needs its own approval from the owner.

1. **Pilot account, local wake days 2026-12-24 to 2026-12-30: the bounded check of #524** (**Garmin: the bounded
   check of 24–30 Dec**). Run it from a checkout of #524's reviewed head (`5643a8b92da1aa39c98a965b2ebcbfd9fa167626`; its scripts equal
   those of `15018a90`, the run of 2026-12-31)
   or of main once #524 has merged, from the repository root: `scripts/garmin_inventory_check/check.sh`. It asks for the
   account ID on a hidden prompt (never an argument, never printed) and reads only that account, those seven days
   and the night windows that end on them (from the evening of 23 Dec). Do not use #500's `-inventory` for this: it
   reads the account's whole history. Its two tables, each in a READ ONLY transaction:
   - **Storage (`ryft_ingest`, what scoring reads), per wake day × source:** `window`, `night_source`, `rmssd`,
     `rmssd_n`, `summary_n`, `summary_in_win_n`, `rmssd_points_n`, `sdnn`, `sdnn_n`, `resp_n`, `spo2_n` and the
     `win_*_n` counts inside the night window; deliveries by arrival day (labelled as such) with their state counts.
   - **The stored score (`ryft_api`, read from the database), per wake day:** `score_row`, `model`, `hrv_ms` (yes/no),
     `hrv_metric_db`, `recovery` (yes/no).

   Read it like this:
   - **A valid Garmin summary inside the night window and no competing HRV method** (`garmin-direct`
     `summary_in_win_n` ≥ 1, `win_sdnn_n` 0 on both source rows): expect `model 2026.12.5`, `hrv_ms yes`,
     `hrv_metric_db rmssd`.
   - **No measurement in the window** (no summary in the window, no `win_sdnn_n`; Garmin's 5-minute points in
     `win_rmssd_points_n` are no reading): HRV stays empty, `hrv_ms no`. List these days separately. Do not trigger a
     new delivery. A day marked `unknown` is undecidable from the rows and is listed as such.
   - **Both methods in the window** (`win_sdnn_n` ≥ 1 and a summary in the window): the method used on more scored
     days of the 30 calendar days before decides (`rmssd` on a tie). The stored `hrv_metric_db` shows the pick; it is
     never a mix. Do not widen the pilot check to read those 30 days.

   These are rows read from the database. The API's answer (`GET /v1/days/{day}`: `coverage.hrv_metric` `rmssd` and the
   HRV value) is a separate proof, on the device (TestFlight: "Health → HRV" and "Today → Recovery" for the same day
   show the same method), and is listed apart from the database rows.
2. **Every account, by the run's own decisions.** The job decides each account when it reaches it: it skips one
   without a health processing consent in force then (`user skipped, no consent`), or rescores the 455 local dates up
   to that account's today then and logs the first one (`user rescored`, `from`). A failure logs `rescore user` or
   `load user`. Neither the run's start time nor the zone or consent the account has at the check can rebuild that:
   a run started at 23:59:50 that reaches a Berlin account at 00:00:10 rescores from one day later, and a zone or a
   consent changed since then moves nothing the job did.

   Where the decision is kept today: only in the job's log lines in Cloud Logging (`ryft-logs`, 14 days), by
   account. The database keeps no run reference. `users.sleep_base_reconciled_model` says only that some run of the
   model reached the account; it keeps no first day, no run and no success. So the check must run within 14 days
   of the execution. A durable run ledger is a proposal for the owner (D479, migration 0136 if approved), not built.

   From the repository root, with `gcloud auth login` (Logs Viewer and Secret Manager read on `ryftlab-prod`), psql and
   jq: `scripts/model_2026_12_5_check/check.sh <EXECUTION>` (the name from
   `gcloud run jobs executions list --job=rescore --region=$R --project=$P`, before or after the job is deleted). It
   reads that execution's log lines and keeps each account's decision and first day in the pipe to psql (stdin, never
   an argument, a file or output). Then, as `ryft_api` in one READ ONLY transaction, it prints counts only:
   - **The run reference:** `run_done` (exactly one `rescore done` line), `users_logged` and `decisions_logged`.
   - **Days:** `run | consent_now | part | model | label | has_hrv | days | accounts`. For `run rescored`, each
     account's own window is its logged first day to first day + 454 local dates: `window` should be all
     `2026.12.5` (an `rmssd` label only there), `before_window` keeps its model, and `after_window` holds days the
     deployed service scored since, also `2026.12.5`.
   - **Accounts:** `run | consent_now | accounts`, with or without days.

   `run` is the job's decision: `rescored`, `skipped` or `failed`. `unclear` means no line, two different lines for
   the account, a rescored line without a valid first day, or no run reference at all (the logs gone). It is counted,
   never guessed. `consent_now` is the consent in force at the check, a separate column. A `rescored` account with
   `consent_now none` withdrew after the job; a `skipped` one with `in_force` granted after it. An unclear account or an
   edge day never triggers a rerun by itself: a rerun is the owner's own decision.
   `TestModelCheckIsTheRunsDecisionOnPostgres` covers an account reached after midnight, a zone changed after the run,
   a consent withdrawn after it, a skip with a later grant, and an unclear account.

**The learned sleep base goes first (D340).** Before an account's range, the job reconciles its learned sleep base
with the current learner (`scoring.ReconcileLearnedBase`, no migration): it rescores the learner's 31 dates through
today with the base in use, then learns from them. An estimate the measured nights confirm is stored as the weekly
estimate stores it; one they cannot confirm (an older model learned it from phone nights, D340) is dropped, and a
base not set by hand goes back to the default 460. A base set by hand is never changed. The range then runs with
the base this leaves (when the base moved, a `-days` below 31 is widened to the window). The log line `sleep baseline
reconciled` carries the `outcome` (`applied`, `kept`, `reset`, `insufficient`), never minutes. A rerun is safe and
repeats both steps from the rows the first run left; an account whose nights sit at the recovery threshold can end on
another base then (D340).

**Every account on GCP: a one-off Cloud Run job (D337).** `scoring rescore` runs as a Cloud Run job
(`CLOUD_RUN_JOB`) with the live scoring image, serving policy, service account and database role.
The job uses `PRIVACY_POLICY_VERSION` from the serving scoring revision to gate named processing. The operator
creates it, runs it once and deletes it; nothing in git or Terraform keeps it. In zsh, from the
repository root on an up-to-date main, after the deploy that should be rescored for:

```bash
P=ryftlab-prod R=europe-west1
IMG=$(gcloud run services describe scoring --region=$R --project=$P --format='value(spec.template.spec.containers[0].image)')
DBURL=$(gcloud run services describe scoring --region=$R --project=$P --format=json \
  | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="DATABASE_URL") | .value')   # no password in it
POLICY=$(gcloud run services describe scoring --region=$R --project=$P --format=json \
  | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="PRIVACY_POLICY_VERSION") | .value')
PWV=$(sed -n 's/.*name: db-password-scoring, key: "\([0-9]*\)".*/\1/p' deploy/run/scoring.yaml)  # the pinned version
gcloud run jobs create rescore --region=$R --project=$P --image="$IMG" \
  --service-account=ryft-scoring@ryftlab-prod.iam.gserviceaccount.com \
  --set-env-vars="^|^DATABASE_URL=$DBURL|PRIVACY_POLICY_VERSION=$POLICY|LOG_LEVEL=info" \
  --set-secrets="PGPASSWORD=db-password-scoring:$PWV" \
  --args=rescore,-days,455 --max-retries=0 --task-timeout=3600s --cpu=1 --memory=512Mi
gcloud run jobs execute rescore --region=$R --project=$P --wait
gcloud run jobs delete rescore --region=$R --project=$P --quiet
```

**Why 455 days (D339).** `-days` counts dates back from each user's local today, today included; it takes 1 to 455
and defaults to 455. RYFT Age keeps 52 weekly rows, each from a 91-day window: the read ends yesterday, its newest
closed week is the Sunday on or before that (up to 6 days earlier), the oldest kept week ends 357 days before it, and
its window starts 90 days before that, which is at most 454 days before today, so 455 dates
(`ryftage.RescoreDays`, pinned by a test). The scoring engine takes at most 400 days per call (`MaxRangeDays`), so the
job runs each user's range as consecutive chunks of at most 400 days, oldest first (455 days: a chunk of 400, then
one of 55; the log line `user rescored` carries `chunks`).

**Stored weeks wait for their window.** The age read leaves a stored week as it is, neither rewriting nor deleting
it, while any of its 91 window days still has a day row scored before model 2026.12.3 (`ryftage.FirstZoneModel`;
2026.12.1 until 2026.12.3 moved the resting-HR fallback behind the zone minutes, D341); a week that was never stored is
computed from what exists. Until the rescore has reached a week's window, the app sees the week as stored; once it
has, the next read rewrites it under the new model (and deletes it only if its inputs now say so). A run that stopped
part way (a `failed` above 0, a job timeout) is retried with the same command: the weeks whose windows the earlier
run completed are rewritten, the others keep waiting, and rescoring is idempotent.

`execute --wait` ends with the execution's result; the log's last line is `rescore done` with
`users`, `skipped` (no consent), `failed` and `model_version` (Logs Explorer:
`resource.type="cloud_run_job" AND resource.labels.job_name="rescore"`). A `failed` above 0 exits 1:
rerun the execute (a rescore is idempotent), then delete. It writes only what scoring writes on a
sync, under the same gates (consent, the RYFT Age grant for the day keys).

Days scored before their history (a backfill newest first, a late sample) need no rescore by hand:
scoring re-scores the days after a changed day itself, a retried event included (log `rescored days
after a history change`), and its tick's scoring pass picks up about 50 days a pass whose
`baseline_days` (or one of its two counts) is behind their stored history or whose baseline is
missing (log `rescored days behind their history`). A user whose re-score there failed is left until
their next local day (the error is logged). Only users who synced in the last 48 hours get the pass;
the others get it with their next sync, or now with `POST /v1/recompute`. A scoring letter replayed
with `scripts/dlq.sh replay` (**GCP → Dead letters and the outbox**) arrives as a redelivery: like a
retry, it re-scores the days after its days and finishes what its failed attempts began, so no
recompute is needed after a replay.

**Learned sleep baseline** (`SCORING.md` → Sleep): scoring's tick estimates it every Sunday from
04:00 local on its own. Running it for every user at once (`scoring learn-baselines`) has no Cloud
Run runner either (D246). Locally: `podman compose exec -T scoring /app learn-baselines`. Its log
ends with `learn-baselines done` and the counts `applied` (the baseline moved; that user's last
7 days were rescored), `kept`, `insufficient` and `failed`. Users who set their baseline by hand
keep it.

### Nutrition-to-Recovery nights (api n2r-recompute)

After the API deploy with N2R 1.2.0, use the live API image and database role to refresh stored nights beyond
the regular tick's two-day range. The job includes today in each account's local calendar and handles 30–120
days (default 60). It runs oldest first for dates with daily scores, under the current policy and Nutrition
rollout. The database supplies the flag state. Each account is rebuilt in one transaction. The job resets
the learned caffeine half-life and calibration watermark, clears pairs inside the window and clears pairs with
unverified provenance outside it. Tuning uses rewritten pairs and any verified pairs within each night's
29-day lookback (D354). Nights older than `-days` keep their scores and any verified exposure pairs.
Each account's rebuild first takes the account's apply lock (D375), the one `/v1/sync`, consent grants and
withdrawals, profile edits and the other account writes take: for that account they wait until its rebuild commits
(seconds in practice, two minutes at most; a RYFT Age save answers 503 with `Retry-After`). Run the job off-peak.
A consent lost during a rebuild fails the account and rolls it back. The reset holds the profile row the API's minute tick locks. The tick may log `nutrition calibration pass failed`
on its 8 s timeout and retries next minute. Each account has two minutes. An account that runs out of time
rolls back and counts as `failed`. Rewritten nights use the job's start as `processed_at`, so each later night
in the rebuild sees the earlier ones. Run this one-off job from the repository root after deployment.
After the 1.2.0 deploy it is required, not optional, once `deploy.yml` is green and no older api revision serves:
the live path already ignores half-lives learned before 1.2.0 (D375), but only the job rewrites the stored
nights at 1.2.0, and it clears anything an older revision tuned while the rollout overlapped (D354, D375).

```bash
P=ryftlab-prod R=europe-west1
IMG=$(gcloud run services describe api --region=$R --project=$P --format='value(spec.template.spec.containers[0].image)')
DBURL=$(gcloud run services describe api --region=$R --project=$P --format=json \
  | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="DATABASE_URL") | .value')
POLICY=$(gcloud run services describe api --region=$R --project=$P --format=json \
  | jq -r '.spec.template.spec.containers[0].env[] | select(.name=="PRIVACY_POLICY_VERSION") | .value')
PWV=$(sed -n 's/.*name: db-password-api, key: "\([0-9]*\)".*/\1/p' deploy/run/api.yaml)
gcloud run jobs create n2r-recompute --region=$R --project=$P --image="$IMG" \
  --service-account=ryft-api@ryftlab-prod.iam.gserviceaccount.com \
  --set-env-vars="^|^DATABASE_URL=$DBURL|PRIVACY_POLICY_VERSION=$POLICY|LOG_LEVEL=info" \
  --set-secrets="PGPASSWORD=db-password-api:$PWV" \
  --args=n2r-recompute,-days,60 --max-retries=0 --task-timeout=3600s --cpu=1 --memory=512Mi
gcloud run jobs execute n2r-recompute --region=$R --project=$P --wait
gcloud run jobs delete n2r-recompute --region=$R --project=$P --quiet
```

Look for `n2r recompute done` with the aggregate `accounts`, `nights`, `no_consent`, `failed` and
`n2r_version`. Each account must still be in the rollout when its rebuild transaction starts. An enrolled
account in the rollout without current consent counts toward `no_consent`. After a new privacy version,
run the job again (create, execute, delete) once those accounts have consented. If an account fails, the job exits 1. Retry the execution
before deleting the job. A failed account is rolled back whole; a retry rebuilds it from the same reset and gives
the same result.

## RYFT Age

Migration 0084 ships `age.enabled` at 0% with an empty allow-list. A flag-off account gets
`404`. An adult smoke account on the allow-list gets `403 consent_required` until the
account consents to a version that names RYFT Age (2026-12-01 is the first, D337). The smoke (`scripts/smoke.sh`, the Go smoke of
the deploy) expects `403 consent_required` only while the current `PRIVACY_POLICY_VERSION` is not in
`model.NamesRyftAge`, and `200` with a `status` once it is, so a naming version's deploy needs no change to the smoke.

The API recalculates the headline through yesterday and saves due closed weeks on read.
Everything RYFT Age computes or stores for a date needs a birth year with
`year(date) - birth_year >= 19` (D336): the year-only birth date cannot tell 17 from 18 in
the year someone turns 18, so the app sees `unavailable` until the calendar year of
yesterday is 19 years past the birth year.

**What erases what (D336).** Two kinds of derived data need a consent that names RYFT Age:
the weekly rows (`ryft_age_weeks`) and the per-day keys `heart_zone_minutes` and
`hr_minutes_awake` in `daily_scores.details`.

| Event | Weekly rows | Day keys |
|---|---|---|
| Consent withdrawal (`DELETE /v1/me/consent`) | all deleted, in its transaction | all stripped, in the same transaction |
| `PATCH /v1/me` that changes `sex`, `weight_kg` (either can be cleared) or `birth_year` (it can be changed, never cleared) | all deleted, in its transaction; rebuilt on the next read | a birth year change strips the days the new year fails |
| The API tick, `ryft age sweep`, every 15 minutes | deleted for an account whose current grant does not name RYFT Age or that has no birth year, and for a week that fails the rule | stripped by the same two conditions, by the day's year |
| `GET /v1/age` saving its due weeks (on every answer with a value, also with none due) | refused, nothing written and no value sent, when the grant, the birth year, the sex or the weight (or its time) changed since the read (`ryft age weeks not saved`, reasons in OBSERVABILITY.md) | none |
| Account merge | the source account's rows are dropped (counted); the destination recomputes on read | the source account is erased with its day rows |
| `age.enabled` off | kept, unread and unwritten | untouched: the day keys are a day measure of their own for consenting adults, not tied to the flag |

The strip is the API's only write to `daily_scores` and reaches `details` alone (migration
0085, `GRANT UPDATE (details) ON daily_scores TO ryft_api`). It leaves every other key and
column.

**The sweep (`ryft age sweep`).** It selects, from `users`, up to 100 accounts that still hold a week or a day key
their cutoff refuses (no birth year or a current consent that does not name RYFT Age: everything; otherwise what
lies before 1 January of birth year + 19), then deletes and strips per account by its primary key (one round trip
and one transaction each), under a deadline of its own of 8 s inside the tick's 45 s. A swept account no longer
matches, so a backlog is worked off over the next ticks, and a tick that finds nothing writes nothing. It reads only
the day rows that hold either key, through the partial index `daily_scores_ryft_age_keys` (migration 0085, built
while it matches no row): an account with no key costs the tick no day row. The store writes the index's predicate
in the same form (`hasHeartZoneKeysSQL`); the two change together. One account that fails does not stop the others:
the sweep goes through every selected account, then returns the first error.

**A failing sweep is a failing tick.** The sweep's error makes the tick `result` `error`, and "RYFT · Tick missing"
(a tick of `result` ok for 45 minutes) opens on it, so the alert reads: Logs Explorer `jsonPayload.message="tick: step
failed" AND jsonPayload.step="ryft age sweep"`. `err` is `RYFT Age store operation failed` (a database error: the
cause is in no log, by design; read the database's own log or run the sweep's `SELECT` by hand) or `the RYFT Age
sweep ran out of time, the next tick goes on` (the backlog or the database is slow: the next tick continues; if it
repeats, the accounts' day rows have outgrown the deadline: check that `daily_scores_ryft_age_keys` exists and that
the sweep's `SELECT` uses it with `EXPLAIN`).

**After every deploy that carries this PR (and the first one, which carries migration 0085):** the sweep is the
canary, because it is the one step whose failure takes the tick down. First check the grant as the database owner:

```sql
SELECT has_column_privilege('ryft_api', 'public.daily_scores', 'details', 'UPDATE') AS strip,
       has_table_privilege('ryft_api', 'public.ryft_age_weeks', 'DELETE')            AS weeks;
```

Both `true`. Then watch the first tick after the deploy (within 15 minutes; `gcloud scheduler jobs run ryft-tick
--location=europe-west1 --project=ryftlab-prod` forces one): `tick` with `result` ok and no `tick: step failed` for
`ryft age sweep`. A step that fails on the first tick with a grant that reads `false` is migration 0085 not applied
(the deploy's migrate job): fix that, do not roll the api back for it.

**Going live (D337).** The first naming version is **2026-12-01**. Its merge puts it into force
and asks every user to consent again. Days scored before an account's grant gain the two day keys
only on a rescore, and **the app does not rescore on a grant** (it only syncs; its Profile →
"Rescore the last 90 days" sends `POST /v1/recompute` for 90 days). So, in this order:
1. Before the merge: the smoke account's consent to 2026-12-01 (`scripts/sql/consent_smoke_account.sql`,
   **Forward**), then the merge, with nothing else merged in between; `deploy.yml` rolls the services
   with the new version and ships the page.
2. Each tester consents in the app (the consent sheet opens at the next start).
3. Rescore every account: **Rescoring → Every account on GCP**, after the consents that should get
   the keys (an account without the new grant is rescored without them; run it again later for
   late consents, or let that tester tap "Rescore the last 90 days", which leaves the window's
   oldest day without the keys).
4. `age.enabled` to 100 % (**Feature flags**): `adm -X PUT "$API/v1/admin/flags/age.enabled" -d
   '{"enabled": true, "rollout_pct": 100}'`. Kill switch: `{"enabled": false, "rollout_pct": 100}`.
   The app has no RYFT Age screen yet (app RFT-142), so until it ships the flag only opens
   `GET /v1/age` to clients that call it.

Account merges drop the source account's derived weeks and the destination's history recomputes
when read after its rescore.

**Export on request (GDPR Art. 15) while the flag is off.** The account's weeks are not
readable in the app then. Run this as the database owner in the Supabase SQL editor,
replacing `<user-id>`; it returns one JSON array in the `history` shape of `API.md` (newest
first, rounded as the API rounds, the check digest never selected). `components` come out
as stored, with unrounded years: the fuller answer, the app's tenths are their
presentation. The per-day keys are in the account's day rows (`details`) for the same
request.

```sql
SELECT coalesce(jsonb_agg(jsonb_build_object(
         'week_end', week_end, 'window_from', window_from, 'status', status,
         'age', round(age::numeric, 1), 'chronological_age', chronological_age,
         'delta', round(delta::numeric, 1),
         'interval', CASE WHEN interval_low IS NULL THEN NULL
                          ELSE jsonb_build_object('low', round(interval_low::numeric, 1),
                                                  'high', round(interval_high::numeric, 1), 'level', 90) END,
         'confidence', confidence, 'valid_weeks', valid_weeks,
         'floor_applied', chronological_age + delta < 18,
         'components', components, 'model_version', model_version, 'computed_at', computed_at
       ) ORDER BY week_end DESC), '[]'::jsonb) AS history
FROM ryft_age_weeks WHERE user_id = '<user-id>'::uuid;
```

A store test runs this statement and decodes its answer into the `history` type, so the
names cannot drift from the contract.

Every current RYFT Age rollback target includes the `age_rev` save check from #303 (D348).

To roll back, turn off the flag, revert and deploy through the normal workflow; the table,
the flag row and 0085's grant stay. An older API erases nothing at a withdrawal, so as the
database owner run once after the deploy, and daily until the roll-forward (its first tick
takes over), the sweep's two statements with the naming versions written out: every version in
`ryftAgePolicyVersions` (`backend/internal/model/account.go`) of the commit you roll back **from**, today
`ARRAY['2026-12-01','2026-12-08']::text[]` (an empty list would erase every account's weeks and keys). Each deletes or strips what the sweep would: everything of an account
without a birth year or without a current consent that names RYFT Age, and for the others whatever lies before
1 January of birth year + 19 (the rule `year − birth year ≥ 19`):

```sql
WITH cut AS (
  SELECT u.id AS user_id,
         CASE WHEN u.birth_year IS NULL
                OR NOT EXISTS (SELECT 1 FROM (SELECT policy_version FROM consents c
                                              WHERE c.user_id = u.id AND c.kind = 'health_processing' AND c.revoked_at IS NULL
                                              ORDER BY c.granted_at DESC, c.id DESC LIMIT 1) cur
                               WHERE cur.policy_version = ANY (ARRAY['2026-12-01','2026-12-08']::text[]))
              THEN 'infinity'::date
              ELSE make_date(u.birth_year + 19, 1, 1) END AS cutoff
  FROM users u)
DELETE FROM ryft_age_weeks w USING cut
WHERE w.user_id = cut.user_id AND w.week_end < cut.cutoff;

WITH cut AS (
  SELECT u.id AS user_id,
         CASE WHEN u.birth_year IS NULL
                OR NOT EXISTS (SELECT 1 FROM (SELECT policy_version FROM consents c
                                              WHERE c.user_id = u.id AND c.kind = 'health_processing' AND c.revoked_at IS NULL
                                              ORDER BY c.granted_at DESC, c.id DESC LIMIT 1) cur
                               WHERE cur.policy_version = ANY (ARRAY['2026-12-01','2026-12-08']::text[]))
              THEN 'infinity'::date
              ELSE make_date(u.birth_year + 19, 1, 1) END AS cutoff
  FROM users u)
UPDATE daily_scores d SET details = d.details - 'heart_zone_minutes' - 'hr_minutes_awake'
FROM cut
WHERE d.user_id = cut.user_id AND d.day < cut.cutoff
  AND d.details ?| array['heart_zone_minutes', 'hr_minutes_awake'];
```

`DELETE FROM ryft_age_weeks;` alone is always safe too (the weeks are derived) if you do not need to keep the
eligible ones.

## Beta

Friends on TestFlight (D78–D83). Everything here uses the api's `ADMIN_API_KEY` and the `adm`
helper of **GCP → The beta gate: warn, then on → 1** (the key from Secret Manager, never on screen
or argv); `API=https://api.ryftlab.de` comes with it. Locally: `API=http://localhost:8082` and
`ADMIN_API_KEY=dev-admin-key-change-me-0123456789abcdef`.

**Consent.** `POST /v1/sync` answers `403 consent_required` until the account consented
to the current `PRIVACY_POLICY_VERSION` (`deploy/run/config.env`, which api and ingest read;
`2026-10-26` today), and scoring computes nothing for an account without consent. Nothing was
backfilled, so the operator's own account consents once too: with the app build that has the
consent screen, or by hand with its access token:

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" $API/v1/me/consent -d '{"policy_version": "2026-10-26"}'
```

**A new policy text** (only on the user's decision: everyone consents again) is **one
PR**: `web/content/legal/en/privacy/<version>.mdx` (the old versions stay; the site is English
only, D230), `<version>` appended to `web/content/legal/privacy-versions.json`, and
`PRIVACY_POLICY_VERSION` in `deploy/run/config.env` and `docker-compose.yml`. The merge puts it into
force: `deploy.yml` rolls api and ingest with the new value, and its `site` job ships the page and
checks that the live `/privacy` shows it (**GCP → Deploy, roll back, rotate → The site**). CI's
`manifests` runs `node web/scripts/check-policy-version.mjs --strict` (published version, pages,
compose) and `scripts/check_policy_in_force.sh` (the version in `deploy/run/config.env` is listed,
has an English page, and on a pull request that page is `status: published`). The same PR decides the
connections' consent cutoff, `CONNECT_MIN_POLICY_VERSION` (D259): **Direct connections → Moving the
consent cutoff**. A text that still names goal, sex, weight and the Fitness HealthKit types also adds
`<version>` to `profileBodyPolicyVersions` in `backend/internal/model/account.go` (an exact-match list,
D315), with the test in `account_test.go`; without it, both gates (`PATCH /v1/me` `sex`/`weight_kg` and
`sync.fitness_types`) close for every account that consents to the new version.

What to watch after the merge's deploy (read-only, from the repository root):

```bash
for s in api ingest; do
  echo "$s $(gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format=json \
    | jq -r '.spec.template.spec.containers[0].env[] | select(.name == "PRIVACY_POLICY_VERSION") | .value')"
done                                                    # the new version on both
gcloud logging read 'resource.type="cloud_run_revision" AND (resource.labels.service_name="api" OR resource.labels.service_name="ingest") AND jsonPayload.message="beta"' \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1h --limit=4 \
  --format='value(timestamp,resource.labels.service_name,resource.labels.revision_name,jsonPayload.gate,jsonPayload.consent)'
make smoke-prod
```

While api and ingest roll, an old instance may still serve the old version for a minute:
`consent_required` refusals bump briefly and recover. The deploy's smoke consents through api and
syncs through ingest, so it proves the two agree.

Withdrawing a version. A policy PR cannot be reverted as a whole (the versions list is
append-only, and the site's `/privacy` serves the newest page). A withdrawal is a NEW version (the
corrected text, appended), never a revert. On a pull request `check_policy_in_force.sh` refuses a
version that becomes the one in force unless its (English) page says exactly `status: published`
(read as the site reads it; a tag, flow frontmatter or a block scalar refuse even when published).
Anything else is a draft for this check. Going back to a version listed before the one in force now
is allowed. So a policy PR stays red until `status: published` is set in that same PR. A text that
is published cannot be un-published in place: the check also refuses a PR that sets a published
page back to a draft. Publish a new version instead.

Every tester consents again before the next sync; the access lines' `code="consent_required"`
(Logs Explorer, as in **GCP → The beta gate: warn, then on**) show who has not yet.

**Going live with privacy 2026-12-17, the beta-scope text (D440).** In this order:

1. Merge PR #364 (the `consent.grants` pause) and let its `deploy.yml` run finish green. Then merge PR #365
   (heart-zone minutes only within the disclosed 400 days; the Strain sex rechecked at write) and let its
   run finish. #366, #367 and #363 are not on this path.
2. Pause grants: `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'`
   (`POST /v1/me/consent` then answers `503`, `Retry-After: 60`; withdrawals are never paused). Reason: the
   site ships before api and ingest roll, and the app opens `/privacy` whatever version the API names.
3. On or after 16 December 2026, any time of day (the page's `effective` date; the Sentry gate requires it to be
   no later than the UTC date, which it is from 01:00 Berlin time on the 16th):
   `scripts/sql/consent_smoke_account.sql` (**Forward**) with `2026-12-17` in the production
   Supabase SQL editor as `postgres`; expect one current grant for that version.
4. Merge the D440 PR with nothing merged in between. The `site` job ships `/privacy` = 2026-12-17; with
   Sentry on, `deploy` waits for it and then rolls the services with `PRIVACY_POLICY_VERSION=2026-12-17`.
5. Keep grants paused until both jobs of that run succeeded, then check:
   `curl -s https://ryftlab.de/privacy | grep -o 'Version 2026-12-1[0-9]' | head -1`,
   `curl -s "$API/v1/config" -H "Authorization: Bearer $TOKEN" | jq -r .privacy_policy_version`, and for `api` and
   `ingest` that every revision with traffic serves the version (`gcloud run services describe <svc>
   --region=europe-west1 --project=ryftlab-prod --format=json | jq '.status.traffic'`, then the revision's
   `PRIVACY_POLICY_VERSION`). All three say `2026-12-17` → reopen:
   `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":true,"rollout_pct":100}'`. A failed or
   rolled-back run keeps grants paused (PR #364's runbook, step 7).
6. Consent in the app (the sheet opens at the next start), then `make smoke-prod`.
7. Rescore every account (**Rescoring → Every account on GCP**): a grant starts no rescore, and sex counts in
   Strain only from a 2026-12-17 grant (D310), so stored Strain stays at the midpoint until then. Run it again
   later for late consents.
8. The check-in: `python3 -I scripts/beta_flags.py --policy-in-force 2026-12-17`, then the same with `--apply`
   (**The beta's flags**).

What 2026-12-17 opens and closes: the naming lists in `backend/internal/model` (pinned by
`policy_in_force_test.go`). Named: profile body, athlete status (stored statuses; setting one stays behind
`today.recommendation`), RYFT Age and the heart-zone minutes, sex in Strain; the check-in and RPE need a
current grant only. Not named, so closed for a 2026-12-17 grant: training import, the food diary, hydration,
meal photos, direct connections, the coach brief, the decision log, the nutrition pilot and sex in coaching.
Data stored under 2026-12-08 stays; reads, exports and every `DELETE` keep working.

**The gates and their modes** (D87). Two checks, each `off`, `warn` or `on`: `BETA_GATE` in
`deploy/run/config.env` (a PR, **GCP → The beta gate: warn, then on**); `CONSENT_ENFORCE` is not set
there, so the services' default, `on`, holds:

| Variable | Checks | Default | `on` | `warn` |
| --- | --- | --- | --- | --- |
| `BETA_GATE` | a redeemed code or an operator grant (api, ingest) | `off` | `403 invite_required` everywhere but onboarding | served, `X-RYFT-Gate: invite_required` |
| `CONSENT_ENFORCE` | a consent to the current policy (ingest, scoring) | `on` | `403 consent_required` on sync, nothing scored | synced and scored, `X-RYFT-Gate: consent_required` |

`warn` is for before the beta opens, while the app cannot pass a gate yet (it has no
invite or consent screen): the operator's own account keeps working, and every request
that would have been refused is flagged on its access line (`gate`; `ryft_gate_refusals_total`
is counted but nothing reads it on Cloud Run, D236). **Before the first external invite both are
`on`, and `make smoke-prod` proves it:** with `ADMIN_API_KEY` it takes the smoke user's consent
and access away for one request each, reports what each gate did, and gives them back;
`SMOKE_EXPECT_GATES=on make smoke-prod` fails unless both refused. *D238 amended this (the
invite gate `warn` while the first testers redeem, then `on`), and D241 amends it again: the invite
gate is `off`, with no codes for the beta, and consent stays `on`. A mode changes by a PR of
`deploy/run/config.env` and its deploy, never straight to `on`: GCP → **The beta gate: warn,
then on**.*

Accounts that existed at migration 0017 keep access. One account without a code gets it
from the operator (audited, D88):

```bash
adm -X POST   "$API/v1/admin/users/<id or first 8 digits>/access"   # 204
adm -X DELETE "$API/v1/admin/users/<id>/access"                     # takes it away
adm "$API/v1/admin/audit?since=2026-10-21" | jq                     # who did what, when
```

```bash
# A code for one person (or max_uses for a group), optionally expiring:
adm -X POST "$API/v1/admin/invites" \
  -d '{"note": "TestFlight wave 2", "max_uses": 20, "expires_at": "2026-12-31T23:59:59Z"}' | jq -r .code    # RYFT-7K3M-QX9P
adm "$API/v1/admin/invites" | jq                                     # status and uses so far, emails masked
adm "$API/v1/admin/invites?emails=1" | jq '.[] | {code, status, email, uses_by}'   # who, with addresses
# REVOKE (since 2026-11-05 DELETE no longer removes the row): the code stays listed as "revoked", nobody redeems it
# any more, accounts that used it keep their access. 204 again if it was revoked already; 404 for an unknown code.
adm -X DELETE "$API/v1/admin/invites/RYFT-7K3M-QX9P"
```

**A code for one person (bound to an email).**

```bash
adm -X POST "$API/v1/admin/invites" \
  -d '{"note": "Anna", "email": "anna@example.com", "expires_at": "2026-11-19T10:00:00Z"}' | jq '{code, link, expires_at}'
```

It is single use, **expires** (14 days when `expires_at` is left out, at most 90 days away) and only the account whose
**Supabase-confirmed** email is that address can redeem it (D159). Use the address the tester signs in with; a Sign
in with Apple "Hide My Email" address matches only a code made for exactly that relay address, so leave `email` out
when you do not have it. Everyone else gets the same `422 "invalid or used code"` as for a wrong code, and a tester
whose account lookup fails at Supabase gets `503` and sends again (a log line `invite email lookup failed`; unbound
codes never depend on it). The address and the note are cleared 30 days after the code stopped being redeemable (D161;
the api's tick does it, and a failure shows as its `result` error, **GCP → When an alert fires** → Tick missing); a person's name does not belong in the note of an
unbound code either: that note is cleared only 30 days after the code stopped being redeemable, never while it is open, and the code has no hard delete (SQL: `UPDATE beta_invite_codes SET note = '' WHERE
code = 'RYFT…'`).

**Before the first bound code (security-critical, two checks).**

1. **Supabase → Authentication → Sign In / Providers → Email: *Confirm email* ON and *Secure email change* ON**
   (SUPABASE.md → checklist 3). With *Confirm email* off, Supabase marks a sign-up's address confirmed at once, and
   anyone who has a leaked link could sign up with the tester's address and redeem the code. Record the state you saw
   and the date in a status fragment (`docs/status/`).
2. **The api agrees:** the newest `invite binding` line says `state: ok` (read-only):

   ```bash
   gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND jsonPayload.message="invite binding"' \
     --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=3 \
     --format='value(timestamp,resource.labels.revision_name,jsonPayload.state)'
   ```

   The api reads the project's public setting `mailer_autoconfirm` at start and on its tick, and while it is true,
   unreadable or the api has no Supabase admin key, `POST /v1/admin/invites` with an `email` answers `422` with the
   reason and a bound code cannot be redeemed (the same single `422`; `503` while the setting is unreadable). That is a
   safety net, not the check: do check 1 yourself.
3. **The privacy text names the stored address** (PRIVACY_POLICY_VERSION, a separate PR, decision U3): until it is
   published, no bound codes in production.

**Whose data is broken.** `scripts/beta_report.sh` prints one line per tester from
`GET /v1/admin/users`: short id, created, provider, beta access, consent version, app
version, last sync, sources, days scored / nights with stages / days with HRV in the
last 14 (UTC) days, calibrating, max-HR source, open feedback. Signs: `sources` without
`hr` (strain and recovery stay empty; the app shows `no-heart-rate-source`), `staged/14`
at 0 with `sleep` in the sources (a tracker writing only "asleep"), `scored/14` well under
the days since the first sync (syncs failing: `consent_required`, or the app's background
refresh). Emails only with `--emails` (`?emails=1`); every call is logged with the admin
key's fingerprint (`admin_key`).

```bash
scripts/beta_report.sh
scripts/beta_report.sh feedback 2026-10-20     # reports since a day
adm -X POST "$API/v1/admin/feedback/42/resolve"    # no longer open
```

**The scripts take the admin key from the environment only** (`scripts/lib/admin.sh`):
`ADMIN_API_KEY` exported as in **GCP → The beta gate: warn, then on → 1**; without it they say how
to read it from Secret Manager and stop. `API_URL` defaults to production.

### Admin sign-in

`/v1/admin/*` takes two bearers (docs/API.md → Admin routes): the key above (scripts, smoke;
compared first, in constant time, independent of Supabase), or the Supabase access token of
an operator, for the operator's web page. A token is accepted only when **all** of these
hold: `app_metadata.role` is `"admin"` (never the top-level `role`, never `user_metadata`,
which the user can write), the user has a row in `admin_accounts` and no tombstone, and the
token is `aal2` with a TOTP at most 12 hours old. Everything else is one identical `401`
(the reason is only in the log: `admin auth rejected`, `reason` and the access line's `code`).
One exception, plainly: a token whose key id the api does not know, while the signing keys were
fetched less than a minute ago, answers `503` (`jwks_refresh_limited`, `Retry-After: 5`), not `401`.
Anyone can send such a token, so a `503` on an admin route can be provoked and is not by itself an
outage: it means the api could not complete a key fetch (or the allow-list check) for that token,
which includes a fetch that ran past its 1 s. It is kept on purpose (D184: a `401` there was
considered and rejected). A client that hangs up no longer counts as a failed fetch (D184), so it
cannot turn later answers into `jwks_unavailable`. A real operator without a fresh second factor gets `403 mfa_required` (and an audit row);
an operator's token on merge, flag writes, user detail or resync-hint gets `403` (key-only routes,
audited). The token's answers for the users list and the feedback are a projection without the
health-derived, device and diagnostic fields (API.md); the key gets the whole answers.

**What changes on deploy, and for whom.** The token path admits nobody until an `admin_accounts`
row exists *and* the account has the role, and CORS is off while `ADMIN_WEB_ORIGINS` is empty.
For key callers (scripts, `make smoke-prod`) three small things change: more than 10 requests a
second from one address now get `429`, the `401` text is `admin key or admin sign-in required`,
and the scheme `bearer` in lower case is accepted. Granting access is two statements in the
SQL editor, as the owner, by id; they are one trust domain (the Supabase project owner), and the
row exists so that revoking takes effect at once, not so that two parties must agree. **An alert
notices each admin session begun** (D244: the sixth condition, **RYFT · Notices: feedback, admin access, connections**,
kind `admin signed in`). The api writes `admin signed in` once per operator session per instance,
when a token passes with a TOTP at most 10 minutes old: a sign-in on the page, or its re-challenge
after 12 hours. One that wasn't you is the lost-phone case (below). It doesn't see a token already in
a session (a stolen access token whose TOTP is older) or the key's use. So still, after any session
and weekly while a row exists, read the audit (`GET /v1/admin/audit`, `actor.kind` `user`) or Logs
Explorer on `ryft-logs`:

```text
resource.type="cloud_run_revision" resource.labels.service_name="api" jsonPayload.admin_actor:"user:"
```

Every line there that isn't yours is the lost-phone case (below).

```sql
update auth.users set raw_app_meta_data = coalesce(raw_app_meta_data, '{}'::jsonb) || '{"role":"admin"}'::jsonb where id = '<admin uuid>';
insert into public.admin_accounts (user_id, note) values ('<admin uuid>', 'operator') on conflict do nothing;
```

A role set this way appears only in tokens issued after the update: sign in again on the page.
The api only reads `admin_accounts`; it is operator configuration, not user data (account
deletion does not touch it; a deleted account's tombstone refuses the row). Which pages may
read the answers: `ADMIN_WEB_ORIGINS` in `deploy/run/api.yaml` (a comma-separated
list of exact origins, `https://ryftlab.de` today; empty means no browser page can, scripts are
unaffected; a malformed value stops the api at start-up, before it waits for the database, and
`make cloudrun-check` holds the committed value to `scripts/check_cloudrun.py`'s). Every `/v1/admin/*` request but one bearing `ADMIN_API_KEY` is
limited per client address (10 a second, bursts of 20, per instance; the address is
`httpx.ClientKeys`'s, the `XFF_TRUSTED_HOPS`-th `X-Forwarded-For` entry from the right that isn't
Google's front end, kept as an HMAC; never logged; the map holds 4,096 addresses, newer ones share
one bucket, D222, D240). It sits behind the per-address limit of every route (GCP → The per-IP
limit), which the key passes too. The key passes before
the limiter, so a flood of new addresses can't lock the break-glass key out. Every admin log line
carries `admin_actor` (`key:3fa1c2d9` or `user:1b2c3d4e`,
the first 8 hex digits). The audit (`GET /v1/admin/audit`) names the actor: `actor.kind` `user` or `key`.

**Setting up the operator account (once, in this order).** Before step 1 the Supabase project must be set as
SUPABASE.md → checklist says for the admin page (Data API off, TOTP on, maximum enrolled factors 1, *Confirm
email* and *Secure email change* on). Read the paragraph above about noticing a use first: since D244 the
sixth condition notices each session begun, and not every use.

1. **A dedicated admin account:** Supabase → Authentication → Users → *Add user*, an address used for nothing
   else and **not** your Apple ID address (Supabase links identities of the same verified email, so an app sign-in
   with Apple could land in it), a long random password from the password manager, *Auto confirm*. Note its UUID.
   Grant nothing yet.
2. **Enrol the TOTP on the live page:** open `https://ryftlab.de/admin`, sign in, scan the QR code (or open the
   `otpauth://` link; the page has no copy button for the secret on purpose) and enter the code. The page then
   says "This account is not an operator account." and ends this session only (`scope=local`): expected, the
   account has no role yet.
3. **V-MFA-1** (blocking): with an **aal1** session of this account, which now has a verified factor, enrolling
   a second factor must be refused. **Which refusal you get depends on the factor limit**, because GoTrue checks
   the count first (`validateFactors` in its `internal/api/mfa.go`, as read in the review of #139; not run against
   the project here):
   - *Maximum enrolled factors* is **1** (the setting this page needs): **pass** = `422`, `error_code`
     `too_many_enrolled_mfa_factors`. That shows the limit holds; it does not reach the aal check.
   - The limit is **2 or more**: **pass** = `403`, `error_code` `insufficient_aal` (the aal check itself).
   - `200`: **fail**. Stop, delete the factor the answer names (below), and do not grant the role.
   - Anything else (a `401` from a failed sign-in, a `429`, a `5xx`, another `error_code`): **inconclusive**; fix
     the cause and run it again.

   Optional, to test the aal check itself: set the limit to 2, run the probe (expect `403 insufficient_aal`), set
   it back to 1 and run it again (expect `422 too_many_enrolled_mfa_factors`). Either way below is enough:
   - Devtools on `https://ryftlab.de/admin`: sign in with the password and stop at "Enter your code" (the tab now
     holds the aal1 session), then in the console (the page's CSP allows exactly this origin and path; put in the
     two values of `web/config/admin.json`):
     ```js
     (async () => {
       const s = JSON.parse(sessionStorage.getItem('ryft.admin.session') ?? 'null');
       if (!s?.access_token) return console.log('no session in this tab: sign in and stop at "Enter your code"');
       const r = await fetch('<supabaseUrl>/auth/v1/factors', {
         method: 'POST',
         headers: {
           apikey: '<supabaseKey>',
           Authorization: `Bearer ${s.access_token}`,
           'Content-Type': 'application/json',
         },
         body: JSON.stringify({ factor_type: 'totp', friendly_name: 'v-mfa-1-probe' }),
       });
       console.log(r.status, await r.text());
     })();
     ```
     After a `200`, delete it from the same console with `fetch('<supabaseUrl>/auth/v1/factors/<id>', { method:
     'DELETE', headers: { apikey: '<supabaseKey>', Authorization: `Bearer ${s.access_token}` } })` (read `s` again
     as above).
   - `curl` from the repository root. The password is read without echo, stays out of the shell history and off
     every command line (`printf` is a shell builtin; `jq` reads it from stdin):
     ```bash
     KEY=$(jq -r .supabaseKey web/config/admin.json)
     AUTH=$(jq -r .supabaseUrl web/config/admin.json)/auth/v1
     read -r EMAIL; read -rs PASSWORD
     TOKEN=$(printf '%s' "$PASSWORD" | jq -Rs --arg e "$EMAIL" '{email: $e, password: .}' |
       curl -s "$AUTH/token?grant_type=password" -H "apikey: $KEY" -H 'Content-Type: application/json' --data-binary @- |
       jq -r .access_token)
     unset PASSWORD
     if [ -z "$TOKEN" ] || [ "$TOKEN" = null ]; then
       echo 'sign-in failed: no token, so the probe would prove nothing'
     else
       curl -s -w '\n%{http_code}\n' "$AUTH/factors" -H "apikey: $KEY" -H "Authorization: Bearer $TOKEN" \
         -H 'Content-Type: application/json' -d '{"factor_type":"totp","friendly_name":"v-mfa-1-probe"}'
     fi
     # only after a 200, before the unset: the id is the answer's "id"
     # curl -s -X DELETE "$AUTH/factors/<id>" -H "apikey: $KEY" -H "Authorization: Bearer $TOKEN"
     unset TOKEN
     ```
   Record the answer (status and `error_code`), the factor limit it ran under and the date in a status fragment (`docs/status/`).
4. **Grant the role and the row** with the two SQL statements above (as owner, by id).
5. **Sign in again** on the page (the role is only in tokens issued after the update): password, then the code;
   the Invites list loads.

**Using the page.** The session lives in that tab's `sessionStorage` and is cleared when the tab leaves `/admin`
(web D16): closing the tab, going to another page, typing a URL **and a browser reload or pull to refresh** sign you
out (password and code again, about 20 seconds); switching sections (`#users`, `#audit`) does not. The page asks for
the code again when the api answers `mfa_required` (the TOTP is older than 12 hours; that path is tested against
the e2e stub only, **not verified** on the live project). **Sign out ends every session of that account
(`scope=global`)**, not only this tab (access tokens already issued live out their hour, so revoking at once is the
`admin_accounts` row); so does *Use another account* on the code screens. That other devices are signed out is
GoTrue's documented behaviour, **not verified** here. "Not an operator account" and a second `401` end only the page's
own session (`scope=local`). The Audit tab shows the admin calls of the last 7 days (read-only); flag changes, merge,
user detail and resync-hint stay with the key and the scripts. A lost phone: the runbook below (**not verified**: no run of
it is recorded).

**Evidence that the page works in production:** merged (#128), pinned (#138, web `bb74830`), confirmed by the owner on
2026-11-05 (pasted output, on EKS then): `/admin` answered `200` with the admin CSP and `Cache-Control:
no-store`, `/` kept `connect-src 'none'`, the api ran with `ADMIN_WEB_ORIGINS` (`"web_origins":1`, the `OPTIONS`
preflight `204` with `access-control-allow-origin: https://ryftlab.de`), and the operator's sign-in on the page worked.
On Firebase Hosting the site job's live check covers the headers (**GCP → 10g**); the sign-in is not re-recorded.

**Alerts.** On GCP one since D244: **RYFT · Notices: feedback, admin access, connections** (GCP → When an alert
fires), whose kinds `admin signed in` and `admin auth rejected` stand in for Grafana's two rules
that D236 dropped. `AdminWebUsed` was the page being used; now each session begun is one notice
(`admin signed in`, no key of its own on the line). If it was not you, act (below).
`AdminUnauthorized` was more than 20 requests with a bad bearer in 10 minutes, a scanner or a stale
or foreign token; now any one `admin auth rejected` notifies, but for `reason` `missing` (no bearer:
crawlers) and `expired` (your own page with an old token; it refreshes once), and stays one
incident while they keep coming. The api never sees a guessed password, that is Supabase Auth: read
Supabase → Logs → Auth for sign-in attacks. A real operator refused for want of a fresh second
factor (`mfa_required`, the line `admin second factor required`) is deliberately not counted; it is
in the audit (`actor.kind` `user`, status `403`) and in the logs. A `503` on an admin route with a token
means the api could not complete the check: a signing-key fetch that failed or took longer than a
second, the allow-list lookup in the database, or an unknown key id inside the refresh limit
(above). It is not proof of an outage (`Retry-After: 5`, D184; the 5xx policy counts it); the key
keeps working. Logs Explorer on `ryft-logs`, each with
`resource.type="cloud_run_revision" resource.labels.service_name="api"`:

```text
# refused bearers (jsonPayload.reason: missing, not_a_token, expired, signature, unknown_key, not_admin, not_allowed, …)
jsonPayload.message="admin auth rejected"
# who passed with a token (the page was used): every admin line names its actor
jsonPayload.admin_actor:"user:"
# a real operator without a fresh second factor (a stolen password with no second factor looks like this)
jsonPayload.message="admin second factor required"
# signing keys or the allow-list check unreachable
jsonPayload.message="admin auth unavailable"
# the audit row could not be written (the call was answered; GET /v1/admin/audit lacks it)
jsonPayload.message="admin audit write failed"
# the api refused to start over its admin settings (a malformed ADMIN_WEB_ORIGINS)
jsonPayload.message="admin config"
```

Counts by reason in a shell, without ids on screen:

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND jsonPayload.message="admin auth rejected"' \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=10000 \
  --format='value(jsonPayload.reason)' | sort | uniq -c
```

**The api fails to start after an `ADMIN_WEB_ORIGINS` change** (the `admin config` line above,
`severity` ERROR): the new revision never gets ready, and the deploy stops with the previous one
serving. Revert the line in a PR (**GCP → Deploy, roll back, rotate → A rollback**, by revert).
**A flood of `429`s on `/v1/admin/*`:** the access lines with `jsonPayload.status=429` on those
routes (`code` `ip_limit` is the per-address limit of every route, **GCP → The per-IP limit**; none
is the admin limit's); the limit already caps what one address costs (no token check, no database
call). If it persists, a deny is a Cloud Armor rule in `infra/gcp/edge.tf` (a PR
and the user's apply, **GCP → 16**); nothing does it automatically.

**Lost phone, or any doubt about the admin account** (immediate, in this order):

1. SQL editor, as owner: `delete from admin_accounts where user_id = '<admin uuid>';` — takes
   effect on the next request, whatever the token's lifetime.
2. Supabase → Authentication → Users → the admin account: *Ban user*, so no new token is issued
   (verify in the dashboard that the ban is shown; tokens already issued live out their hour, which
   is why step 1 comes first). Ending its sessions as the owner is `delete from auth.sessions
   where user_id = '<admin uuid>';` — check the table and the column in the dashboard's schema view
   first. Then remove the MFA factor and change the password (also in the dashboard).
3. What happened since: `adm "$API/v1/admin/audit?since=<day of the loss>" | jq '.[] | select(.actor.kind=="user")'`
   (the rows with status `403` and a user actor are refusals for want of a second factor).
4. To restore: lift the ban, enrol again from a trusted device, sign in again (a new `app_metadata.role` only
   appears in tokens issued after the update), then insert the row again.

**Tracing a request** a tester reports by its id (14 days back, the bucket's retention):

```bash
RID=01a15a69-7142-7a8b-aba2-c099a5fcd1e4      # a lost hyphen (01a15a69-71427a8b-…, as the app once showed it): put it back first
gcloud logging read "resource.type=\"cloud_run_revision\" AND jsonPayload.request_id=\"$RID\"" \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=14d --order=asc \
  --format='value(timestamp,resource.labels.service_name,jsonPayload.message,jsonPayload.route,jsonPayload.status,jsonPayload.code,jsonPayload.gate,jsonPayload.err)'
```

Every line of api, ingest, scoring and notify that carries the id, oldest first (for scoring's
`scored day` add `jsonPayload.day,jsonPayload.model_version,jsonPayload.inputs_changed`). The line's
`user_id` names the account: read it in the expanded entry, then `scripts/user.sh <id>` (below).
This query replaces `scripts/trace.sh`, which read a cluster's pod logs and went with D3 (D246).

**One account:** `scripts/user.sh <id | first 8 digits | email> [--emails]` shows the
detail below as a page; `--grant` / `--revoke` set beta access without a code;
`--resync-hint` asks the app for a full re-sync (it sees `resync_requested_at` in
`GET /v1/me/sync` and re-reads its HealthKit window without anchors), for an account
whose phone has data the server lacks; `--merge-into` below; `--json` the raw answer.

**One account in detail** (`GET /v1/admin/users/{id or first 8 digits}[?emails=1]`, D89):
how it signs in (every identity from Supabase: Apple, email; whether the email is
Apple's "Hide My Email" relay; the last sign-in), beta access, the consent with the app
version it came from, `max_hr` and its source; every device with app and iOS version,
first and last sync, what the last sync carried, the push environment and its last
delivered push; the data of the last 14 days, the newest record per kind, open feedback;
and **possible duplicates**: other accounts that synced from one of its devices in the
last 30 days (`dup` in the list). Emails are masked (`t***@g***.com`) unless
`?emails=1`; every read is audited.

```bash
adm "$API/v1/admin/users/53d437eb" | jq
```

**Feedback** (`POST /v1/feedback`, 10 per tester a day) carries `request_ids`: trace each one
(above) to see what the tester saw. The sixth condition tells you of each one (D244); read them
with `scripts/beta_report.sh feedback <day>` (**GCP → 14a.8**).

## Two accounts for one person

**How it happens:** someone signs in with email and later with Apple (or the other way
round). Supabase links the two only when Apple hands over the same verified email; with
"Hide My Email" it is a relay address, and a second account appears. The app syncs into
whichever is signed in, so the data splits.

**How to see it:** `scripts/beta_report.sh` → `dup` (accounts that synced from the same
device id in the last 30 days); `scripts/user.sh <id>` names them under "possible
duplicate", with provider, last sync and days scored. The app is told too
(`GET /v1/me` → `account_hint`, API.md).

**How to merge** (D90): the smaller account into the one with the history. The plan
first, then the merge, which moves everything in one transaction, rescores the kept
account over the moved days, and deletes the other one like `DELETE /v1/me` (Supabase
sign-in and Apple grant included):

```bash
scripts/user.sh <from> --merge-into <to> --dry-run      # per table: moved, dropped (to's row kept), and why
scripts/user.sh <from> --merge-into <to>                # shows the plan again, asks for MERGE
```

Where both accounts have the same row (a sample, a device id, a session id, a journal
day, a custom exercise's slug), the kept account's wins and the other's is counted as
dropped. Beta access is copied only when the kept account has none. A consent is copied only when the kept account
has never granted or withdrawn one. A kept account that withdrew stays withdrawn (`consent: withdrawn`, D320), and
the user grants again in the app. A kept account's active grant stays (`consent: kept`). If `from` has withdrawn
(SQL editor: `SELECT granted_at, revoked_at FROM consents WHERE user_id = '<from>' ORDER BY id DESC LIMIT 1` shows a
`revoked_at` later than `to`'s grant), do not merge until the user grants again under `to`.
Merging the account with more scored days into the smaller one is refused (`409`) unless
`--force`. A second run answers `404` (from is gone). Both accounts may have held copies of one
workout under different ids. A new sync folds copies in its scope. The [Workout copies job](#workout-copies-rft-216)
can fold copies already stored. Afterwards, the person signs in the
way the kept account uses; if both identities should open it, they link Apple to the
email account in the app (Supabase **manual linking**, `SUPABASE.md`).

Both the dry run and live merge return `409` when the source holds hydration tags, drink logs or sync state.
This includes tombstones and applies with `--force`. The source account keeps its hydration history until a
transfer policy is available.

**Imported training history and a merge.** The app derives the training import's ids from the
account's id (API.md → `POST /v1/train/import` → For the app). The merge moves imported
sessions and plans with the ids they have; an import of the same file into the kept account
would derive other ids and store that history a second time. So after a merge the person must
not import the same file again: tell them when you merge. A server-held import namespace that
the merge carries over is an open point (D141).

## Erasure by email

**When:** someone writes to `support@ryftlab.de` that they withdrew the health-data consent and want their health data
erased, without deleting the account. This is the manual path. From the privacy version `2026-12-23` on, a withdrawal
erases the data by itself (**Erasure after a withdrawal (automatic)**, next section), so this runbook is for two cases: a
user who withdrew under an older version, and a user who writes anyway (for example because the automatic erasure is
stuck). Under an older version withdrawing in the app deletes only some derived data (RYFT Age, the heart-zone minutes,
the coach's state, meal-photo drafts) and never imported training, because that cannot be undone: everything else stays
until the user asks, and nothing erases a withdrawal from before by itself (there is no backfill). This is the step that
asks. The privacy policy (§8, last bullet) promises it within one month, and the deadline runs from the day the mail
arrives (Art. 12(3) GDPR). Do it only on a request, never for an account that did not write.

The route is `DELETE /v1/admin/users/{id}/health-data` (the admin key only, audited, API.md → Admin routes). Set up
`adm` and `$API` as in **GCP → The beta gate: warn, then on → 1. The admin key, never on screen** (the shell step
at its start).

1. **Is the sender the account's owner?** The From line of a mail can be forged, so it proves nothing alone. Look the
   address up: `scripts/user.sh <the sender's address> --emails` finds the account only when the address is the account's
   own. Then reply to that address (the account's own, not the Reply-To) and ask for a one-line confirmation. This
   works for a private relay address of Sign in with Apple too: reply to the relay address. A user of a relay address
   who writes from their real address is not found by the lookup: offer the in-app code below at once, do not guess at
   the relay address. **Without an answer, do not erase.** If the lookup finds nothing, answer in the same words as any other request ("we cannot find a RYFT account
   for this address; write from the address you sign in with") and never say which accounts exist. Where mail cannot be
   confirmed (a relay address that no longer forwards, a lost mailbox): give the sender a short code of your own making
   (for example `ERASE-` and six characters) by the one channel you have, and ask them to send it in the app, Profile >
   About > Report a problem. The feedback list then names the account that sent it
   (`adm "$API/v1/admin/feedback?since=$(date -u +%F)" | jq`); that account is the one. Never ask for health details,
   a screenshot or an ID document: asking for more collects more.
2. **Find the account ID.** The page of `scripts/user.sh` prints the whole id (a short id is refused by this route, on
   purpose). Copy it into a variable:

   ```bash
   ID=<the whole account id>
   scripts/user.sh $ID
   ```

3. **Has the consent been withdrawn, and when?** The page's `consent` line says so. If it does not (a grant is current),
   reply that the user withdraws it in the app first (the health-data consent, in the app's privacy settings) and
   writes back; the route refuses a current consent on its own (`409 consent_active`), and an account that never
   withdrew gets a plain `409`. Nothing is erased in either case, and the operator cannot withdraw for the user. The
   one-month deadline still runs from the first mail. When it has been withdrawn, note three things now: the time of
   the withdrawal (SQL editor: `SELECT revoked_at FROM consents WHERE user_id = '<id>' AND kind = 'health_processing'
   ORDER BY id DESC LIMIT 1`), the date the request arrived, and the due date, one month after it.
4. **Read the feedback**, and only now: step 1's confirmation has come back and the id is the confirmed account's.
   Feedback is free text and stays with the account, but it can hold health details. Read the account's rows (SQL
   editor: `SELECT id, created_at, message FROM feedback WHERE user_id = '<id>' ORDER BY id`). Delete a row that holds
   health details, by the owner's SQL (`DELETE FROM feedback WHERE id = <id>`): there is no admin route that deletes
   one, and a deleted row is gone. Do not copy a message anywhere else.
5. **Look first.** The dry run makes the same checks and answers the same counts as the erasure and writes nothing:

   ```bash
   adm -X DELETE "$API/v1/admin/users/$ID/health-data?dry_run=1" | jq
   ```

   Compare the counts with what you know of the account (days synced, imported sessions): an account with 40 sleep
   nights and a count of 0 is the wrong account.
6. **Erase.** One transaction, all or nothing:

   ```bash
   adm -X DELETE "$API/v1/admin/users/$ID/health-data" | jq
   ```

7. **Read the answer.** `200` with `erased`: rows deleted, emptied or cleared per group (API.md → Erasure of an account's
   health data). Repeating it is safe: it answers `200` with zeros, which is also what a nothing-to-erase account
   gives. `409` with `consent_active`: step 3. A plain `409`: the account never withdrew a consent; stop, it is the
   wrong account or the wrong state. `404`: the id is not the whole id, or the account is gone. **Cloud Run ends a
   request after 60 seconds** (`timeoutSeconds: 60` in `deploy/run/api.yaml`): for a large account expect a `504`. **A
   timeout or a `5xx` does not mean nothing was committed:** the erasure is one transaction, and the api works on after the
   client gives up (its own limit is 2 minutes, but the platform may cut it earlier, with nothing half done). Check the
   audit before you retry: `adm "$API/v1/admin/audit?since=$(date -u +%F)" | jq`, for a row of `DELETE /v1/admin/users/{id}/health-data`
   with this account as target, status `200` and **`details.dry_run` false**. Your own dry run (step 5) writes a `200` row
   for the same route and account, so a row with `dry_run` true proves nothing. A `dry_run` false row means it went
   through, and the zeros of a retry are then the first call's work, not an empty account. **No such row** can mean the
   call is still running (a large account): wait the two minutes and look again before you retry.
8. **What it did, for your reply.** Erased: what came from Apple Health and from direct connections (samples, sleep,
   workouts, day scores, sources), the morning check-ins, status periods, RYFT Age, the journal, the coach's state, what
   earlier versions left (meals, glucose, meal-photo drafts, nutrition targets, the user's own foods and favorites),
   drinks and NFC tags (the app deletes them on its next sync), the training imported from a file (sessions, plans, and
   custom exercises that only those imports used, **also one the user made by hand: nothing marks an exercise as
   imported**; the personal records of the exercises they touched are recomputed from the training that stays), and the sex, the weight the user typed in, the
   maximum heart rate the user typed in (it goes back to the estimate) and the learned sleep need. Cleared on the
   sessions the user logged in the app: the body weight and the computed load, and, for a session with a bodyweight
   exercise or a body weight, the volume and the training targets shown (they would give the weight back); and on each
   device what its last sync carried. **Stays:** the account and sign-in, the consent history, devices
   and push tokens, settings (time zone, birth year, goal), feedback (except entries with health details, which you
   deleted in step 4), RYFT Plus, the sessions, plans and exercises the
   user logged in the app (the user can recreate a deleted exercise by hand). The user can import the file again after
   a new consent if they still have it.
9. **Backups.** Database backups at Supabase keep deleted data for up to 7 days (privacy policy §8). Say so in the reply;
   there is nothing to do for it, except after a restore from before the erasure, which needs the erasure again
   (**Backups**, step 6).
10. **Reply** within the month, from `support@ryftlab.de`, to the address that wrote. Short, no numbers from their data:
    *"Your health data in RYFT is erased as of <date>: the data from Apple Health and from connected services and
    everything computed from it (scores, workouts, sleep, heart-rate data), your morning check-ins, sick or injured
    periods, RYFT Age, your journal, the coach's data, meals, glucose, meal-photo drafts, nutrition targets, your own
    foods and favorites left from earlier versions, your drinks and NFC tags, the training you imported (sessions and
    plans; your personal records are recomputed from the training that stays), your sex, the weight and maximum heart rate you entered, the sleep need RYFT learned, the body weight, load,
    volume and target figures of the sessions you logged yourself, and what your devices' last sync reported. A custom
    exercise that only your imported training used is deleted with it, also one you made yourself; you can create it
    again. Your account, sign-in, consent history, devices and push settings, settings, feedback (except entries with health details, which are deleted), RYFT Plus and the
    training you logged in the app (its sets) stay. Backups follow within 7 days. If you want the whole account
    deleted too, you can do it in the app (Delete account). If you give your consent again later, RYFT starts storing
    again from then on."*
11. **Record** the date the request arrived, the time of the withdrawal (`revoked_at`), the date you erased, the due
    date and the account ID, in your record of data-subject requests. That is the proof that the withdrawal came first
    and the deadline held. Nothing else: no health data, no counts, no copy of the mail's content.

**If they want the whole account deleted.** The user deletes it in the app (Delete account, `DELETE /v1/me`): everything
at once, with the sign-in at Supabase and the Sign in with Apple authorization, and the account cannot reappear
(policy §8). Do not run the erasure first, it is not needed. There is no operator route that deletes an account; if the
user cannot sign in any more, that is a separate decision, not a step of this runbook.

**If they give their consent again later.** The erasure does not stop that: the app stores new data from then on and
gives the old history nothing back. The device may upload again what it still has; `--resync-hint` is only for an
account that wants its history re-uploaded, never after an erasure unless the user says so.

## Erasure after a withdrawal (automatic)

**What runs (D442).** `DELETE /v1/me/consent` marks the consent rows it revokes as due for the erasure (`erase_due_at`)
when the served privacy version (`PRIVACY_POLICY_VERSION` in `deploy/run/config.env`) is `2026-12-23` or later, **or** when
the withdrawn consent itself was given under such a version (so a service rolled back to an older config still erases the
withdrawal of a newer consent). **Never set the served version to `2026-12-23` or later before that text is
published**: the text in force before it tells users that stored data stays. When a job exists, the api erases the
account's health data before it answers (up to 40 seconds), with the same list as the manual route (API.md, Erasure of
an account's health data), and marks the job done (`erased_at`) in the same transaction. What fails is retried by the
api's tick, every 15 minutes, in the step `health data erasure`: up to five accounts, the ones that waited longest since
their last try first, 25 seconds in all. The tick tries the first retry at once and then leaves a failed job alone for an
hour. The withdrawal itself is never undone by a failing erasure. A user who consents again while the job is pending gets
`503` with `Retry-After: 30` until it has run, and the server never gives erased data back. While a job is pending, a
repeated `DELETE /v1/me/consent` and a grant wait two seconds at most for the account's lock, which a running erasure
holds, and then answer the same `503` (nothing recorded; the app sends them again), so they cannot take the instance's
four database connections. A first withdrawal, with no pending job, waits for the lock as long as it takes. Withdrawals made without a
job are never erased by themselves: they stay on **Erasure by email**. After a restore, **Backups** step 6 sets the jobs
again. Nothing for you to do when it works.

**Before any rollback below this change, pause grants.** An older api image does not know the job. While it serves, it
can record a grant next to a pending job, and it records withdrawals without a job. So first pause grants (flag
`consent.grants`, D432; a withdrawal is never paused), then roll back, and open grants again only on an image that
has this change. Then check two things:

- **A current consent next to a pending job** (an older image recorded a grant). The new image refuses to erase it
  (it would erase data the new consent covers) and reports it on every tick. Find it with the query below: the account
  has a pending row and a consent row without `revoked_at`. Ask the user to withdraw again in the app: that erases
  everything and closes the old job. If the user cannot, the owner decides; closing the stale job by SQL is
  `UPDATE consents SET erased_at = now() WHERE id = <the pending row's id>`.
- **Withdrawals without a job** (an older image recorded them after the text of `2026-12-23` was in force). Find them
  and give them their job, so the tick erases them (check each row first; the owner's SQL, in the editor). Two parts of
  the query are not negotiable. Replace `<LIVE_AT>` with the moment the `2026-12-23` text really went live (the time
  `deploy.yml` finished the merge that served it, as a timestamp with its zone, for example
  `2026-12-23 09:30:00+00`; the quotes are in the query), not with the date: users who withdrew before that moment were told that their data
  stays until they ask, and must not be erased by a query. And the accounts with a current consent are left out
  (`NOT EXISTS`): a current consent next to a job blocks the erasure, merges and every later grant, and a user who has
  consented again has new data that a job would erase.

  ```sql
  SELECT c.id, c.user_id, c.policy_version, c.revoked_at FROM consents c
   WHERE c.kind = 'health_processing' AND c.revoked_at >= '<LIVE_AT>' AND c.erase_due_at IS NULL
     AND NOT EXISTS (SELECT 1 FROM consents k WHERE k.user_id = c.user_id AND k.kind = 'health_processing' AND k.revoked_at IS NULL)
   ORDER BY c.revoked_at;
  -- for each row you confirm (it changes nothing when the user has consented again since the SELECT):
  UPDATE consents c SET erase_due_at = now()
   WHERE c.id = <id> AND c.kind = 'health_processing' AND c.revoked_at IS NOT NULL AND c.erase_due_at IS NULL
     AND NOT EXISTS (SELECT 1 FROM consents k WHERE k.user_id = c.user_id AND k.kind = 'health_processing' AND k.revoked_at IS NULL);
  ```

**See what is pending** (SQL editor, read only; normally no row, or rows younger than 15 minutes):

```sql
SELECT user_id, revoked_at, erase_due_at, erase_attempted_at, now() - erase_due_at AS waiting
  FROM consents
 WHERE kind = 'health_processing' AND revoked_at IS NOT NULL AND erase_due_at IS NOT NULL AND erased_at IS NULL
 ORDER BY erase_due_at;
```

**What you see when it fails.**

- Every failed try is a WARN line `health data erasure failed` with `target_user` (eight hex digits), `trigger`
  (`withdrawal`, `grant` or `tick`) and the error, which names the group and holds no value. A success is the INFO line
  `health data erased` with `target_user`, `trigger` and `rows`.
- The tick step then fails: the line `tick: step failed` has `step` `health data erasure` and `err` `health data erasure
  failed for N of M accounts`. The tick counts as an error, so after about 45 minutes with no good tick the alert
  **RYFT · Tick missing** (policy 3, critical) opens for the api. Read `tick: step failed` first: it names the step.
- A failed job rests for an hour, so most ticks do not try it. The step still fails on every tick while a job is older
  than 24 hours (`err` `health data erasure is overdue for N accounts`), so the alert stays open until the job is done.
  Such a job also writes an ERROR line `health data erasure overdue` with `accounts` and `oldest_hours` on every
  tick. The line shows in the `ryft_errors` panel.
- Counts: `ryft_health_erasures_total{trigger,result}`, `ryft_health_erasure_pending` and
  `ryft_health_erasure_oldest_seconds` (docs/OBSERVABILITY.md). Cloud Run does not serve `/metrics` (D224): use the logs.

**If one job fails again and again.** Usual causes: an account too large for the tick's 25 seconds, or a database error.

1. Get the whole account id from the query above, and the reason from the WARN lines of its `target_user`.
2. Run the manual route, which does the same erasure. **Cloud Run ends a request after 60 seconds**
   (`timeoutSeconds: 60` in `deploy/run/api.yaml`), so for a large account expect a `504`: the erasure is one
   transaction, so it was either cut with nothing half done or it finished. Before you repeat the call, run the pending
   query above and look in the audit (**Erasure by email**, step 7): no pending row means it finished. The user's own
   withdrawal is the request, so skip the identity steps of **Erasure by email**. Set up `adm` and `$API` as there, then:

   ```bash
   ID=<the whole account id>
   adm -X DELETE "$API/v1/admin/users/$ID/health-data?dry_run=1" | jq   # the counts, nothing written
   adm -X DELETE "$API/v1/admin/users/$ID/health-data" | jq             # erases and marks the job done
   ```

   `409 consent_active` means the account holds a current consent next to the pending job (an older image recorded a
   grant, or SQL by hand did; see the rollback note above): nothing is erased; look at the account's `consents` rows
   before you do anything else.
3. If the manual route fails too, stop. Do not delete rows by hand. The account's data stays, the job stays pending, and
   the user cannot consent again until it has run: tell the platform lead with the account's short id and the error.

**Feedback, once a week.** The privacy text says that feedback stays with the account, except entries with health
details. A server cannot tell which those are. Once a week, list the feedback of the accounts erased since your last look
(replace the date with the day of your last look, and note today's date as the next one):

```sql
SELECT f.user_id, f.id, f.created_at, f.category, f.message
  FROM feedback f
 WHERE f.user_id IN (SELECT user_id FROM consents WHERE kind = 'health_processing' AND erased_at > '2026-12-23')
 ORDER BY f.user_id, f.id;
```

Read each entry. Delete one that holds health details with `DELETE FROM feedback WHERE id = <id>` (there is no admin
route; a deleted row is gone). Do not copy a message anywhere else. A feedback entry without health details stays.

## The coverage gate went red

`coverage-gate` (the `test` job of a pull request, D148) says "internal/ coverage fell from X% on main to Y%".
The job summary lists every package; compare it with the `coverage` artifact of the latest push run on main to see
which package lost. Usual causes: code added without a test (add the test), a test that needs Postgres
that skipped (look for a service container that did not start, then re-run the job), or main moved: the baseline
is main's tip, so rebase first. A drop that is really intended (code deleted together with its well-tested
siblings) is accepted by raising `MAX_DROP` in the PR's own `ci.yml` for that PR, with the reason in the
description; there is no other override. A warning "main's coverage is unknown" is not a failure: the gate passed
without a baseline (artifact outage or expired); re-run once the artifact is back. Locally: `make coverage`.

## The vulns job went red

`vulns` (D229, required by `ci-ok`) has two steps, and both run even when the first is red.
- **govulncheck** names each vulnerability the code reaches, with a trace from our code ("Example traces found") and
  "Fixed in". For a module, bump that module alone (`go -C backend get <module>@<fixed version>`, then
  `go -C backend mod tidy`). The PR names the GO- (and CVE-) IDs. For the standard library, the fix is the Go of
  `backend/Dockerfile`'s build stage: a new digest of the same tag (Dependabot's docker PR), or a new Go line once
  the old one gets no more fixes (Go fixes the two newest; 1.25 → 1.27 in D229). For a new line, put the tag
  alone in the Dockerfile and push. The job pulls it, prints its `Digest:`, and fails. Pin `tag@digest`, and set
  go.mod's `toolchain` line to the Go version the next run's govulncheck names ("the goX.Y.Z standard library").
  govulncheck's version must build with that Go (`ci.yml`; v1.9.0 needs 1.26).
- **Trivy** is the deploy gate's own rule (critical, with a fix) on `backend/go.mod`: a module that would stop
  `deploy.yml` after the merge stops the PR now. Fix it the same way, whether govulncheck reaches it or not.
- **"go.mod requires go >= …"**: a module bump (Dependabot's gomod group, say) raised go.mod's floor above the
  image's Go. The fix is a newer Go line in the image, as above, never `GOTOOLCHAIN` in the job.

The job also runs on every push to main. A vulnerability published after a merge turns the next push's `ci-ok`
red, so `deploy.yml` deploys nothing until the fix is merged. Never skip the job or loosen either step to get a deploy
through. Locally, as CI runs it (the image from the Dockerfile's build stage):
`docker run --rm -v "$PWD/backend:/src:ro" -w /src <golang:…@sha256:…> go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...`
(Podman: the same with `podman run`). `go -C backend run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...` judges
your own Go's standard library instead.

## When a tester's scores do not appear

What the app sees is `GET /v1/me/sync` (D91): which gate it is behind, the last sync and
device, the newest record per kind, today's state (`pending`: synced, scoring has not
finished; `waiting_for_sleep`: no night yet; `stale`: nothing for 20 hours; `scored`),
the days still queued and how long scoring takes now (`expected_within_sec`, the p95 of
the last 6 hours). The operator sees the same and more:

```bash
scripts/user.sh <id>                 # devices, what the last sync carried and ignored, days, duplicates
```

and the sync's request id through **Beta → Admin sign-in → Tracing a request** (the sync's status,
code and gate, then scoring's lines for the same id).

| Sign | Means | Do |
| --- | --- | --- |
| sync `403`, `code` on the access line | a gate refused (`consent_required`, `invite_required`) | the gate's mode (Beta), the account's consent and access in `user.sh` |
| last sync carried 0 accepted, many `ignored.*.duplicate` | the phone re-sends what the server has | nothing; new data comes with the next sync |
| many `ignored.*.unknown_type` / `outside_window` | an app build sending a type the server does not know, or a clock far off | the app's version in `user.sh`; the API's sample types |
| many `ignored.*.invalid` | an app build is sending broken records | Check the app version in `user.sh` and the count-only `sync records invalid` warnings. Drops are counted per kind only (`invalid_samples`, `invalid_sleep`, `invalid_workouts`; no per-record reason, which could say something about a value). `tz_offset_out_of_range`, `source_bundle_id_too_long` and `version_too_long` count clears of optional fields on stored records. To find which rule fires, reproduce with the build's payload locally (`go test ./cmd/ingest -run TestScreenInvalidRecords` has a row per rule). |
| days stay `pending` for minutes | scoring is behind or failing | the policies Event backlog and Dead letters held (**GCP → When an alert fires**), **GCP → Dead letters and the outbox**; scoring's lines for the id |
| no sync for days, the phone has data | the app's background sync or its anchors | `user.sh <id> --resync-hint`: the app re-reads its window without anchors |
| scored, but the app shows yesterday | the silent refresh did not arrive (iOS budgets them) | notify's lines in Logs Explorer (`resource.labels.service_name="notify"`) around the scoring time; the app polls `GET /v1/me/sync` too |

## Training import

`POST /v1/train/import` (D124-D133, API.md) stores plans and finished sessions that the
app parsed from another training app's export, each item in its own transaction, then
queues the days with one `ingested` event (`reason` `import`) for scoring, then
recomputes the records. Imported sessions send no `SESSION_SCORED` or `PR` push and move no
enrolment. The switch is the flag `train.import` (shipped dark, testers by the allow-list; **on for
everyone since 2026-11-22**, `rollout_pct` 100, D250; Feature flags); the app hides the import while it is off, and the endpoint checks it too
(`403 import_not_enabled`), so the kill switch does not wait for the app's cached config.
A resend never overwrites what the user changed in the app since (`newer_on_server`, D141).

**Beta → Admin sign-in → Tracing a request** shows the access line and the import's one line
(`jsonPayload.message="train import"`: `result`, the items sent and their statuses, the days queued;
never a title, a value, an id list or the source app), then scoring's lines for the same id.

| Sign | Means | Do |
| --- | --- | --- |
| `429`, `code=import_in_progress` | another import of the account holds the lease (`users.import_lease_until`, 70 s, D132) | nothing: the app waits `Retry-After` (10 s) and resends the same request. An instance that died mid-import blocks that account for up to 70 s; the lease expires on its own, do not clear it by hand |
| `503`, `result=timeout` or `error` | the 50 s ran out (the items stop at 40 s), or the database failed; what was stored stays stored and was finished | nothing: the app resends, the stored items come back `unchanged`. Many in a row: the database (the api's `tick` line, step `db ping`; the uptime check `ryft-api-ready`; Supabase's status) and the access lines' `dur_ms` |
| `403`, `code=consent_required` | no consent to the current privacy policy (the import is an upload of health data, D129); on this route `CONSENT_ENFORCE=warn` refuses too (D141) | as for a sync (Beta) |
| `403`, `code=import_not_enabled` | the flag `train.import` is off for the account (`ryft_train_imports_total{result="disabled"}`) | on for everyone since 2026-11-22, so the flag was turned off or lowered: check it with `adm "$API/v1/admin/flags" \| jq '.[] \| select(.key=="train.import")'` (Feature flags) |
| `429` without a `code` | the import's own rate budget: bursts of 5, then one every 5 s (`ryft_rate_limited_total{class="import"}`) | nothing: the app waits `Retry-After` |
| `200` with `rejected` items | items the app must change; the `code` and `message` (ids and field names) are in the response only | the app's report; `ryft_train_import_items_total{status="rejected"}` |
| `days_touched` stay pending | scoring is behind | as for a sync (above) |
| sessions older than 400 days without strain | by design: stored for history and records, never scored (D128) | nothing |


## Training-to-Nutrition partner pilot

The client starts with an adult account on the `nutrition.enabled` allow-list and current consent.
The API tick processes the coaching inbox and captures model forecasts without a new service.

The coaching relay routes on **api** are `POST /v1/webhooks/garmin` and `POST /v1/webhooks/suunto`.
Both are disabled by default. This build rejects coaching relay keys and fetch settings at Cloud Run
startup. Use isolated local test configuration and synthetic records. Each local relay uses its own
`COACHING_GARMIN_WEBHOOK_SECRET`
or `COACHING_SUUNTO_WEBHOOK_SECRET` to verify HMAC-SHA256 over the original request bytes. An
artifact fetch uses the provider's `COACHING_GARMIN_FETCH_URL` or `COACHING_SUUNTO_FETCH_URL` and
`COACHING_PARTNER_FETCH_TOKEN` with a test HTTPS bridge. The bridge returns FIT as
`application/octet-stream` and can return the Garmin Ping JSON envelope. Test one pre-linked account
with current consent and verify that unknown accounts and revoked consent create no health rows.

Disable a local relay by removing that provider's key and restarting **api**. Verify that the route
returns `404` and the worker leaves that provider's pending jobs unclaimed while retention cleanup
runs. Each relay has one active key. Rehearse rotation with a synthetic fixture, verifying that the
previous key fails, the replacement works and the other provider is unaffected. Production activation
and rotation require RYFT-02 or RYFT-03 approval for that provider, the authenticated connector and
an approved cutover procedure with pinned Secret Manager versions and revision rollback.

The relay uses the PostgreSQL `nutrition.wearable_inbox` table. The native connection dashboard and
Pub/Sub dead-letter alerts cover the direct connection path below. Before a hosted relay pilot, verify
provider-scoped rejection, oldest pending age, exhausted jobs and actual alert delivery. Keep account
identifiers, signatures, URLs with query parameters and payloads out of metric labels and alerts.

## Direct connections

D257, design `docs/work/2026-11-23-connections/design.md`. A provider links an account by OAuth on
**api** (start, callback, confirm; the tokens sealed, api only) and pushes the account's records to
ingest's hook `POST /connect/{provider}/push`, which verifies, stores them in `provider_inbox` and
publishes `inbox.received`; ingest's own consumer (`/push/inbox.received`) applies them, the event's
row and up to 24 more pending sleep and HRV rows of that account in one transaction (25 records and
1,500 rows at most) with one `ingested` event for all their days. When a
connection ends, **everything it brought is deleted and the touched days are rescored** (D257, design
§8). Since RFT-111's activation PR (D457) `CONNECT_PROVIDERS=garmin` with a cap of 1, and the flag
`connect.garmin` allow-lists the owner's account only, at 0 % (**First connection (the owner's
account)** below). A connection still needs a policy in force that names it. Until privacy
2026-12-23 is in force, only the owner's preview account can connect (D459, `CONNECT_GARMIN_PREVIEW=on`),
so every query below returns that account's rows or nothing. The fake provider runs in
compose only (config refuses it on Cloud Run).

**Signals** (OBSERVABILITY → Cloud Monitoring; no policy of their own, D244's cap):
- the dashboard **RYFT · Connections**: the hook's requests by provider and outcome
  (`ryft_connect_pushes`), ingest's 429s, the inbox subscription's backlog and its hold, and a logs
  panel of the hook's lines and its `hook_limit` refusals;
- policy 6, **RYFT · Notices: feedback, admin access, connections**, by kind, at most once a day each
  (the tick of 06:00–06:14 UTC) while it holds: `connect capacity`, `connect no data`, `connect
  deregistration stuck`, `connect inbox failed` (below, one heading each);
- policy 5 on `ingest-inbox-received` (a consumer that fails every push for 15 minutes) and policy 4
  on `dlq-ingest-hold` (20 failed deliveries): **The inbox's dead letters** below;
- a database down at the hook is a `503` to the provider, so policy 2 (5xx over 2 %) on ingest. So
  are a full generic hook (`busy`, Garmin direct returns 429) and a verification that cannot run now (`rejected` with `503`): **The hook is
  busy or slow** below.

**api's tick, the connection steps** (every 15 minutes, after the other steps of `POST /internal/tick`,
inside its 45 s). The order is `connect purge` → `connect gauges` (the gauges and the daily notices) →
`connect refresh` → `connect deregister`, so the steps that use only the database never wait behind a
provider. Each step has its own deadline: 8 s for purge and gauges, 25 s for refresh and deregister (inside the tick's 45 s, so deregister
gets what refresh leaves; a refresh starts only with room for its call and its save).
A step that runs out logs `tick: step failed` (`err` `the step ran out of its 25s, the next tick goes
on: …`), and the next step starts. A refreshed grant is saved on a detached context of 5 s, so it is
kept even when its step or the tick has run out: the provider has already rotated the tokens, and its
refresh token is single use. If that save fails too (ERROR `connect refresh: the refreshed grant was
not saved`), the stored refresh token may be dead, and the next refresh can make the link
`needs_reauth`. `connect deregister` first gives up on the queue rows older than 30 days (the
database), then calls the provider for up to 20 rows. ingest's own step is `connect inbox`
(republish, expire, purge, the notice `connect inbox failed`).

Every query here runs in Supabase's SQL editor as the owner (or `psql` as the owner, GCP 7). They
print user ids; keep the results off shared screens. Never select `payload` (health data) or a
`*_enc` column. The log reads use:

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs)
```

### Garmin direct

The receiver ships dark (D452–D454). Keep the generic hook closed. Only the owner enters delivery
URLs, provisions secret versions and changes the HCP workspace. **Put the summary types on hold in
Garmin's tools before any deploy or change that takes ingest down. Release them after ingest is
healthy and the delivery checks pass.** Holds and retries last up to seven days. A failed delivery
retries hourly. The receiver must commit and answer 200 within 30 seconds.

**The owner removes `dailies` and `activities` from Garmin's tools now.** Of the six URLs below,
keep only `sleeps`, `hrv`, `deregistrations` and `permissions` there until the PR publishing
privacy 2026-12-23 adds the other two names to `CONNECT_GARMIN_PUSH_TYPES` in `deploy/run/config.env`.
After that rollout, enter those two URLs again. Keep deliveries on hold while the receiver is dark.
Ingest requires both link notices whenever any data route is listed. Each data route also requires
a policy in force that covers its kind. Each account needs consent meeting both the kind's minimum
and `CONNECT_MIN_POLICY_VERSION` (D452).

**Report a leaked segment, a confirmed breach or a weakness that threatens Garmin's systems or
data to Garmin within 24 hours.** Use the security contact in Garmin's developer portal. Keep the address,
delivery URLs and network list out of the repo and incident tickets. On a leak, hold deliveries,
replace the segment immediately and remove the compromised version from both slots.
**Tell Garmin before adding a vendor or changing infrastructure.** Keep the vendor list supplied
to Garmin in step with Section 6 of the privacy policy.

**Overnight series (D471 and D472).** PR #501 is preparation only. Keep both switches off.
This change leaves the single-account pilot, the current sleep and HRV routes and the model unchanged.
The importer derives no statistics for disabled series. Delivery status alone cannot confirm the presence
of individual measurements.

For each series separately, before changing its switch:
1. Confirm with the owner using an authorized, non-empty example or provider specification. Check the
   offset origin (UTC start), unit (seconds), cadence, missing markers and representation (breaths per
   minute for respiration, percent for oxygen). Renumbered keys, scrambled values and UI averages
   cannot establish the wire format. Keep raw material private. Report only the verification outcome.
   For a regular cadence, round duration in seconds divided by interval in seconds up to the nearest
   whole point. Confirm that the longest supported series fits 1440 points. Resolve denser inputs first.
2. Obtain the corresponding decision. Publish a policy naming the direct series and collect consent.
   Keep the pilot cap at 1. End preview and require current consent at intake and under the write lock.
   Confirm that pending and held records admitted before the new grant cannot be used for new series.
   The series lists in backend/internal/config/connect.go are empty. Add only the reviewed version to
   the matching list in the release PR. The deployment renderer checks the same lists.
3. For respiration, prepare the model version assigned by the head architect, scoring documentation,
   changelog, calibration and rollback. Obtain separate approval for the recompute. Oxygen is display only.
4. In a separate release PR enable only the approved series, with the sleep route and apply enabled.
   Run the premerge check on that head, deploy through main and verify a newly delivered night with
   an authorized reference. Compare the overnight mean and wake day in the existing daily response
   (resp_rate or spo2) and in the app. Check sleep and HRV are unchanged. Test a long night and a gap.
5. Roll back ingestion by switching that series off through a PR. Stored samples remain. Follow the
   model release plan separately if scores need rollback. No automatic replay, backfill or recompute.

1. **Before PR B merges**, the owner sets the sensitive HCP Terraform variable `garmin_push_cidrs`.
   It has no default. Use `[]` while dark to leave only the prefix denial at priority 950. Before
   activation supply 1–40 IPv4 or IPv6 networks without a catch-all. Keep the list out of source,
   terminal output and tickets. Never run a full plan here. It includes an unrelated nutrition job
   destruction.

   **Plan the five confidential endpoints first (D456).** The owner runs only these ten targets.
   Expect **10 to add, 0 to change, 0 to destroy**. Stop on any other result.

   ```bash
   terraform -chdir=infra/gcp plan \
     -target='google_secret_manager_secret.this["connect-garmin-authorize-url"]' \
     -target='google_secret_manager_secret_iam_binding.accessor["connect-garmin-authorize-url"]' \
     -target='google_secret_manager_secret.this["connect-garmin-token-url"]' \
     -target='google_secret_manager_secret_iam_binding.accessor["connect-garmin-token-url"]' \
     -target='google_secret_manager_secret.this["connect-garmin-user-id-url"]' \
     -target='google_secret_manager_secret_iam_binding.accessor["connect-garmin-user-id-url"]' \
     -target='google_secret_manager_secret.this["connect-garmin-permissions-url"]' \
     -target='google_secret_manager_secret_iam_binding.accessor["connect-garmin-permissions-url"]' \
     -target='google_secret_manager_secret.this["connect-garmin-registration-url"]' \
     -target='google_secret_manager_secret_iam_binding.accessor["connect-garmin-registration-url"]'
   ```

   After applying only those reviewed targets, the owner adds version 1 to each of the five
   URL containers above using the hidden `put` prompt in GCP step 5. Take each value directly
   from the portal, without a newline. Never paste it anywhere else. Clear the clipboard
   after each entry with `pbcopy < /dev/null`. Record only version numbers. Only `ryft-api`
   may read them.

   **Then plan the receiver separately.** The owner checks that only the two containers, their
   ingest bindings, the policy and the logging sink change. Expect 4 to add, 2 to change and 0 to destroy on the initial plan.
   Stop on any destruction. Use the same targets for the owner apply.

   ```bash
   targets=(
     '-target=google_secret_manager_secret.this["connect-garmin-push-segment"]'
     '-target=google_secret_manager_secret.this["connect-garmin-push-cidrs"]'
     '-target=google_secret_manager_secret_iam_binding.accessor["connect-garmin-push-segment"]'
     '-target=google_secret_manager_secret_iam_binding.accessor["connect-garmin-push-cidrs"]'
     '-target=google_compute_security_policy.edge[0]'
     '-target=google_logging_project_sink.ryft_logs'
   )
   terraform -chdir=infra/gcp plan "${targets[@]}"
   terraform -chdir=infra/gcp apply "${targets[@]}"
   ```

2. Generate 24 random bytes as 48 lowercase hex characters in the owner's password manager. Add
   the value without a newline to `connect-garmin-push-segment` and the same networks as a comma
   list to `connect-garmin-push-cidrs` (GCP step 5's hidden prompt). Only `ryft-ingest` reads them.
   On range changes update both HCP and the pinned secret. Add new ranges in both places before
   removing retired ones. Verify the sink exclusion and policy before releasing deliveries.
3. In the activation PR serve `garmin` with D451's api settings and pin `CONNECT_GARMIN_PUSH_SEGMENT`
   and `CONNECT_GARMIN_PUSH_CIDRS` in ingest.yaml to those numbered versions. Check `make cloudrun-check`
   and let the merge to main run deploy.yml. Match the URLs in Garmin's tools to the deployed list,
   substituting the private segment only there. Before activation the owner checks the privacy text for the
   14-day retention period and the handling of access requests for data absent from the export.

   | Delivery | URL |
   | --- | --- |
   | Sleep | `https://ingest.ryftlab.de/connect/garmin/<segment>/sleeps` |
   | HRV | `https://ingest.ryftlab.de/connect/garmin/<segment>/hrv` |
   | Deregistration | `https://ingest.ryftlab.de/connect/garmin/<segment>/deregistrations` |
   | Permissions | `https://ingest.ryftlab.de/connect/garmin/<segment>/permissions` |
   | Daily summaries (from 2026-12-23) | `https://ingest.ryftlab.de/connect/garmin/<segment>/dailies` |
   | Activities (from 2026-12-23) | `https://ingest.ryftlab.de/connect/garmin/<segment>/activities` |

4. To change the segment, add a fresh version, pin it as `CONNECT_GARMIN_PUSH_SEGMENT` and pin
   the previous version of the same secret as `CONNECT_GARMIN_PUSH_SEGMENT_PREVIOUS`. After rollout,
   change every configured URL and verify successful deliveries on the current slot. Check the previous
   slot below. After 24 hours without a previous match, remove PREVIOUS by PR and retire that
   version. Wait seven days without a match if retries reuse the old URL.
5. Connect the owner's own account. After the first test delivery check **Cloud Trace** in the
   project for an ingest span at that time. In a private session inspect URL and path attributes
   for the segment without copying or searching for its value. Logging exclusions do not cover
   traces. If exposed, hold deliveries, follow the leak procedure above and disable the Cloud
   Trace API before retesting. Otherwise document the check and result without values. If there
   is no sampled delivery, repeat the check on a sampled one or disable Trace before wider use.
6. Wait for a night and allow one tick for processing. Check accepted deliveries and holds below.
   Data stays outside scoring until RFT-110. From `backend/` use a privately supplied
   `DATABASE_URL` for `ryft_ingest`; the tool reads in a read-only transaction. This role can read inbox payloads.
   Run `go run ./cmd/garmin-shapes -user <owner-uuid>` (`-failed` for the `parse` failures only).
   The tool replaces numbered fixtures in `internal/connect/garmin/testdata/shapes/` from held,
   pending or failed items. Boolean values become false and non-identifier keys are renamed.
   Review the keys, types and selected enumerations before committing any synthetic file.
   Never save a raw delivery.

#### Verify Garmin direct

Before entering URLs, check the edge and sink. These commands print priorities, actions, preview
flags and exclusion names only. Expect one enforced allow per four networks starting at 900 (D453), then an
enforced 404 at 950 on every host. With an empty list expect only 950. Check that the enabled
exclusions include `connect-garmin-push`.

```bash
gcloud compute security-policies describe ryft-edge --project=ryftlab-prod --format=json |
  jq -e '[.rules[] | select(.priority >= 900 and .priority <= 950) |
          {priority,action,preview}] | sort_by(.priority)'
gcloud logging sinks describe ryft-logs --project=ryftlab-prod --format=json |
  jq -e '[.exclusions[] | select(.disabled != true) | .name]'
gcloud run services describe ingest --region=europe-west1 --project=ryftlab-prod \
  --format='value(status.latestReadyRevisionName,status.traffic.percent)'
```

After a test delivery, read the `connect push` line. The sink excludes Garmin request entries
from Cloud Run and the load balancer even on a 5xx. Look for `accepted` and then `held` for
data within one 15-minute tick. After our DELETE, an accepted deregistration with `unknown_user`
is expected. It creates no inbox row or event. A full receiver answers 429. Storage failure, `over_cap` or
`id_collision` returns 503 even if some items committed. Both responses include `Retry-After`.
The receiver allows 20 seconds including the body read. A read timeout is a 404 with reason
`timeout`. The last query should return no timestamps before retiring the previous slot.
Use `--freshness=7d` for retries to old URLs.

```bash
L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs)
G='resource.type="cloud_run_revision" AND resource.labels.service_name="ingest" AND jsonPayload.provider="garmin"'
gcloud logging read "$G"' AND (jsonPayload.message="connect push" OR jsonPayload.message="connect inbox" OR jsonPayload.message="connect push not stored")' \
  "${L[@]}" --freshness=1h --limit=50 \
  --format='table(timestamp,jsonPayload.kind,jsonPayload.outcome,jsonPayload.reason,jsonPayload.error_class,jsonPayload.over_cap,jsonPayload.id_collision,jsonPayload.unversioned)'
gcloud logging read "$G"' AND jsonPayload.message="connect push" AND jsonPayload.segment="previous"' \
  "${L[@]}" --freshness=24h --limit=1 --format='value(timestamp)'
```

#### Roll back Garmin direct

Put every configured delivery type on hold in Garmin's tools. Re-pin the previous known-good images
through the deployment PR and let `deploy.yml` roll them out. Leave migration 0120 in place.
An older ingest may never purge held rows. The owner runs this in the SQL editor now and daily
until no held rows remain or the purge is running again. Never replay a hold.

```sql
DELETE FROM provider_inbox
WHERE provider = 'garmin' AND state = 'held'
  AND received_at < now() - interval '14 days';
```

Verify readiness and the delivery checks above, then release the hold. If the previous image
lacks the receiver, keep delivery types disabled until a compatible image passes the checks.

#### Garmin: replay the two failed rows (D468 step 3)

The owner's account has one sleep and one HRV row that the older adapter failed with `parse`. The
replay moves exactly those two rows back to pending. It never touches held rows, other errors,
other accounts or other providers.

Preconditions:

- PR A (step 3) is merged and `deploy.yml` has rolled out ingest.
- `CONNECT_GARMIN_APPLY` may be on or off. Off holds the replayed rows, on applies them.
- Run before **30 Dec 06:00 UTC**. The replay keeps `received_at`, so the tick's expiry still
  fails a pending row 7 days after its receipt (31 Dec 06:29 UTC for the earlier row). The tick that
  republishes the rows also runs the expiry right after, so the consumer needs time between the two. The
  tool refuses under 2 hours before the earliest expiry; the day of margin covers a slow consumer or a retry.
- Rows held before this deploy carry inbox version 0, so a provisional copy could replace a held final.
  Switch `CONNECT_GARMIN_APPLY` on soon after the deploy: the drain applies the held finals within a tick,
  and the store's rank then protects them. `-check` prints them as `held from before the deploy: n`.
  When n > 0, merge the on-PR within minutes of the green deploy.

The tool is for the owner's own account only: the D459 preview account, the one Garmin link. Never run it
for another account. Set `DATABASE_URL` for `ryft_ingest` privately, as for `garmin-shapes` (the pooler,
`docs/work/garmin-shapes/OWNER-COMMAND.md`), with `sslmode=verify-full`. `-effect` reads that account's
held and failed Garmin payloads and its sleep segments in the window into memory on the operator's
machine. It parses them there and prints counts only; nothing is written to disk. From the repo root:

```bash
./scripts/garmin_replay.sh -user <uuid> -check    # read only
./scripts/garmin_replay.sh -user <uuid> -effect   # read only
./scripts/garmin_replay.sh -user <uuid> -apply    # one transaction
```

The tool prints counts and kinds only: no account, record id, payload, value, date or database error.

- `-check` prints `2 rows: hrv 1, sleep 1; expires in 70 h; held from before the deploy: 0` and exits 0.
  The hours are whole hours left before the earliest row expires, rounded down. The last part counts the
  account's held sleep rows from before the deploy (inbox version 0; see the preconditions). Any other count
  is printed (for example `0 rows` or `1 row: sleep 1; expires in 70 h`) and exits 1. So does a pair with
  under 2 hours left, which adds `; too late, under 2 h left`. A blocked account (D469) adds
  `; account blocked` and exits 1 too. `-apply` refuses in the same cases.
- `-effect` counts what the held and failed rows would change, in one read-only transaction. It parses the
  payloads in memory and takes the days in the account's zone:
  `rows: held 0 (sleep 0, hrv 0), failed-parse 2; days queued for a rescore: 3; of them with an Apple Health
  night: 1; with an Apple Health HRV: 2; nights 1 (new 0, would win 1); replaces a stored Garmin record: 0;
  stale: 0; days whose night changes: 1; hrv stored, not scored before step 4: 1; nights final 1, provisional 0`
  (`; not parsed n` if the adapter still refuses a row).
  - A queued day is not a changed score. **`days whose night changes`** answers that: `new` plus `would win`.
  - `nights` are the scoring nights (20:00 to 13:00) the Garmin records fall in.
  - `new` counts nights with no Apple Health night.
  - `would win` counts nights where scoring's own pick keeps the Garmin night (`scoring.DedupSleepSources`). That
    pick keeps the source with the most minutes asleep, whole, never a sum; a tie goes to the name that sorts first,
    which is the Apple Health source.
  - `replaces a stored Garmin record` counts records that would delete an overlapping stored Garmin record.
  - `stale` counts provisional records over a stored final one: nothing is written, and they are in no night.
  - HRV rows are stored and move no score before step 4; recovery reads SDNN only.
  - The counts are an upper bound. A copy that the apply would find stale by arrival still counts, and so does an
    earlier record of a night that a later one replaces.
  - The size of the change per output is in `docs/work/2026-12-26-garmin-step3/effect.md`.
- `-apply` locks the rows. If they are exactly one hrv and one sleep row, it sets them pending with a
  new revision, attempts 0, and no error or `processed_at`. Payload, `received_at` and `hold_released_at` stay.
  It prints `2 rows pending again: hrv 1, sleep 1; the next tick republishes them`.
  Otherwise (other counts, or under 2 hours left) it rolls back and prints the `-check` line with
  `; nothing changed`, exit 1.
- Exit codes: **0** done; **1** nothing changed, and the counts say why; **2** usage (flags or
  `DATABASE_URL`); **3** the database step failed. With 3 the transaction rolled back and nothing changed;
  run `-check` again.
- A second `-apply` is a no-op: `0 rows; nothing changed`, exit 1.
- The replay writes no event. Within 15 minutes the next ingest tick's republish sends
  `inbox.received` for pending rows received over an hour ago. It skips a blocked account and a
  paused `connections` scope. The consumer then holds the rows (switch off) or applies them once
  (switch on): one night, one HRV record, one ingested event for both.
- Check afterwards with `-check` (`0 rows`, exit 1) and the ingest log of the last hour. There is no
  account filter; the lines carry none:

  ```bash
  gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="ingest"
    AND jsonPayload.message="connect inbox" AND jsonPayload.provider="garmin"' \
    --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs \
    --freshness=1h --limit=20 --format='table(timestamp,jsonPayload.kind,jsonPayload.outcome,jsonPayload.days)'
  ```

  - Switch on: one line `outcome` `processed`, `kind` `sleep` or `hrv` (whichever event came first).
    The other row went in the same batch; `connect inbox batch` shows `records` 2.
  - Switch off: one line `outcome` `held` per kind, `sleep` and `hrv`.
  - The message key on Cloud Run is `message`, not `msg` (logx.NewCloud).

#### Garmin: the inventory (read only)

`-inventory` shows, for the one pilot account, what arrived from Garmin and from Apple Health, what
is stored and whether the day has a value: for HRV, respiration and SpO2, per local wake day. It
writes nothing. It runs one `READ ONLY` transaction (checked, always rolled back) and reads only
what `ryft_ingest` may select; no migration or grant. Set `DATABASE_URL` for `ryft_ingest` as for
the replay above. Optionally set `SCORES_DATABASE_URL` for `ryft_api` (it has SELECT on
`daily_scores` since migration 0009; `ryft_ingest` has none): the tool then also reads the stored
score per day, in its own checked `READ ONLY` transaction, always rolled back; no new grant, no
migration. Unset, the stored scores are not read and the tool still exits 0. From the repo root,
with placeholders only, for the pilot window:

```bash
DATABASE_URL=… SCORES_DATABASE_URL=… scripts/garmin_replay.sh -inventory -user <uuid> -from 2026-12-24 -to 2026-12-30
```

`-from` and `-to` are local wake days (`YYYY-MM-DD`, from ≤ to, at most 92 days); they are refused
with any other mode. Exit codes: **0** printed; **1** no such account (nothing read); **2** usage;
**3** a database step failed, the inventory's or the stored scores' (`needs a read-only
transaction` if a transaction could write). Every read runs before anything is printed, so an exit 3
prints nothing on stdout, and never the URL, the account or the database's error text.

It prints states, yes/no, whole hours, dates and counts: never a value, an account, a record id, a
payload or a database error. Garmin payloads (pending, held, failed) are parsed in memory with the
breathing and oxygen series off, only to place each delivery on its day.

- `account:` link active yes/no (the link status: `connected`, `needs_reauth`, `revoked`, `none`),
  blocked yes/no (D469), the account's IANA zone (`invalid (days in UTC)` if it does not load).
- `consent in force names Garmin:` yes when the newest unrevoked grant's version is 2026-12-23 or
  later and on the direct-connection list (`model.DirectConnectionPolicyVersions`); the version
  date, or `none`.
- `permissions:` our own labels for what the link's permissions carry, sorted: `health` (sleep,
  HRV and the daily data), `activity` (workouts), `other` for a name that carries nothing; never
  the provider's strings, `none` without any.
- Two tables, the window first, then the history (every day with a Garmin delivery or a sample of
  the three signals). A wake day is the local date whose night window (20:00 to 13:00,
  `scoring.NightWindow`) holds a delivery's night end (a sleep record's last segment, an HRV
  record's last sample) or a sample's start; one outside every window counts on its own date. Per
  day six rows: `hrv`, `respiration`, `spo2`, each for `direct` (origin direct, vendor garmin) and
  `apple` (Apple Health, the HealthKit sync).
  - `deliv`: a Garmin delivery on that day. Respiration and SpO2 ride inside the sleep delivery,
    so their delivery is the night's sleep delivery. `n/a` for Apple Health.
  - `state`: `pending`, `processing` (pending, taken at least once), `held`, `failed`, `processed`,
    `dropped`; with several deliveries the one furthest along. `n/a` for Apple Health.
  - `left`: held or failed only, whole hours, rounded down, until the purge deletes the row: held
    14 days from receipt, failed 7 days after it was processed (`-` for a failed row without a
    processing time: no purge counts down). This is not the replay line's 2 hours, which is the
    margin before the expiry (7 days from receipt) once a row is made pending again.
  - `stored`: samples of the signal from that source with that wake day or inside its window.
    `window`: samples inside the window scoring reads for the day (`scoring.OvernightOf`: an hour
    before the night's start to two hours after its end; without a night, 20:00 to 13:00).
  - `value`: the day has a value from that source. The stored score (`daily_scores`) is not readable
    as `ryft_ingest` (the stored scores table below reads it as `ryft_api`, presence and labels
    only), so the tool computes it from the stored rows through scoring's own read
    (`scoring.DayStart`, `OvernightSpan`, `OvernightOf`, `OvernightSource`, and for HRV model
    2026.12.5's method pick `InventoryHRV` with `HRVReading`, D479): the
    path the scoring service takes when it writes what `GET /v1/days/{day}` returns. A day queued
    and not yet scored prints `no` with `queued`; a day scoring closed without a score (no consent,
    `score_queue.closed_reason`) prints `no` with `closed`. Scoring prunes queue rows a day after
    they close, so an older closed day reads as scored.
  - `reason` when `value` is `no`, the first that applies, from this closed list:

    | reason | meaning |
    |---|---|
    | `no_delivery` | direct: no Garmin delivery on the day |
    | `pending` | the delivery waits for the consumer (`pending` or `processing`) |
    | `held` | the delivery is held (`CONNECT_GARMIN_APPLY` off) |
    | `failed_parse` | the delivery failed with error `parse` |
    | `expired` | the delivery failed with error `expired` |
    | `failed_other` | the delivery failed with another error |
    | `dropped` | the delivery was dropped (consent, permission, link or stale) |
    | `switch_off` | respiration, SpO2: sleep applied, no series sample stored (series off) |
    | `no_samples` | no sample of the signal from this source (direct: HRV applied, none) |
    | `outside_window` | samples stored, none inside the window scoring reads |
    | `not_scored` | in the window, but no reading scoring takes (Garmin's 5-minute RMSSD points) |
    | `method_undecided` | HRV: SDNN and RMSSD both read in the window; scoring picks the method used on more of the 30 scored days before, which this tool does not read (the stored scores table shows the pick) |
    | `queued` | this source gives the value, but the day waits for scoring |
    | `closed` | this source would give it, but scoring closed the day without a score |
    | `other_source_won` | scoring keeps another source (the night's first; another vendor too) |
    | `no_reading` | no positive reading inside the window |

  - `summary` (HRV, `direct` only; `n/a` elsewhere): `yes` when a stored Garmin night summary
    belongs to the day: an RMSSD sample of the direct Garmin source whose end is after its start,
    with a value above 0, placed on the wake day of its end (as a night is). The night's 5-minute
    points (end equal to start), a value of 0, Apple Health's RMSSD or SDNN and another vendor's
    samples never count. `sum_win`: `yes` when such a summary starts inside the window scoring
    reads for the day (the `window` column's window). Neither prints the value or the times.
- `stored scores (daily_scores):` after the window table, with `SCORES_DATABASE_URL` set: one row
  per wake day of `-from`..`-to` (`daily_scores.day` is the account's local date, the same day):
  - `row`: `yes`/`no`, a stored score for the day.
  - `model`: the stored `model_version` when it has the shape `YYYY.M.D` (`^[0-9]{4}\.[0-9]{1,2}\.[0-9]{1,2}$`),
    else `other`; `none` when NULL or without a row.
  - `hrv_ms`: `yes`/`no`, presence only; the number is never printed.
  - `hrv_metric`: the stored label, from the closed set `rmssd`, `sdnn`, `none` (NULL), `other`.
  - `coverage`: what `GET /v1/days/{day}` returns as `coverage.hrv_metric` on model 2026.12.5:
    `rmssd` or `sdnn` for that stored label, `absent` when it is NULL (`other` cannot be stored:
    the CHECK of migration 0042).

  Then `stored scores: N days with a row, H with hrv_ms, R with rmssd label` (counts only).
  Without `SCORES_DATABASE_URL` one line: `stored scores: not read (SCORES_DATABASE_URL unset)`.

- `earliest usable day, <signal>:` per source the first history day with a value, or `none`.
- `deliveries without a day:` deliveries no day could be placed for, by kind and state: a payload
  the adapter refuses, or a processed or dropped row whose records are gone.
- `replay pair (failed hrv 1 + failed sleep 1, error parse, ≥2 h left): yes/no` is the replay
  above's `ReplayState.Ready`: exactly one failed/parse HRV and one sleep row with a payload, at
  least 2 hours before the earlier expires, account not blocked. `yes` means `-check` would exit 0.
  The expected answer in production is `no`; the inventory never runs the replay.

#### The apply switch (`CONNECT_GARMIN_APPLY`)

`CONNECT_GARMIN_APPLY` in `deploy/run/config.env` is `off` (D468):

- Off: ingest holds Garmin sleep and HRV.
- On: ingest applies them, ranked, and each tick drains the held rows into the data.
- A value other than `on`/`off` reads as off with one warning.

Turning it on is a one-line `config.env` PR that `deploy.yml` rolls out. Setting it back to off holds
new deliveries again and stops the drain. Data that was already applied stays.

**Rollback is the switch, never the image.** To back out step 3, set `CONNECT_GARMIN_APPLY=off`. Never
re-pin an ingest image from before step 3. An older image ranks a sleep summary at 0, 1 or 2 (or its
change time), below the `rank<<40` versions this image stores. Every later sleep update for an id stored
since would then be `stale` at the hook and dropped. A TickMissing on ingest's step `connect inbox` with
`drain held` is the same: switch off first (`docs/OBSERVABILITY.md`, runbook line).

#### Garmin: re-deliver older nights (owner-run)

The owner asks Garmin to send his account's older sleep or HRV records again. The api makes the call
(`POST /v1/admin/users/{id}/garmin/backfill`, key only; `docs/API.md` → Admin routes → Garmin
re-delivery). `cmd/garmin-backfill` is the client. It is never automatic, it runs only while
`CONNECT_GARMIN_USER_CAP=1`, and it never refreshes a token or changes the connection. The records
arrive later by the normal push, through the inbox and D468's ranking.

**Config.** The code knows no host, path or parameter of the provider. All of it comes from the
owner's agreement:

- Secrets (api only, pinned by version): `connect-garmin-backfill-sleep-url` →
  `CONNECT_GARMIN_BACKFILL_SLEEP_URL`, `connect-garmin-backfill-hrv-url` →
  `CONNECT_GARMIN_BACKFILL_HRV_URL`. Each value is `<METHOD> <url-template>`: `GET` or `POST`, a
  space, then an `https` URL with `{start}` and `{end}` exactly once each, outside the host. The api
  fills them with **Unix seconds**, half-open: `{start}` is 00:00 of the first day in the account's
  zone, `{end}` is 00:00 of the day after the last day. The template must take Unix seconds. A type
  without its secret is `not_configured`.
- Limits (secrets, api only, pinned by version in `deploy/run/config.env` like the templates; the
  values come from the owner's agreement and are never in git): `connect-garmin-backfill-max-days` →
  `CONNECT_GARMIN_BACKFILL_MAX_DAYS` (days per request), `connect-garmin-backfill-max-age-days` →
  `CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS` (oldest first day, at most 399: ingest drops records ending
  over 400 days ago), `connect-garmin-backfill-spacing` → `CONNECT_GARMIN_BACKFILL_SPACING` (seconds
  between two calls). The pins are `CONNECT_GARMIN_BACKFILL_MAX_DAYS_VERSION`,
  `CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS_VERSION` and `CONNECT_GARMIN_BACKFILL_SPACING_VERSION`. All
  three or the route answers `not_configured`.
- **A bad value never stops the api.** The five values (two templates, three limits) are all or none:
  once any is pinned, a missing one, a malformed template (method, `https`, host, `{start}`/`{end}`
  once each), a limit that is not an integer or is outside the range below turns the **whole
  backfill route** off: it answers `not_configured` for both types, everything else serves. The api
  logs one warning per bad value at start, `garmin backfill disabled` with `variable` (the env name,
  its secret is the lower-case kebab form, `CONNECT_GARMIN_BACKFILL_SPACING` → `connect-garmin-backfill-spacing`) and `reason` (`missing`,
  `not_a_number`, `out_of_range` or `invalid_template`), never the value. None pinned is silent.
  CI cannot see secret values, so after a pin check the start-up logs for that warning.
- **Before pinning a limit version**, check the secret's value is a plain integer in our range
  (`internal/config/connect.go`; RYFT's bounds, not the provider's): `MAX_DAYS` 1–399,
  `MAX_AGE_DAYS` 1–399, `SPACING` 1–86400 seconds. Check it without printing the value, for example
  `gcloud secrets versions access <n> --secret=connect-garmin-backfill-spacing | awk '/^[0-9]+$/ && $0 >= 1 && $0 <= 86400 {print "ok"}'`
  (399 for the two day limits); no `ok`, no pin.
- Ingest's `CONNECT_GARMIN_PUSH_TYPES` must list the type, or the deliveries are refused.

**Order.**

1. HRV now. It is stored as RMSSD; it moves scores only after #497.
2. Sleep with breathing and oxygen only after D471 and the activation (#501). A re-delivered night
   keeps those series only if the switches are on when it arrives. Otherwise they are dropped after
   processing, as today.
3. Then run `garmin-inventory.sh` (#500) to see what arrived.

**Run it.** From `backend/`, with the admin key in the environment (`scripts/lib/admin.sh` says how
to read production's without showing it). A dry run first; it is the default and calls nothing:

```bash
go run ./cmd/garmin-backfill -user <uuid> -from 2026-10-01 -to 2026-12-20 -types hrv
go run ./cmd/garmin-backfill -user <uuid> -from 2026-10-01 -to 2026-12-20 -types hrv -request
```

- The dry run prints per type the checks (link, consent, permission, token, spacing), the chunks
  (`max_days` each, the last one partial), the calls and the expected time (calls × spacing). Exit
  0 when every chunk is `ready`, else 1.
- `-request` asks chunk by chunk, waits the spacing (plus 2 s) between calls and prints counts and
  states. It stops at the first state other than `accepted` (exit 1). Fix the cause, then run the
  remaining range again.
- `unknown_outcome` means the request left and no answer came. Check `garmin-inventory.sh` before
  asking again.
- `token_expired`: the token is refreshed by the api's tick, never here. Run again after
  `refresh_due_at` (the dry run prints the expiry).
- `API_URL` defaults to `https://api.ryftlab.de`. The tool never prints the key, the account id, a
  token or anything of the provider's.

**Can a range be requested twice?** Yes, but the route refuses an overlap of an earlier request of the
type that the provider took or may have taken (`accepted`, `unknown_outcome`, `provider_duplicate`, or a
claim with no answer) with `already_requested` unless `-repeat` is given. Inside the spacing it answers
`too_soon`. Both read the admin audit, so they hold across instances. Requests for one account are
serialised: under a per-account database lock the route reads the audit and writes its claim row
(`state` `requested`) before the call, so two concurrent requests make one call and the other is
`too_soon`. If the answer's audit row is lost (a failed write after the call), the claim still counts
for the spacing and the repeat guard. Whatever arrives, the inbox makes a repeat harmless:

- The same record with an identical body, while its inbox row exists, is a `duplicate`: nothing new.
  Rows stay 30 days after processing.
- The same record with a different body replaces the stored one only when its version is not lower.
  A provisional copy of a final night is `stale`. The night's records are replaced, never summed, and
  its days are rescored.
- A purged row or another id for the same night is stored as new, then ranked by the store against
  what the applied night itself carries (0132: its version and receipt on its rows, whether or not
  its inbox row still exists). A provisional copy over a stored final, or an older copy (an earlier
  change time; for HRV also a copy without a change time over one with), is dropped `stale` and the
  stored night stays. A copy of the same version replaces it in place (never summed, its day
  rescored), and so does a newer one. Exception: nights applied before 0132 that 0132 could not place
  (their inbox row already purged, or its latest revision not applied) carry no version. They rank as
  the lowest version of their state (HRV: 0) received before any real copy, so any copy with a change
  time, or of equal version, replaces them; a provisional copy still never replaces a final one.
  `docs/work/2026-12-28-garmin-backfill/ranking-report.md` shows the effect on a synthetic history.

**Roll back.** Empty all five `CONNECT_GARMIN_BACKFILL_*_VERSION` lines in `deploy/run/config.env`
(a config PR; the limits are all or none, a single empty one also closes the route): the route
answers `not_configured`. Nothing is stored but audit rows; requests already accepted still deliver
as normal pushes. Rolling the api or ingest image back past 0132 leaves the columns: an old ingest
image keeps the old `record_version` on rows it upserts and ranks those rows as before 0132 (the
inbox arrival rule), which is harmless; the new image ranks them again by what they carry.

### First connection (the owner's account)

D457: Garmin is served for one account, the owner's, with a cap of 1. D459: until privacy 2026-12-23 is
in force, that account connects under the **preview**. Every connection gate asks one rule
(`model.ConnectGate`). While the policy in force (2026-12-17) names no connection, it lets through only
the account that is the single entry on the `connect.garmin` allow-list (enabled, 0 %), and only when:
- `CONNECT_GARMIN_PREVIEW=on` and `CONNECT_GARMIN_USER_CAP=1`;
- the kind is sleep, HRV or a link notice;
- the account's health-data consent is to the policy in force.

In this order:

1. **Merge and deploy.** Before the merge, keep the four summary types on hold in Garmin's tools. The
   merge runs `deploy.yml`: the migrate job applies 0121, then api and ingest roll; the site job does
   nothing new. 0121 lets ingest read the `connect.garmin` row only. Then run **Verify Garmin direct**
   above (edge, sink, ingest's ready revision) and release the hold. If api or ingest does not become
   ready, read the revision's startup error: a switch refused by config, or a pinned secret version.
   The old revision keeps the traffic.
2. **The flag**, from the repository root on an up-to-date `main`. The script reads the admin key from
   Secret Manager at the version `api.yaml` pins (or from `ADMIN_API_KEY`), never prints it, previews
   without `--apply` and reads the flag back after the write. It prints a `previous:` line, the command
   that restores the old row; keep it private (it can name accounts).

   ```bash
   python3 -I scripts/garmin_flag.py on <owner-uuid>            # preview: GETs only
   python3 -I scripts/garmin_flag.py --apply on <owner-uuid>    # enabled, rollout 0 %, allow-list = that account
   ```

   `scripts/beta_flags.py --apply` keeps this row as it is (it only holds the rollout at 0 %, D457).
   The preview needs exactly this one id on the list: a second id, or a rollout (the admin route refuses
   one for this key), closes it for both accounts. The account's consent must be to 2026-12-17. If the
   app has not asked for it since the 17th, open the app first and accept.
3. **Connect in the app:** Profile → Devices & sync → Direct connections → Garmin. The app shows Garmin
   from the flag and from what `GET /v1/me/connections` answers; it has no policy check of its own. It
   reloads both at its next start (at most 6 h into a running session), so close and reopen it first.
   Sign in at Garmin, allow the health export, and come back to the app.
4. **What to read** (and paste, if asked: none of these carries a health value or a Garmin user id).
   - api's lines for the flow, within minutes:

     ```bash
     L=(--project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs)
     gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND (jsonPayload.message="connect start" OR jsonPayload.message="connect callback" OR jsonPayload.message="connect confirm")' \
       "${L[@]}" --freshness=1h --limit=20 --format='table(timestamp,jsonPayload.message,jsonPayload.provider,jsonPayload.status,jsonPayload.reason,jsonPayload.outcome)'
     ```

     Expect `connect start`, then `connect callback` with `status` `ok`, then `connect confirm`.
   - The connection and its permissions, in the SQL editor as the owner (never `provider_user_id`,
     `payload` or a `*_enc` column):

     ```sql
     SELECT provider, status, status_reason, permissions, permissions_at, connected_at, last_data_at
       FROM connections WHERE user_id = '<owner-uuid>' AND provider = 'garmin';
     ```

     Expect `connected` and a permission list that includes the health export.
   - A delivery by type and result: the `connect push` and `connect inbox` query in **Verify Garmin
     direct** (kind, outcome, reason, counts). A permissions notice comes when permissions change; data
     comes after a sync of the watch. Data rows end `held` (RFT-110 is on hold: no score reads them):

     ```sql
     SELECT kind, state, error, count(*), max(received_at) FROM provider_inbox
      WHERE user_id = '<owner-uuid>' AND provider = 'garmin' GROUP BY 1, 2, 3 ORDER BY 1, 2;
     ```

5. **If the token exchange is refused** (`connect callback` with `reason` `exchange_failed`, the app
   shows an error, and Garmin is not down): switch the client credentials to the form body, a one-line
   config PR, then connect again:

   ```bash
   git fetch origin && git switch -c deploy/garmin-token-form origin/main
   # deploy/run/api.yaml, after CONNECT_GARMIN_REGISTRATION_URL's line, one line:
   #   - { name: CONNECT_GARMIN_TOKEN_AUTH, value: form }
   make cloudrun-check
   git commit -am "deploy: Garmin token authentication by form body"
   git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
   ```

   Its merge rolls api only. If `form` is refused too, stop: the client id, secret or token URL version
   is wrong (**Provision Garmin credentials before activation**).
6. **The first night.** Wear the watch, sync it in the morning, and allow one tick (15 minutes). Read
   step 4's last two queries: `sleep` and `hrv` rows `held`, nothing `failed`. A `failed` row with
   `parse` is a shape the adapter does not know: step 7 records it.
7. **Record the shapes** (D454), as **Garmin direct** step 6: from `backend/`, with the privately supplied
   `DATABASE_URL` for `ryft_ingest` (the transaction pooler is fine). The tool reads in one `BEGIN READ ONLY`
   transaction and rolls it back; if it still refuses, stop and ask, never weaken the check:

   ```bash
   cd backend
   go run ./cmd/garmin-shapes -user <owner-uuid>
   git status --short     # only internal/connect/garmin/testdata/shapes/ may change
   ```

   `-keep` defaults to `stage,nightState,validation`. The tool refuses a transaction whose
   `transaction_read_only` is not `on` (D468). With `-failed` it reads only the items that failed with `parse` and
   writes them as `failed-<kind>-<n>.json` (D468). Integer keys keep their sign and order, dates and
   date-times their layout and order; all values are replaced.

   Review every key, type and enumeration in the written files, then commit **only those fixture
   files** on a branch (`git add internal/connect/garmin/testdata/shapes/`). Never save or paste a raw
   delivery. The follow-up that settles the provisional names (below) is its own PR.
8. **Put the summary types on hold at Garmin** before any deploy or change that takes ingest down
   (**Garmin direct**), and release them after ingest is healthy and **Verify Garmin direct** passes.
9. **Roll back**, in this order:
   1. Disconnect in the app (Profile → Devices & sync → Direct connections, the Garmin connection's
      disconnect), while the flag is still on. It deletes, for good, what the connection brought: the direct sleep and HRV
      rows, the inbox rows (held ones included), the direct source and the connection; the days are
      rescored without them. The tokens go to the deregistration queue, and api tells Garmin.
   2. Wait until the queue is empty (`SELECT count(*) FROM connection_deregistrations WHERE provider =
      'garmin';` is 0). Garmin is told only while the provider is served.
   3. The flag: `python3 -I scripts/garmin_flag.py --apply off` (enabled false, 0 %, an empty
      allow-list). It deletes nothing and sends nothing; a disconnect never needs it.
   4. Hold the summary types at Garmin, then a config PR: `CONNECT_PROVIDERS=`,
      `CONNECT_GARMIN_USER_CAP=0` and `CONNECT_GARMIN_PREVIEW=off` in `deploy/run/config.env`, and the seven
      pins out of `api.yaml` and the two out of `ingest.yaml` (`make cloudrun-check` refuses any other
      mix). Its merge rolls api and ingest.

   To stop only the preview and keep everything else, set `CONNECT_GARMIN_PREVIEW=off` (a one-line
   config PR). His deliveries are then dropped as `no_consent`, and refreshes wait. Nothing is deleted
   until he disconnects.
10. **The end of the preview: publication day** (privacy 2026-12-23 in force, by 2 January 2027). Under
    a naming policy the rule ignores the preview, so the switch has no effect. `make cloudrun-check`
    refuses `CONNECT_GARMIN_PREVIEW=on` beside it, so **the publication PR sets it to `off`** in
    `deploy/run/config.env`. Then the normal rule holds for the owner too:
    - his connection stays `connected` and its tokens stay;
    - until he consents to 2026-12-23 in the app (it asks at its next start), his deliveries are
      dropped as `no_consent` (lost: there is no history at Garmin) and refreshes wait;
    - after he consents, they flow again.

    Have him open the app that day. A later cleanup may remove the switch, and migration 0121's grant
    and policy with it (a new migration; never edit 0121).

**Still to read from the first deliveries** (D454; each one lands in one place, and a change is a
follow-up PR with its golden tests):

| What | Read from | Lands in |
| --- | --- | --- |
| The delivery's HTTP header names for the user id and the client id | Garmin's private documentation or its portal's delivery view: ingest logs no request header, and the sink drops Garmin's request entries | `garminReceiver` in `backend/cmd/ingest/garmin.go`, which reads no header today (a check there is a follow-up) |
| The item fields (`userId`, `summaryId`, `changeTimeInSeconds`, the optional `kind`) | the recorded shapes (step 7) | `header` in `backend/internal/connect/garmin/provisional.go` |
| The four data envelope keys (`sleeps`, `hrv`, `dailies`, `activities`) | the recorded shapes (step 7); dailies and activities only after they are switched on | `envelopes` in `provisional.go` |
| The sleep, HRV, daily and activity field names, units and stage codes | the recorded shapes (step 7) | `stages`, the HRV, daily and activity constants in `provisional.go` and `push.go` |
| Basic or form for the token call | step 3 or 5: which one gave `status` `ok` | `CONNECT_GARMIN_TOKEN_AUTH` in `deploy/run/api.yaml` (absent = basic); `request` in `provider.go` |
| The grant refusal codes | a refused exchange or refresh, if one comes | `tokenRefusal` in `provisional.go` |

### The monitoring part of the apply (PR 2)

The PR's `infra/gcp` plan is the user's (never applied by an agent). Its monitoring lines, with
alerting on (with it off, the policy line is absent):

```bash
terraform -chdir=infra/gcp plan -out=connect.tfplan
#   + google_logging_metric.connect_pushes            ryft_connect_pushes, labels provider and outcome    = 1
#   + google_monitoring_dashboard.connections         RYFT · Connections                                  = 1 (2) to add
#   ~ google_logging_metric.notices                   filter: + the four connect kinds, ingest too;
#                                                     the label kind's description                         = 1
#   ~ google_monitoring_alert_policy.notices[0]       display_name "RYFT · Feedback and admin access"
#                                                     -> "RYFT · Notices: feedback, admin access, connections";
#                                                     the condition's name; the documentation              = 1 (2) to change
#   ~ google_monitoring_alert_policy.promql["dead-letters"], ["push-backlog"]
#                                                     the query: + dlq-ingest-hold, + ingest-inbox-received  = 2 (4) to change
#   ~ google_monitoring_dashboard.overview            the subscriptions' tiles take the new ones (regexes)  = 1 (5) to change
#   Changes to Outputs: monitoring (log_metrics + "ryft_connect_pushes", + connections_dashboard,
#   policies: the renamed one)
# plus the PR's other lines (the topology's topics, subscription and hold, rule 1900 and the WAF scope,
# the log exclusion connect-callback, the secret container): the PR's description has them.
terraform -chdir=infra/gcp apply connect.tfplan
rm infra/gcp/connect.tfplan
terraform -chdir=infra/gcp output monitoring     # 6 policies, the renamed one among them; ryft_connect_pushes among log_metrics
```

**Stop if** the plan replaces (`-/+`) `google_logging_metric.notices` or the notices policy (both are
updates in place; a replaced metric starts from nothing and the policy would point at it during the
apply), or shows a seventh `google_monitoring_alert_policy` (D244's cap, D257). Policy 6's first
connection notice can come only once a provider is served (phase 2): until then the four kinds have
no line, and a test of the policy is the feedback one (GCP 14a.9).

### The cap (notice `connect capacity`)

api counts, per provider, the `connected` and `needs_reauth` connections plus the accounts holding an
open start (10 minutes) or an unconfirmed grant, against `CONNECT_<PROVIDER>_USER_CAP` in
`deploy/run/config.env`; at the cap a start answers `409 connection_limit` and `GET
/v1/me/connections` shows `accepting: false` (a reconnect is always accepted). The notice comes at
80 %.

```sql
SELECT provider, status, count(*) FROM connections GROUP BY 1, 2 ORDER BY 1, 2;
SELECT provider, count(DISTINCT user_id) FROM connection_states WHERE expires_at > now() GROUP BY 1;
SELECT provider, count(*) FROM connection_pending WHERE confirmed_at IS NULL AND confirm_expires_at > now() GROUP BY 1;
-- needs_reauth for a week: candidates to ask to reconnect or disconnect (they hold a slot)
SELECT provider, user_id, status_reason, status_at FROM connections WHERE status = 'needs_reauth' AND status_at < now() - interval '7 days';
```

Raise the cap only as far as the programme allows (phase 2, from the programme docs), in a PR of one
line:

```bash
git fetch origin && git switch -c deploy/connect-cap origin/main
# deploy/run/config.env: CONNECT_GARMIN_USER_CAP=<n> becomes CONNECT_GARMIN_USER_CAP=<m> (that line only)
make cloudrun-check
git commit -am "deploy: the Garmin connection cap at <m>"
git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
```

Its merge's deploy rolls api with the new cap (**GCP → Deploy, roll back, rotate**). `revoked` rows
never count.

### Moving the consent cutoff (D259)

`CONNECT_MIN_POLICY_VERSION` (`deploy/run/config.env`, ingest only) is the oldest health-processing
consent version whose pushes ingest still accepts: the hook and the inbox consumer keep an account's
records while its consent is not withdrawn and is to that version or a later one. Empty means the
policy in force (`PRIVACY_POLICY_VERSION`). A withdrawn consent always drops. api's start and confirm
always require the policy in force, so a new connection or a relink consents to the new text anyway.

**When.** Decide it in the same PR as the `PRIVACY_POLICY_VERSION` change (**Beta → A new policy
text**), never in a PR of its own afterwards:
- the change touches how health data is processed (what is collected, the purpose, a processor or
  recipient, retention): the cutoff moves to the new version;
- a wording change (anything else): the cutoff stays where it is. It is pinned to a date
  (`2026-10-26` since D259), so leaving the line alone is the wording case. Never empty it: an empty
  value follows `PRIVACY_POLICY_VERSION`, so the next policy PR would drop every older consent.

The edit, in that policy PR (one line; `docker-compose.yml` does not set it):

```bash
# deploy/run/config.env, next to PRIVACY_POLICY_VERSION=<old> becoming PRIVACY_POLICY_VERSION=<new>:
#   health processing changed:  CONNECT_MIN_POLICY_VERSION=<new>
#   wording only:               leave CONNECT_MIN_POLICY_VERSION as it is
make cloudrun-check
```

`make cloudrun-check` (`scripts/check_cloudrun.py`, CI's `manifests` job) checks the rendered
templates: the value is empty or a real `YYYY-MM-DD` calendar date, not after ingest's
`PRIVACY_POLICY_VERSION` (a later cutoff would drop consents to the text in force), and it is in
`ingest.yaml` only (`api.yaml` with it fails). It does not check that the date is a published
version: take it from `web/content/legal/privacy-versions.json`.

**What users see.** An account whose consent is older than the cutoff (or withdrawn) keeps its
connection `connected`, but its pushes are dropped as `no_consent`: at the hook before any inbox row,
and by the consumer for rows already pending (`dropped`, `no_consent`). That lasts until the user
consents in the app (it asks at its next start). **What was dropped is lost:** the provider keeps no
history at our tier, and nothing redelivers it after the consent. After 36 hours such an account is
in the notice `connect no data` (**Connected but no data**). Before merging a PR that moves the
cutoff, list who it drops and tell them to open the app the same day:

```sql
SELECT c.provider, c.user_id, k.policy_version, c.last_data_at
  FROM connections c
  LEFT JOIN LATERAL (SELECT policy_version FROM consents
                      WHERE user_id = c.user_id AND kind = 'health_processing' AND revoked_at IS NULL
                      ORDER BY granted_at DESC LIMIT 1) k ON true
 WHERE c.status = 'connected' AND (k.policy_version IS NULL OR k.policy_version < '<new cutoff>')
 ORDER BY 3 NULLS FIRST;
```

The merge's deploy rolls ingest with the new value (**GCP → Deploy, roll back, rotate**); for a
minute an old instance may still apply the old cutoff.

**Watching it** (D258). On **RYFT · Connections** the logs panel's `connect push` lines carry a
`no_consent` count per request; the request's outcome stays `accepted`, so the `ryft_connect_pushes`
tile does not move (a cutoff that drops everyone looks like accepted pushes and no new data). The
consumer's line `connect inbox` has `outcome` `no_consent`. In compose, the same counts are
`ryft_connect_push_items_total{outcome="no_consent"}` and
`ryft_connect_inbox_processed_total{outcome="no_consent"}`. Read-only, after the merge:

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="ingest" AND jsonPayload.message="connect push" AND jsonPayload.no_consent:*' \
  "${L[@]}" --freshness=1d --limit=500 --format='value(timestamp,jsonPayload.provider,jsonPayload.kind,jsonPayload.no_consent)'
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="ingest" AND jsonPayload.message="connect inbox" AND jsonPayload.outcome="no_consent"' \
  "${L[@]}" --freshness=1d --limit=500 --format='value(timestamp,jsonPayload.provider,jsonPayload.kind)' | wc -l
```

Counts that do not fall within a day or two of the merge are accounts that have not opened the app:
the SQL above, with the cutoff in force, names them.

### Connected but no data (notice `connect no data`)

A connection `connected` over 36 hours ago that stored nothing for 36 hours
(`ryft_connect_stale_connections`). No history exists at the provider's tier we use: what was not
delivered is lost, so find out the same day.

1. **The dashboard RYFT · Connections, the hook's tile.** `rejected` and no `accepted`: the
   provider's verification no longer passes, for every user (a secret rotated at the provider, or
   the adapter): **Rotating a provider's secret** below. Nothing at all: the provider sends nothing
   (**A provider outage** below), or the edge refuses it (the tile "ingest: 429" and the logs panel's
   `hook_limit`; once the edge is built, priority 1900 on the overview's Cloud Armor tile).
   `accepted` as usual: it is this account (step 2).
2. **Which accounts, and their inbox:**

   ```sql
   SELECT provider, user_id, connected_at, last_data_at FROM connections
    WHERE status = 'connected' AND connected_at < now() - interval '36 hours'
      AND (last_data_at IS NULL OR last_data_at < now() - interval '36 hours') ORDER BY last_data_at NULLS FIRST;
   SELECT state, error, count(*), max(received_at) FROM provider_inbox
    WHERE user_id = '<user uuid>' AND provider = '<provider>' GROUP BY 1, 2;
   ```

   - `pending` rows piling up: the consumer (policy 5, **The inbox's dead letters**).
   - `failed`: **Failed inbox rows**.
   - `dropped` with `no_consent`: the account's consent is withdrawn or older than the consent cutoff,
     so its pushes are dropped (design §7.3, D259; **Moving the consent cutoff** above). The app asks
     for consent at its next start; the data in between is lost.
   - No row since `last_data_at`: the provider sends nothing for this account. Its items may also be
     dropped at the hook before any row: `unknown_user` (no live link: a relink or a revocation the
     account didn't see) or `no_consent`. The hook's lines count them, per request:

   ```bash
   gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="ingest" AND jsonPayload.message="connect push"' \
     "${L[@]}" --freshness=2d --limit=200 --format=json | jq -c '.[] | {timestamp} + (.jsonPayload | del(.message))'
   ```

3. **The account itself:** the app's Settings shows the connection. The user may have stopped wearing
   or syncing the device to the provider. Ask them to open the provider's app; if nothing comes for
   another day, to disconnect and connect again (that deletes what this connection brought, D257).

### A provider outage

Seen as: the hook's tile flat (no pushes), callbacks answering `status=error` (the line `connect
callback`, `reason` `exchange_failed`), refreshes failing transiently (backed off up to 24 hours;
the grant stays), deregistrations retrying (the notice `connect deregistration stuck` after 24
hours), then `connect no data` after 36 hours.

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND jsonPayload.message="connect callback"' \
  "${L[@]}" --freshness=1d --limit=500 --format='value(jsonPayload.provider,jsonPayload.status,jsonPayload.reason)' | sort | uniq -c
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="api" AND jsonPayload.message="tick: step failed" AND jsonPayload.step:"connect"' \
  "${L[@]}" --freshness=1d --limit=50 --format='value(timestamp,jsonPayload.step,jsonPayload.err)'
```

Nothing to do on RYFT's side: every step retries on its own (refresh and deregistration in api's
tick, the provider's own push retries, phase 2: confirm its policy). Check the provider's status page,
and tell testers that new data from it waits. Do **not** take the provider out of
`CONNECT_PROVIDERS` for an outage: the hook would answer `404` to the pushes that do come, and starts
and confirms `404` as well. To stop new connections only (the existing ones keep flowing), turn the
flag off for everyone (**Feature flags**, the kill switch, on `connect.garmin`); it never gates a
disconnect.

For a security emergency after a direct connector is approved, remove that provider from
`CONNECT_PROVIDERS` and use the existing **api** and **ingest** deployment path. Verify that active
revisions have the updated registry and answer `404` for the provider's signed route. The consumer
marks pending rows for an unserved provider `provider_off`, so record recovery decisions before
reenabling it. Rehearse this with synthetic deliveries before enabling the provider. Rotation uses
the direct connector's pinned secrets and provider-specific procedure below.

### The hook is busy or slow (`busy`, `timeout`)

Each ingest instance takes at most **2** pushes at once (`maxHookInflight` in
`backend/cmd/ingest/connect.go`). The rest of the instance's 4 requests (`containerConcurrency` in
`deploy/run/ingest.yaml`) stay free for `/v1/sync`. A third push gets `Retry-After: 5` before its body is read.
Garmin direct returns `429` and the generic hook returns `503`. The outcome is `busy` and the provider
retries. If the body misses the 10 s deadline (`hookReadTimeout`), the generic hook answers `408` (`timeout`). Garmin direct answers
`404` (`rejected`, reason `timeout`). Neither stores the incomplete delivery.
Check **RYFT · Connections** on the tile "Hook requests per hour". Only generic hook
`busy` responses can open policy 2 on ingest. For Garmin see [Verify Garmin direct](#verify-garmin-direct).

A few `busy` in a burst are normal: the provider retries. **A sustained `busy`** (every hour, or with
policy 2 open) means the provider pushes faster than 2 slots per instance drain. Cloud Run does not
add an instance for it, because the instance is not at its 4 yet. Before raising the cap, look at
these (read-only):

```bash
# 1. How long a push holds its slot (dur_ms): over a second or two is the database, not the cap
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="ingest" AND jsonPayload.message="http" AND jsonPayload.path:"/connect/"' \
  "${L[@]}" --freshness=1h --limit=500 --format='value(jsonPayload.status,jsonPayload.dur_ms)' | sort | uniq -c | sort -rn | head -20
# 2. The outcomes per hour, busy and timeout among them
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="ingest" AND jsonPayload.message="connect push"' \
  "${L[@]}" --freshness=6h --limit=2000 --format='value(jsonPayload.provider,jsonPayload.outcome)' | sort | uniq -c
```

3. On **RYFT · Overview**: ingest's instances (`maxScale` is 2), its p95 and its 5xx. Are the pushes
   coming at a sync peak, so that `/v1/sync` holds the other slots too?
4. Is it `accepted` or `duplicate` traffic? The `connect push` lines' item counts show whether the
   provider re-sends what it already sent (`duplicate`). That calls for a question to the provider,
   not more slots.

Slow pushes (step 1) point to the database: Supabase, and the inbox's pending rows (`SELECT state,
count(*) FROM provider_inbox GROUP BY 1`). Fix that first. The cap is a code constant, not config.
Raising it, or raising `containerConcurrency` with it, is a change to backend and `ingest.yaml` in one
PR. Every hook slot is taken from `/v1/sync`, which has the SyncSlow budget on the overview (10 s).

A sustained **`timeout`** on the generic hook means a sender trickles its body. From the real provider, that is its
network or bodies near `too_large`. From elsewhere, it is a slow sender holding slots, and the edge's
hook throttle (priority 1900) applies once the edge is built. Each one is answered `408`, nothing is
stored, and the provider sends it again (phase 2: check that its retry policy covers `408`).

### Provision Garmin credentials before activation (D456)

The owner added version 1 of `connect-garmin-client-secret` on 22 Dec 2026. After merge, the owner
plans only the new client id container and its `ryft-api` accessor. A full plan would destroy the
nutrition job. Stop unless the plan shows 2 to add, 0 to change and 0 to destroy.

```bash
terraform -chdir=infra/gcp plan \
  -target='google_secret_manager_secret.this["connect-garmin-client-id"]' \
  -target='google_secret_manager_secret_iam_binding.accessor["connect-garmin-client-id"]' \
  -out=connect-garmin-client-id.tfplan
```

After applying the reviewed plan, the owner runs `put connect-garmin-client-id` with the hidden
zsh prompt from GCP step 5 and clears the clipboard with `pbcopy < /dev/null`. Record only the
version number. Keep both values out of Terraform, git, logs, metric labels and PRs.

Only the activation PR pins all seven secrets in `deploy/run/api.yaml`. Pin
`CONNECT_GARMIN_CLIENT_ID` to the returned version and `CONNECT_GARMIN_CLIENT_SECRET` to version 1.
Pin the five endpoint variables to version 1 of their matching secrets from [Garmin direct](#garmin-direct).
Set the provider list and cap in the same PR and run `make cloudrun-check`. Confirm HTTP Basic
on the first connect. If form credentials are needed, set `CONNECT_GARMIN_TOKEN_AUTH` to `form`
in api only. While off, omit all seven pins and the authentication setting, keep `CONNECT_PROVIDERS`
empty and leave `CONNECT_GARMIN_USER_CAP=0`.

### Rotating a provider's secret

The client secret is api's (`CONNECT_GARMIN_CLIENT_SECRET`, secret `connect-garmin-client-secret`,
accessor `ryft-api` only), pinned by version in `deploy/run/api.yaml` from phase 2 on; it is used for
the exchange, refreshes and deregistrations. For the unsigned delivery path and networks see **Garmin direct** above.
**Phase 2, from the programme docs:** whether the provider keeps the old secret valid until you
revoke it (then the order below), and whether a wrong client secret is refused as an invalid grant
(then every refresh it touches would set `needs_reauth`: rotate in one go, and check step 4 at once).

1. The new value from the provider's developer console, then the version (the same `put` as GCP 5,
   hidden prompt, nothing on argv):

   ```bash
   put() { read -rs "?Value for $1: " V; echo; printf '%s' "$V" | gcloud secrets versions add "$1" --project=ryftlab-prod --data-file=-; unset V; }
   put connect-garmin-client-secret          # Created version [N+1]
   pbcopy < /dev/null
   ```

2. The pin, a PR (**GCP → Deploy, roll back, rotate → Another secret's pin**):

   ```bash
   git fetch origin && git switch -c chore/rotate-connect-garmin-client-secret origin/main
   git grep -n 'name: connect-garmin-client-secret,' -- deploy/run/   # api.yaml only; its key "N" to "N+1" by hand
   make cloudrun-check
   bash scripts/tests/check_cloudrun_test.sh
   git commit -am "deploy: connect-garmin-client-secret at version <N+1>"
   git push -u origin HEAD && gh pr create --fill -R timkrebs/ryft-platform
   ```

3. Its merge's deploy rolls api (or ingest) onto N+1. Then revoke the old secret at the provider.
4. Check the next tick for failures in `connect refresh` or `connect deregister` (the query in
   **A provider outage**). Connect your own test account and verify `connect callback` has `status` `ok`.
5. After a day, disable N: `gcloud secrets versions disable <N> --secret=connect-garmin-client-secret --project=ryftlab-prod`.

**Stop if** `git grep` shows a pin you didn't move, or `make cloudrun-check` fails. Never rotate
`data-key` for this: the tokens are sealed with it (D211).

### Failed inbox rows (notice `connect inbox failed`)

An inbox row is `failed` when its record does not parse (`error` `parse`: the adapter's bug), after 20
attempts (`attempts`), or after 7 days pending (`expired`). ingest's tick deletes failed rows 7 days
after they failed; until then the payload stays for a replay. The provider re-sending the record
replays it too (a changed payload goes back to `pending`).

```sql
SELECT provider, kind, error, count(*), min(processed_at), max(processed_at)
  FROM provider_inbox WHERE state = 'failed' GROUP BY 1, 2, 3 ORDER BY 4 DESC;
-- the shape of a parse failure, never the values: its top-level keys only
SELECT id, provider, kind, version, revision, (SELECT array_agg(k ORDER BY k) FROM jsonb_object_keys(payload) k) AS keys
  FROM provider_inbox WHERE state = 'failed' AND error = 'parse' ORDER BY id LIMIT 20;
```

- `parse`: fix the adapter (`internal/connect/<provider>`, a test with the shape), deploy, then step
  below.
- `attempts` or `expired`: the consumer failed for a while; the cause is in ingest's log (`handle event
  failed`, and **The inbox's dead letters**). Fix it, deploy, then the step below.

The consumer batches: one event stores its row with up to 24 more pending sleep and HRV rows of that
account (25 records, 1,500 rows) in one transaction, with one `ingested` event for all their days. The
line `connect inbox batch` (`records`) is such a batch. The later events of the rows it took find them
`processed` and do nothing. If the batch fails, the consumer applies the event's row alone (WARN
`connect inbox batch failed, applying the row alone`). The other rows stay `pending` for their own
events, so one bad record fails only its own row.

**After the fix is deployed**, put the rows back to `pending`. ingest's tick republishes pending rows
older than an hour (100 a tick), and the consumer applies them as any other (idempotent, D100):

```sql
UPDATE provider_inbox SET state = 'pending', attempts = 0, error = NULL, processed_at = NULL
 WHERE state = 'failed' AND error = '<parse|attempts|expired>' AND payload IS NOT NULL;   -- prints UPDATE <n>
```

A row that fails again is `failed` again. Rows of an account that has no live connection any more go
to `dropped` (`no_connection`). Within the hour after the update, `SELECT state, count(*) FROM
provider_inbox GROUP BY 1` shows them `processed`.

### The deregistration queue (notice `connect deregistration stuck`)

Every ended grant's tokens wait in `connection_deregistrations` until api's tick (`connect
deregister`, 20 rows a tick) has told the provider, with backoff up to 24 hours. After 30 days it gives
up (`given_up`): the step does that first, before it calls the provider. It deletes the tokens, and
the provider keeps pushing into the void (the hook drops it as `unknown_user`). A grant that a live connection of another account still holds is never deregistered,
only deleted (`skipped_live`, design §6.3).

```sql
SELECT provider, reason, last_error, count(*), min(created_at), max(attempts)
  FROM connection_deregistrations GROUP BY 1, 2, 3 ORDER BY 5;
```

- `last_error` the same for all, and the provider down: **A provider outage**; nothing to do.
- A client-credential error: **Rotating a provider's secret**.
- To try one now (once the cause is gone): `UPDATE connection_deregistrations SET next_attempt_at =
  now() WHERE id = <id>;`, then the next tick (15 minutes). The `tick: step failed` query above shows
  a failure.
- Rows near 30 days whose user asked RYFT to end the link: remove the app at the provider's own
  console if the programme offers one (phase 2), then let the row go.

### The inbox's dead letters (`dlq-ingest-hold`)

An `inbox.received` event that failed its 20 deliveries goes to `ryft-dlq-ingest` and waits in
`dlq-ingest-hold` for 14 days; policy 4 fires, and policy 5 before it. The letter names an inbox row
(`inbox_id`, `user_id`, `provider`, `kind`, `revision`, `request_id`), never its record.

```bash
scripts/dlq.sh --project ryftlab-prod list              # dlq-ingest-hold's letters among the others
scripts/dlq.sh --project ryftlab-prod show ingest 5     # in full, the event decoded
scripts/dlq.sh --project ryftlab-prod replay ingest 1   # after the fix is deployed: back to ryft-inbox-received
scripts/dlq.sh --project ryftlab-prod purge ingest      # asks first
```

A replay is safe: the consumer reads the row, and a row that is no longer `pending` answers `204`
without a change (D100). It is often not needed: ingest's tick republishes every `pending` row older
than an hour by itself, and the consumer marks a row `failed` (`attempts`) at its 20th try, so the
letters' rows are usually already `failed` or `processed` (**Failed inbox rows**). Purge once the rows
are dealt with. The rules for a replay are **GCP → Dead letters and the outbox**.

### Disconnecting a user by hand

The user disconnects in the app (`DELETE /v1/me/connections/{provider}`, design §6.4), and that is the
way. There is **no admin route** for it (design §4, §6.4). When the user cannot (no app, a support
request in writing), the SQL below does what `store.Disconnect` does, as the database owner.

**It deletes data, for good (D257, design §8):** the account's direct sleep and HRV rows from that
provider, its inbox rows, its direct source, its connection; the days are rescored without them. There
is no history at the provider to bring them back, and only a backup restore would (**Backups**). Run it
only on the user's own request, and note the request. Data from the same vendor that came through
Apple Health stays.

1. Look first (the connection, and an unconfirmed grant, which this SQL cannot queue: its tokens are
   sealed for the pending grant, and api's tick queues it within 15 minutes of its expiry):

   ```sql
   SELECT provider, status, connected_at, last_data_at FROM connections WHERE user_id = '<user uuid>';
   SELECT provider, confirmed_at, confirm_expires_at FROM connection_pending WHERE user_id = '<user uuid>';
   ```

2. The disconnect, one transaction (a `DO` block: any error rolls all of it back). Set the two values
   in its first lines:

   ```sql
   DO $$
   DECLARE
     u    uuid := '<user uuid>';
     p    text := '<provider>';          -- garmin
     tz   text;
     lo   timestamptz;
     hi   timestamptz;
     days text[];
     n    bigint;
   BEGIN
     PERFORM pg_advisory_xact_lock(7419005, hashtext(u::text));   -- lockApply: waits for ingest's consumer
     SELECT users.tz INTO tz FROM users WHERE id = u;
     IF tz IS NULL THEN RAISE EXCEPTION 'no account %', u; END IF;
     IF EXISTS (SELECT 1 FROM connection_pending WHERE user_id = u AND provider = p AND confirmed_at IS NULL) THEN
       RAISE EXCEPTION 'an unconfirmed grant is pending: run this again 25 minutes after its confirm_expires_at';
     END IF;
     -- the span of the direct data, before it goes
     SELECT min(t0), max(t1) INTO lo, hi FROM (
       SELECT min(start_at) t0, max(end_at) t1 FROM samples WHERE user_id = u AND origin = 'direct' AND vendor = p
       UNION ALL
       SELECT min(start_at), max(end_at) FROM sleep_segments WHERE user_id = u AND origin = 'direct' AND vendor = p) x;
     -- the tokens to the deregistration queue, still sealed (same AD); not for a revoked connection
     INSERT INTO connection_deregistrations (user_id, provider, provider_user_id, reason, access_enc, refresh_enc)
       SELECT c.user_id, c.provider, c.provider_user_id, 'disconnect', t.access_enc, t.refresh_enc
         FROM connections c JOIN connection_tokens t USING (user_id, provider)
        WHERE c.user_id = u AND c.provider = p AND c.status <> 'revoked';
     GET DIAGNOSTICS n = ROW_COUNT; RAISE NOTICE 'queued for deregistration: %', n;
     DELETE FROM connection_tokens  WHERE user_id = u AND provider = p;
     DELETE FROM connection_pending WHERE user_id = u AND provider = p;   -- confirmed rows only: no token
     DELETE FROM connections        WHERE user_id = u AND provider = p;
     GET DIAGNOSTICS n = ROW_COUNT; RAISE NOTICE 'connections: %', n;
     DELETE FROM provider_inbox     WHERE user_id = u AND provider = p;
     DELETE FROM samples        WHERE user_id = u AND origin = 'direct' AND vendor = p;
     GET DIAGNOSTICS n = ROW_COUNT; RAISE NOTICE 'samples: %', n;
     DELETE FROM sleep_segments WHERE user_id = u AND origin = 'direct' AND vendor = p;
     GET DIAGNOSTICS n = ROW_COUNT; RAISE NOTICE 'sleep segments: %', n;
     DELETE FROM user_sources   WHERE user_id = u AND origin = 'direct' AND name = 'ryft-direct-' || p;
     -- every local day of the span, one either side, at most 400 days back: queued and announced
     IF lo IS NOT NULL THEN
       SELECT array_agg(to_char(d, 'YYYY-MM-DD') ORDER BY d) INTO days
         FROM generate_series(greatest((lo AT TIME ZONE tz)::date - 1, (now() AT TIME ZONE tz)::date - 400),
                              (hi AT TIME ZONE tz)::date + 1, interval '1 day') d;
       INSERT INTO score_queue (user_id, day, queued_at, scored_at)
         SELECT u, d::date, now(), NULL FROM unnest(days) d
         ON CONFLICT (user_id, day) DO UPDATE SET queued_at = now(), scored_at = NULL;
       INSERT INTO outbox (publisher, user_id, routing_key, message_id, reason, payload)
         VALUES ('api', u, 'ingested', '', 'disconnect',
                 jsonb_build_object('user_id', u, 'days', to_jsonb(days), 'reason', 'disconnect', 'request_id', 'disconnect-by-hand'));
       RAISE NOTICE 'days queued: % (% to %)', cardinality(days), days[1], days[cardinality(days)];
     END IF;
   END $$;
   ```

3. What follows on its own: api's next tick (at most 15 minutes) sends the `ingested` event (its outbox
   sweep) and deregisters at the provider (`connect deregister`, under the live-grant rule); scoring
   rescores the days. Check after 30 minutes:

   ```sql
   SELECT count(*) FROM connection_deregistrations WHERE user_id = '<user uuid>' AND provider = '<provider>';   -- 0 once deregistered
   SELECT count(*) FROM outbox WHERE user_id = '<user uuid>' AND reason = 'disconnect' AND published_at IS NULL; -- 0
   SELECT count(*) FROM score_queue WHERE user_id = '<user uuid>' AND scored_at IS NULL;                       -- 0 once scored
   ```

**Mirrors design §6.4**, steps 1–8. Before phase 2's first real connection, compare it with
`store.Disconnect` (`backend/internal/store/connections.go`, `direct.go`) line by line and correct it
here if they differ; a one-off admin route would replace it if this is needed more than rarely.

## Feature flags

`GET /v1/config` serves the flags in table `feature_flags` (D69). Change them with the
admin routes and the api's `ADMIN_API_KEY`, with `adm` and `API` from **GCP → The beta gate: warn,
then on → 1** (locally: `ADMIN_API_KEY=dev-admin-key-change-me-0123456789abcdef`):

```bash
adm "$API/v1/admin/flags" | jq            # every flag
# On for two testers only (their user IDs: GET /v1/me → id):
adm -X PUT "$API/v1/admin/flags/today.redesign" \
  -d '{"enabled": true, "rollout_pct": 0, "allow_user_ids": ["<uuid>", "<uuid>"]}'
# 10 % of everyone, then everyone:
adm -X PUT "$API/v1/admin/flags/today.redesign" -d '{"enabled": true, "rollout_pct": 10}'
adm -X PUT "$API/v1/admin/flags/today.redesign" -d '{"enabled": true, "rollout_pct": 100}'
# Kill switch (off for everyone, testers included):
adm -X PUT "$API/v1/admin/flags/today.redesign" -d '{"enabled": false, "rollout_pct": 100}'
adm -X PUT "$API/v1/admin/flags/push.enabled" -d '{"enabled": false, "rollout_pct": 100}'
adm -X DELETE "$API/v1/admin/flags/some.old_flag"      # 204
```

`PUT` replaces the whole flag (`enabled` and `rollout_pct` required, a missing
allow-list is empty) and answers `201` for a new key, `200` otherwise; the api logs
every change (`msg="feature flag set"`). The app caches its answer for up to six hours,
so a change reaches everyone within that. Rotate the key: **GCP → Deploy, roll back, rotate →
Another secret's pin** (its example is `admin-api-key`).

`today.strain_target` (D433) controls `DailyScore.strain_target` on both day routes. Migration 0110
seeds it enabled at 0 % with an empty allow-list. A missing row or a disabled flag returns a null
target, so the app shows the fixed band. The coach keeps its own `today.recommendation` gate.

**Rolling back #374 (D433), every time.** An API from before #374 still lists every stored flag in
`GET /v1/config` but serves the target only under `today.recommendation`. Revert it while
`today.strain_target` is on for any account, and the config says `today.strain_target: true` while a
coach-off account's days carry `strain_target: null`. Who set the flag, and whether or how often the beta's
flags script ran, does not decide anything: the precondition is the flag's state **read back from the API**.
So, in this order (the same `API` and `adm`):
1. Optional: restore saved flag settings, the restore commands in a private `$restore` file from **The beta's
   flags** (#375, in this section). A file saved during a later run of the script holds the state an earlier
   run left, so it can turn `today.strain_target` back on. Step 2 follows **every** restore, whatever the file says.
2. Put `today.strain_target` at 0110's state, off for every account (0 %, an empty allow-list):
   `adm -X PUT "$API/v1/admin/flags/today.strain_target" -d '{"enabled":true,"rollout_pct":0,"allow_user_ids":[]}'`.
3. **Precondition:** read it back. This prints `true` only while the flag is off for every account (a missing
   row is off too); anything else, go back to step 2. Open no revert PR before it prints `true`.
   ```bash
   adm "$API/v1/admin/flags" | jq -e '[.[] | select(.key=="today.strain_target")]
     | all(.enabled == false or (.rollout_pct == 0 and ((.allow_user_ids // []) | length) == 0))'
   ```
4. Then revert the PR on `main` (a revert PR; `deploy.yml` rolls api).
5. Verify once the deploy is done. Run step 3 again first (the flag may have changed while the PR was open).
   Then, with an account that is not on `today.recommendation`'s allow-list: `GET /v1/config` shows
   `flags["today.strain_target"]` `false`, and `GET /v1/days/<a scored day>` shows `score.strain_target` `null`
   (the fixed band). Then with a coach tester on `today.recommendation`'s allow-list and a day that **qualifies
   for a target**: a non-null `score.recovery`, at least 7 nights of baseline (not `calibrating` with
   `calibrating_reason` `short_history` or `null`), and no status period other than normal covering it
   (`GET /v1/me/status` lists none for that day; `score.athlete_status` is `null`). That day has
   `score.strain_target` again. On a day such a period covers (a sick day, say), `null` is correct, not a
   failed rollback: pick another day.

While the reverted API runs, restoring any flags snapshot, by the script's `$restore` file or by hand, is
followed by steps 2 and 3 again.

Migration 0110 stays. Never edit or undo it: its row is harmless once the flag is back at 0 %.

`push.enabled` (D416) is also the server's push kill switch: `"enabled": false` stops every server APNs
send (the morning, session, PR and stale pushes, the coach guardrail, the silent refresh) for every
account, testers included. Once a flag edit commits, the next server send check uses it immediately,
including before an APNs resend. Requests that have already passed the check can finish. The rollout and
allow-list do **not** gate server sends (they gate the app's push prompt), so an enabled row at any
rollout keeps delivery on. To resume, PUT the row back with `"enabled": true` and its previous rollout and
allow-list (read it first with `GET /v1/admin/flags`). Deleting the row also permits server delivery.

**Pause health-data consent grants for a policy cutover (D432).** `consent.grants` pauses both consent
grants, `POST /v1/me/consent` and a `granted` `POST /v1/me/ai-consent` (the meal-photo purpose): each answers
`503` with `Retry-After: 60` and records nothing. Only an explicit `"enabled": false` row pauses; an absent
row, an enabled row and any rollout let grants through. Withdrawals (`DELETE /v1/me/consent`, a `declined`
AI choice) are never paused. `make smoke-prod` never writes consent, so the pause does not touch it (the local `make smoke` does,
against its own stack). The PUT takes a
database lock that every grant also takes, so **it returns only after every grant admitted before it has
committed**; a grant after it is refused. The reason for the pause: no tester may read the new text
(2026-12-17, PR #363) while a grant is recorded against the text in force (2026-12-08), or the other way
round, while `deploy.yml` replaces the services and the site. The shell is the one of **Feature flags**
(`adm`, `API=https://api.ryftlab.de`).

1. **Record the API revision deployed by #364.** Wait for the `deploy.yml` run for #364's merge commit to
   complete successfully (use step 4's commands with #364). Read the new `api` revision from the rollout
   summary of that run. Verify that it is the latest ready revision and serves 100 % of traffic:

   ```bash
   REV364=$(gcloud run services describe api --region=europe-west1 --project=ryftlab-prod --format=json |
     jq -er '.status | select((.traffic | length) == 1 and .traffic[0].percent == 100
       and .traffic[0].revisionName == .latestReadyRevisionName) | .traffic[0].revisionName | select(length > 0)')
   echo "$REV364"
   ```

   Proceed only if `REV364` matches the new revision in that run's summary. Write down `REV364` and the run ID
   together for step 7.
2. **Pause.** The PUT creates the flag on first use. Then confirm the row:

   ```bash
   adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'
   adm "$API/v1/admin/flags" | jq '.[] | select(.key == "consent.grants")'   # "enabled": false
   ```

3. **Smoke account consent, Forward, then merge #363, nothing else in between.** Run
   `scripts/sql/consent_smoke_account.sql` with `2026-12-17` (**The smoke account's consent → Forward**, in
   GCP → The smoke authentication), then merge #363 (the `premerge` block of its body names the step).
   Merge nothing else until step 4 is done: until the new revision serves, the old one refuses the smoke sync.
4. **Reopen only after the `deploy.yml` run of #363's merge commit has completed successfully.** Both jobs:
   `deploy` (the rollout **and** `make smoke-prod`: a failed smoke rolls the services back by itself, so the
   job is only past that window when it has finished green) and `site` (it needs only `ci` and `site-build`,
   so it can publish while `deploy` fails, and the other way round). Never while `make smoke-prod` is running.

   ```bash
   SHA=<the merge commit of #363, from gh pr view 363 --json mergeCommit --jq .mergeCommit.oid>
   gh run list --workflow deploy.yml --commit "$SHA" --json databaseId,status,conclusion,event
   gh run view <databaseId> --json status,conclusion,jobs \
     --jq '{status, conclusion, jobs: [.jobs[] | {name, status, conclusion}]}'
   ```

   Expect `status` `completed`, `conclusion` `success`, and the jobs `deploy` and `site` each `completed` /
   `success`. Do not reopen on anything else: a `site-off` job (the variable `SITE_DEPLOY` is not `on`) or a
   skipped `site` means the text is not published; a run superseded by a newer commit ("superseded by <sha>",
   in the job log only) can end green while it deployed nothing, so look at the run of the newer commit. A green
   run is necessary, not sufficient: step 5 is the gate.
5. **Verify what is live, before reopening.** The text, both services on every revision that has traffic,
   and the config the app reads:

   ```bash
   node web/scripts/check-hosting.mjs --base https://ryftlab.de --policy-only --policy-version 2026-12-17
   for s in api ingest; do
     for r in $(gcloud run services describe "$s" --region=europe-west1 --project=ryftlab-prod --format=json | jq -r '.status.traffic[] | select(.percent > 0) | .revisionName'); do
       echo "$s $r $(gcloud run revisions describe "$r" --region=europe-west1 --project=ryftlab-prod --format=json \
         | jq -r '[.spec.containers[].env[]? | select(.name == "PRIVACY_POLICY_VERSION") | .value] | join(",")')"
     done
   done                                                   # every line ends in 2026-12-17, none lists another revision
   as_smoke "$API/v1/config" | jq -r .privacy_policy_version   # 2026-12-17
   ```

   (`as_smoke` is the beta gate's step 3 shell.) `deploy/run/api.yaml` and `ingest.yaml` set
   `PRIVACY_POLICY_VERSION` from `config.env`, so a revision that still lists 2026-12-08 is an old one with
   traffic: stay paused.
6. **Reopen.**

   ```bash
   adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":true,"rollout_pct":100}'
   adm "$API/v1/admin/flags" | jq '.[] | select(.key == "consent.grants")'   # "enabled": true
   ```

   The smoke account's consent now matches what the services serve (2026-12-17), so the next deploy's
   preflight passes.
7. **Before a rollback to 2026-12-08, pause again** (step 2). The API target must be the recorded `REV364`
   or a revision whose image was built from a commit containing #364's merge commit, which introduced both
   pause checks. For another candidate, set `REV` to its revision name. Match its pinned API image digest
   to the tags in Artifact Registry, as `deploy.yml` does:

   ```bash
   repo=europe-west1-docker.pkg.dev/ryftlab-prod/ryft/api
   digest=$(gcloud run revisions describe "$REV" --region=europe-west1 --project=ryftlab-prod --format=json |
     jq -er --arg repo "$repo" '.spec.containers[0].image | select(startswith($repo + "@"))
       | ltrimstr($repo + "@") | select(test("^sha256:[0-9a-f]{64}$"))')
   gcloud artifacts docker tags list "$repo" --project=ryftlab-prod --format=json |
     jq -r --arg d "$digest" '.[] | select($d != "" and
       ([.version, .digest] | any(strings | sub("^.*[/@]"; "") == $d))) |
       (.tag // .name) | split("/")[-1] | select(test("^[0-9a-f]{7}(-[0-9]+-[0-9]+)?$"))'
   ```

   Take a tag printed for that digest (`<sha7>` or `<sha7>-<run>-<attempt>`) and set `tag` to its full value.
   From a checkout with the full main history, require the following chain to succeed:

   ```bash
   git fetch origin main &&
     merge364=$(gh pr view 364 --json mergeCommit --jq .mergeCommit.oid) &&
     sha7=${tag%%-*} &&
     [[ "$sha7" =~ ^[0-9a-f]{7}$ ]] &&
     built=$(git rev-parse --verify "${sha7}^{commit}") &&
     [[ "$built" == "$sha7"* ]] &&
     git merge-base --is-ancestor "$built" origin/main &&
     git merge-base --is-ancestor "$merge364" "$built"
   ```

   If neither `REV364` nor a proven revision is available, keep grants paused and fix forward. Otherwise
   roll traffic back to the verified target with `gcloud run services update-traffic`, then run the smoke
   account's consent **Back** with `2026-12-08`. The site still serves 2026-12-17 (**Withdrawing a version**
   above). Keep grants paused through the fix forward. Run smoke consent **Forward** with `2026-12-17`
   before merging the fix, then follow steps 4 to 6 so grants reopen only once 2026-12-17 serves everywhere.
8. **Recovery after publication: a failed rollout.** Stay paused (step 2 stays in force). The state decides:
   - `deploy` failed and rolled the services back to 2026-12-08, while `site` may already show 2026-12-17
     (it does not wait for `deploy`). The smoke account's consent stays 2026-12-17 (Forward): it matches the
     commit the fix will deploy, and the old revision's smoke refusals only block other deploys.
   - `site` failed (or `SITE_DEPLOY` is off) while the services serve 2026-12-17: the new text is not live.
     The smoke account's consent matches the services, 2026-12-17.

   In both, **fix forward**: merge the fix (or re-run the failed job); its `deploy.yml` run preflights against
   the commit's `config.env`, which asks for 2026-12-17, matching the smoke consent as it stands; then steps
   4 to 6. There is no retreat by revert: the versions list is append-only and the site serves the newest
   page (**Withdrawing a version** above). If the 2026-12-17 text itself must go, that is a new version from
   the head architect; grants stay paused until it is live and steps 4 to 6 pass for it.
9. **Recovery before publication: abort with #363 not merged.** Grants stay paused. If the smoke consent
   was already moved Forward, run it **Back** with `2026-12-08`; verify with step 5, with 2026-12-08, that
   the site (`check-hosting.mjs --policy-version 2026-12-08`) and `api` / `ingest` serve it and the config
   says it; then reopen (step 6). Without the Forward run, nothing but the pause needs undoing.

`analytics.enabled` (D231) ships dark as `train.import` did: the app sends product analytics only while
it is on, `GET /v1/config` → `analytics` is set (GCP → **PostHog's project key**) and the user opted
in. Testers first, by the allow-list; `{"enabled": false, "rollout_pct": 100}` is the kill switch.
Nothing on the server checks the flag, so it takes effect at the app's next config.

**`app.structure_v2`: the app's new structure (app #155, D314).** Ships dark (migration 0072: enabled, 0 %, an
empty allow-list). Nothing on the server checks it; the app shows the new tabs, Profile behind the avatar and Quick
log only while it is on. Testers first, by the allow-list (`PUT` replaces the whole flag, so send the IDs already on
it too); `{"enabled": false, "rollout_pct": 100}` is the kill switch, effective at the app's next config (within six
hours). Rollback needs no data step.

```bash
adm "$API/v1/admin/flags" | jq '.[] | select(.key=="app.structure_v2")'     # who is on it now
adm -X PUT "$API/v1/admin/flags/app.structure_v2" \
  -d '{"enabled": true, "rollout_pct": 0, "allow_user_ids": ["<uuid>"]}'
```

**`hydration.enabled` (D390–D395).** Migration 0104 seeds it enabled at 0 % with an empty allow-list.
After #338 publishes the privacy text that names hydration logs, use the flag route to allow-list testers.
Reads and writes that depend on the flag return `404` while it is off. Erasure and the account export keep
their own access rules.

```bash
adm -X PUT "$API/v1/admin/flags/hydration.enabled" \
  -d '{"enabled": true, "rollout_pct": 0, "allow_user_ids": ["<uuid>"]}'
```

**`recovery.checkin`: the morning check-in and the session RPE (D291–D295, D298, D299).** The flag ships dark
(migration 0066: enabled, 0 %, an empty allow-list) and stays so until a published privacy version names the
check-in; no percentage rollout, neither for the beta at large nor for the Nutrition pilot, without a new decision.
Then **one tester** first, by the allow-list (the user ID: `GET /v1/me` → `id`; `PUT` replaces the whole flag, so
send the IDs already on it too):

```bash
adm "$API/v1/admin/flags" | jq '.[] | select(.key=="recovery.checkin")'     # who is on it now
adm -X PUT "$API/v1/admin/flags/recovery.checkin" \
  -d '{"enabled": true, "rollout_pct": 0, "allow_user_ids": ["<uuid>"]}'
```

While it is off for an account the check-in and rating writes and `GET /v1/recovery/status` answer `404` without a
`code`, the briefing's `recovery` is `null`, and **stored check-ins and ratings count nowhere**: readiness is the
HRV path's (or `UNKNOWN`), the coaching load has no rated workouts, and yesterday's N2R uses the expected bedtime.
Nothing is deleted, and the reads of stored check-ins and both `DELETE`s keep working. That is the kill switch:
`{"enabled": false, "rollout_pct": 100}` (the app then hides the check-in at its next config, within six hours).
Rollback needs no data step. `ryft_recovery_writes_total{op}` counts the writes; no log line holds a rating, a time
or a score (`TestRecoveryCheckinScoresAndIsIdempotent`).

**`analytics.enabled`, stop if**, before the first account goes on its allow-list, the privacy policy in force (the
version `GET /v1/config` → `privacy_policy_version` names, published at `https://ryftlab.de/privacy`)
doesn't name PostHog (EU Cloud) as a processor, with the purpose and the opt-in, or PostHog's project
doesn't have **Discard client IP data** on. Testers are real people: their events would reach a
processor the published text doesn't name. A quick look: `curl -s https://ryftlab.de/privacy | grep -c PostHog`
must not print `0`.

### The beta's flags (RFT-220, D433)

Run the owner script from the repository root after #374 is deployed. In the shell with the
`adm` helper from **GCP → The beta gate: warn, then on → 1**, load the API's pinned admin key.
Preview the plan before applying it.

```bash
export API=https://api.ryftlab.de
V=$(sed -n 's/.*name: admin-api-key, key: "\([0-9]*\)".*/\1/p' deploy/run/api.yaml)
ADMIN_API_KEY=$(gcloud secrets versions access "$V" --secret=admin-api-key --project=ryftlab-prod) && export ADMIN_API_KEY
python3 -I scripts/beta_flags.py
python3 -I scripts/beta_flags.py --apply
```

The preview makes only GET requests. It shows every scoped key, including missing rows, and
lists other keys with their current state. The summary counts the 30 scoped keys. A preview includes lines like these.

```text
today.strain_target: absent -> enabled=true rollout=100% allow=0  # on for beta
nutrition.enabled: enabled=true rollout=0% allow=3 -> enabled=true rollout=0% allow=0  # off for every account
  removes from the allow-list: 3 accounts
activities.manual: absent -> absent  # pilot: absent, unchanged
```

No account ID is printed, on stdout or stderr (D483): the removal lines give counts, and a server
reason that names an account shows `[redacted]`.

`connect.garmin` is the owner's account only (D457, `scripts/garmin_flag.py`): the script holds its
rollout at 0 % and keeps its enabled state and allow-list (`# allow-list only (D457)`).

`nutrition.enabled` goes to 0 % with an empty allow-list for every account, including the owner's.
While this rollout is empty, the relay webhook answers 200 and queues nothing, including inline
measurements. A rollout read failure returns 503. During an active rollout the worker checks the
account after each claim and drops excluded jobs before fetching. The import transaction checks again
after a fetch. If the account was removed in the meantime, only the scrubbed lease is committed.

Pass `--policy-in-force YYYY-MM-DD` on both preview and apply when the owner confirms that policy
is in force. To release `recovery.checkin`, the confirmed policy version must be 2026-12-17 or later.
The script reads that version's effective date from the English privacy page in the same checkout and
requires exactly one `status: published` entry in its front matter. The effective date must arrive on the local
calendar before release. An unpublished page or unreadable front matter holds check-in while the other flags
proceed. Omitting the argument holds check-in and checks the effective date of privacy 2026-12-17.
If `GET /v1/config` is readable, its `privacy_policy_version` must match the supplied version.
The endpoint requires a user token. On 401 or 403 the script reports that it skipped the deployed
policy check, so the owner's confirmation and the effective date determine whether check-in can be released.
Other config errors and invalid deployed versions abort before writes.
Add `--push` after the owner's device test of the five morning cases. `app.design_ryft` is
retired (D439): the script puts it off for every account and no longer takes `--design-ryft`, so a
stale command fails with a usage error before any request. The switch for the new design is
`--design-direction` (**The Direction cutover** below).

Every write is conditional (D483). A PUT of an existing row sends `If-Match` with the row's
`updated_at` from the script's own GET; a PUT that creates an absent row sends `If-None-Match: *`.
A 412 (`flag_changed`: someone changed the row after the script read it) prints
`<key>: changed by someone else` and stops the run: no further write. Preview again and read the row.

Apply prints the path of a private restore file (mode 0600, in `TMPDIR` when set) before its first
PUT. Each `pending <key>: PUT If-Match "<updated_at>"` (or `If-None-Match *`) entry is flushed to disk
before the request and already carries the restore command with the old row, its `If-Match` left as
`<updated_at of the row, if it shows this write>`: after a crash, read the row, and only if it shows
the planned write put its `updated_at` there. A successful PUT records `applied <key>` and then
`restore <key>: <command>` with the version filled in: the command undoes this write only while the
row still has the `updated_at` the write returned:

```text
restore sleep.planner: adm -X PUT "$API/v1/admin/flags/sleep.planner" -H 'If-Match: "<updated_at our write returned>"' -d '<the old row>'
restore today.strain_target: adm -X DELETE "$API/v1/admin/flags/today.strain_target" -H 'If-Match: "<updated_at our write returned>"'
```

A row the script created is restored with the conditional DELETE. If the row changed again since, the
restore answers 412 and changes nothing: read the row and decide. There is no unconditional snapshot.
A 4xx other than 408, 409, 412 or 429 records `refused <key>: <status>`; a 412 records
`refused <key>: 412 changed by someone else`. Other HTTP failures, including 5xx, 408, 409 and 429, record
`uncertain <key>: <status>`. A timeout or lost connection records `uncertain <key>: connection error`.
A failed PUT stops subsequent writes. Keep the file and console output private.
The file can contain original allow-lists of the other keys (account IDs); the console never does. A
pilot restore preserves effective access with a zero percentage. A disabled row or an old list with
multiple entries restores as disabled with an empty list. For a single active entry the file uses
`<pilot account from BETA_PILOT_ACCOUNT_FILE>`. Verify the intended account before substituting the id.
At the end the script
prints `Once the run is checked, delete the private restore file: rm <path>`; do so once the readback
and the app look right.

An N2R recompute holds the `nutrition.enabled` row `FOR SHARE` for up to two minutes per account. If the admin PUT times out waiting for that lock, the script records `uncertain` and readback reports a mismatch while the old value is visible. The PUT may still commit. Rerun the dry run to see the final state.

After the last PUT, including a partial apply, the script reads back every non-held scoped key.
It checks presence, enabled state, percentage and full allow-list membership. A mismatch prints
the key and the expected and observed states. An uncertain write is decided by that readback: the
planned row means the write is ours (`<key>: uncertain, readback shows the planned value: applied`,
`applied <key>: by readback` and a `restore` entry with the readback's `updated_at`, counted as changed);
the old row means not applied (`<key>: uncertain, readback shows the old value`); any other row is
someone else's change (`<key>: changed by someone else`, no restore entry, counted as uncertain).
After readback, both the console and the restore file list every key to restore on one line, for
example `restore: run the restore entries for: a, b`: exactly the script's own writes. When the list
is empty, the guidance line is omitted.
Exit 0 means the eligible plan was verified. A failed write, failed readback, mismatch or a pilot
block (below) exits 1.

To roll back, run the `restore` commands for the listed keys using the same `API` and `adm` helper.
If readback failed or a run was interrupted, check live state against the private restore file
before restoring an uncertain or unfinished write. Run `unset ADMIN_API_KEY` when finished.

#### The pilot keys (D483)

`nutrition.diary_enabled`, `hydration.enabled`, `activities.manual` and `activities.recording` are
the pilot: on for one test account at most, never a rollout. The script plans them apart from the beta
scope and writes nothing to a row in a valid state:

- absent: stays absent (off);
- `enabled=false`: stays off, whatever its percentage or list;
- `enabled=true`, 0 %, an empty list: on for nobody (a lock), stays;
- `enabled=true`, 0 %, exactly the pilot account: stays.

Anything else blocks the whole run before the first write of any key, the other flags included: a
percentage above 0, more than one account, an account that is not the pilot account, or any listed
account while the pilot account is not configured or not verified. The line shows only the key, the
counts and the reason, the summary counts it as blocked, and the run exits 1:

```text
hydration.enabled: enabled=true rollout=0% allow=2 -> enabled=true rollout=0% allow=2  # blocked: lists 2 accounts (at most the pilot account)
pilot: blocked (1 key outside the pilot rules): correct the row, or empty its list with --pilot-stop KEY
beta_flags: apply refused before the first write
```

The pilot account comes only from a file on the operator's machine, named by
`BETA_PILOT_ACCOUNT_FILE`. It holds the account's UUID and nothing else; the script never prints it.
The file must be a regular file (not a symlink, no second hard link, at most 64 bytes) owned by you,
mode 0600 (no group or other bits), and outside any repository. Otherwise the script refuses to run
before any request
(`beta_flags: BETA_PILOT_ACCOUNT_FILE refused: <reason>`); fix the file or unset the variable.
An unset variable or a missing file means no pilot account (`pilot account: not configured`).

```bash
install -m 600 /dev/null ~/.config/ryft/pilot-account   # then put the test account's UUID in it
export BETA_PILOT_ACCOUNT_FILE=~/.config/ryft/pilot-account
python3 -I scripts/beta_flags.py --pilot-assign          # preview: GETs only
```

With the file set, the script reads `GET /v1/admin/users/{id}` (the admin key) before planning: the
account must exist (a deleted account answers 404), the answer must be about that account, and its
`blocked` must be false (D469) (`pilot account: verified`). A blocked account, or an answer without
`blocked` (an api older than D483), is `pilot account: not verified (…)`, and no row is widened to it.

`--pilot-assign` sets every existing pilot row that is valid but not yet on the account to
`enabled=true`, 0 %, exactly the pilot account. It creates no row: an absent key stays absent.
With the account unverified it is refused and nothing is written. A second run writes nothing.

```bash
python3 -I scripts/beta_flags.py --apply --pilot-assign
```

`--pilot-stop KEY` (repeatable, or `--pilot-stop all`) is the targeted switch-off, a stop-only run:
it empties the named keys' lists and sets their percentage to 0, keeping their enabled state, each
PUT with `If-Match`. It plans and writes no other key, does not read the account file (absent, or
even refused, it does not matter), makes no account or config check, and is not stopped by a block
on another key (`pilot account: not read (stop-only run: …)`). It never adds an account; it cannot
be combined with `--pilot-assign`. The beta's other flags wait for a normal run.

```bash
python3 -I scripts/beta_flags.py --pilot-stop hydration.enabled             # preview
python3 -I scripts/beta_flags.py --apply --pilot-stop hydration.enabled
```

A run without `--pilot-assign` never puts the account back on an emptied list: a stop, a lock or an
account deletion stays. Undo an assign or a stop with the row's `restore` entry from the private file.

#### The Direction cutover (G2, D439)

`app.design_direction` (migration 0115) is the app's switch for RYFT · Direction and its kill
switch. It ships dark: enabled, 0 %, an empty allow-list. The owner flips it on for everyone on
2026-12-21 (gate G2). Without `--design-direction` the script holds the row and leaves it as it is,
absent or with whatever allow-list the owner put on it.

Preview first. It must show `app.design_direction: … -> enabled=true rollout=100% … # on for beta`
and no other write except, once, `app.design_ryft` going off. Any other write means a row
drifted: stop and read it.

```bash
python3 -I scripts/beta_flags.py --design-direction
```

The flip on. Add `--push` or `--policy-in-force` only if those are already released; otherwise
those rows stay held and unchanged.

```bash
python3 -I scripts/beta_flags.py --apply --design-direction
```

The apply plans again from the live rows, so a row changed between the preview and the apply is
written without being shown. If the preview shows any write you don't want, or you want to change
this one key only, flip it on with one PUT instead. It keeps no allow-list, and at 100 % none is needed:

```bash
adm -X PUT "$API/v1/admin/flags/app.design_direction" -d '{"enabled":true,"rollout_pct":100,"allow_user_ids":[]}'
```

The script takes no abbreviated options (D439): `--design` fails with a usage error before any request.

The flip back, one key only. It touches no other flag, and it survives later runs of the script
without `--design-direction` (held means unchanged). A later `--apply --design-direction` turns it on
again.

```bash
adm -X PUT "$API/v1/admin/flags/app.design_direction" -d '{"enabled":false,"rollout_pct":0,"allow_user_ids":[]}'
```

When it reaches the phones: the api reads `feature_flags` on every `GET /v1/config` (no server
cache; responses carry `Cache-Control: no-store`). The app loads config at launch and again after
`ttl_sec` (21600 s, 6 h), so a flip reaches each phone at its next start, at the latest 6 h into a
running session. Turning it off deletes nothing.

Check:

```bash
adm "$API/v1/admin/flags" | jq '.[] | select(.key=="app.design_direction")'
```

## Push (APNs)

notify sends with token-based APNs (D73). Until the key exists it runs and counts
`ryft_push_notifications_total{result="unconfigured"}`; tokens and preferences are
stored meanwhile. Once the Apple Developer Program membership is active:

1. Apple Developer → Certificates, IDs & Profiles → Keys → **+**, enable **Apple Push
   Notifications service (APNs)**, environment **Sandbox & Production**, **Team Scoped**, download
   `AuthKey_<key id>.p8` (once). The App ID `dev.timkrebs.ryft` needs the Push Notifications
   capability (the app side adds it in Xcode). **Check before you use it:** the key's page in Keys must
   list **Apple Push Notifications service (APNs)** with its environment. A key that lists only Sign in
   with Apple signs tokens APNs refuses (`403 InvalidProviderToken` in both environments): that was
   `3GY48KHYHL` until 18 Dec. APNs has its own key, `SJSACK4436`; Sign in with Apple keeps `3GY48KHYHL`.
2. The .p8 into the secret `apns-key-p8` (**GCP → 5**) and the key's id as `APNS_KEY_ID` in
   `deploy/run/config.env` (**GCP → 7a**); `APNS_TEAM_ID` and `APNS_TOPIC` are in
   `deploy/run/notify.yaml`. A new key's version is a pin move (**GCP → Deploy, roll back, rotate →
   Another secret's pin**). After the deploy notify's log says `apns configured` with the new `key_id`.
3. After the deploy, read the auth probe (**Reading the auth probe** below): both environments must say
   `status` `400`, `reason` `BadDeviceToken`, `result` `ok` after notify's new revision starts (at the latest by its next tick). A
   `refused` means the key, its id or the pinned version is wrong: move the pin back as in **Another
   secret's pin** and check the key's page again.
4. Check end to end: register a debug build (`env: sandbox`), then notify's lines after the next morning sync:

   ```bash
   gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="notify" AND jsonPayload.message:"apns"' \
     --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=20 \
     --format='value(timestamp,severity,jsonPayload.message,jsonPayload.err)'
   ```

Revoking the key in Apple Developer makes APNs answer `403`; policy 7 (**RYFT · Notify failing**, D441) alerts
on three 403s in 30 minutes.

**Reading the auth probe.** Without a device, notify proves the key per environment. Once at start (in the
background, so a slow Apple never delays startup) and then at most once an hour per instance (the `apns auth` tick),
it sends one silent push to each of `sandbox` and `production`, addressed to a token that no device has (64 hex zeros,
never read from the database). APNs checks the provider token before the device token, so the answer says whether
the key, its id and the team are accepted. One line per environment, message `apns auth`, keys `env`, `status`
(`0`: no answer) and `reason` (APNs' reason, absent without an answer or on a `200`), and `result`:

- `ok` (info): `400 BadDeviceToken`. APNs accepted the provider token. This is the healthy answer.
- `refused` (error): any `403` (`InvalidProviderToken`, `ExpiredProviderToken`, `MissingProviderToken`,
  `BadEnvironmentKeyInToken`, `UnrelatedKeyIdInToken`, `Forbidden`) or a `400 TopicDisallowed` or `BadTopic`: the
  key, its id or the team is wrong, or the key may not serve `dev.timkrebs.ryft`. A refusal also writes one
  `apns refused` line (`category` `auth_probe`, with `env`, no device), which counts once in
  `ryft_apns_refusals{status="403"}`. The gate is per process and notify scales to zero, so every start (a deploy,
  a cold start, a restart) probes again: a refused probe counts once per environment per start and per hour, and a
  broken key can page policy 7 after a few starts (two starts 20 minutes apart with both environments refused are
  four lines). That is intended: with a refused key no push can go out.
- `unknown` (warning): no answer, `429`, `5xx` or anything else. It proves nothing, and when both environments are
  unknown the hour is not used up: the next tick probes again.

The probe is not a push: it reaches no device, adds nothing to `ryft_push_notifications_total` or
`ryft_apns_responses_total`, and reads nothing from the database.

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="notify" AND jsonPayload.message="apns auth"' \
  --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=10 \
  --format='value(timestamp,jsonPayload.env,jsonPayload.status,jsonPayload.reason,jsonPayload.result)'
```

A device token APNs reports gone is deleted (`ryft_push_tokens_pruned_total`), unless the app
registered it again after the `410`'s timestamp (D327). Before each send notify reads the binding
again: `push binding changed` (info) is an install another account signed in on since the event
was read, skipped; `check push binding` (warning) is a read that failed, that device is not sent to
and an alert no device took is retried. The api logs `push registration superseded` (info) for a
registration a signed-out account sent before the next account signed in on that install. If you held
`push.enabled` off (`"enabled": false`) during setup, no server push is sent; enable it once sending works
(D416).
A morning alert no device took stays in `notifications_sent` with `devices = -1` (undelivered): the next
morning check (every tick, 10:00–21:00 local) or the day's next scored event takes it over and sends it once,
the scored text if the night arrived meanwhile (D435 → Hardening). `release claim` (warning, `category` and the
error's `class` or `sqlstate` only, no account or day) is a give-back that failed; notify tries it again on the next
tick. Several in a row mean the database is failing, not APNs.

## Apex site and apple-app-site-association

`https://ryftlab.de` is the static export of **`web/`** in this repository on Firebase Hosting
(project `ryftlab-site`, C1, D233). The pages, the legal texts (`web/content/legal/`), the Hosting
config and the AASA live there; its rules are `web/CLAUDE.md`. `www.ryftlab.de` is the Framer
marketing site (D463, **www on Framer** below); until its apply it redirects to the apex. `deploy.yml`'s
`site` job ships the apex and checks it live (**GCP → Deploy, roll back, rotate → The site**, with its
rollback); Cloud Monitoring's uptime checks watch it (D236). No check reads `www`.

- **`/.well-known/apple-app-site-association`:** `webcredentials` for password AutoFill
  with email accounts, and `applinks` for the paths the app's `AppRoute` parses
  (`../app/docs/API_REQUESTS.md`): `/day/*`, `/sleep/*`, `/insights/*`,
  `/train/sessions/*`, `/train/session/*`, `/train/exercises/*`, `/train/plan/*`,
  `/train/history`, `/invite/*` (since 2026-10-21), `/auth/*`. The app's entitlements
  list `webcredentials:ryftlab.de` and `applinks:ryftlab.de`.
- **Those paths in a browser** (a phone without the app) get an "Open in RYFT" page.
- **The legal pages**, English only (web D18), at `/privacy`, `/terms`, `/support`,
  `/impressum`, each version of the privacy policy also at `/privacy/<version>`. The German
  pages are gone; `/de/…` (still linked by older app builds) answers 301 to the English path.
  `/privacy` is `PRIVACY_POLICY_URL`, its version `PRIVACY_POLICY_VERSION` (OPERATIONS →
  Beta).
**Verify a web release:** the `site` job's live check (`web/scripts/check-hosting.mjs`) runs on
every `deploy.yml` run; by hand, **GCP → 10g**, the same assertions plus Apple's CDN. When an
uptime check of the site fails: **GCP → When an alert fires**.

### www on Framer (D463)

`https://www.ryftlab.de` is the marketing site in Framer: one CNAME, `www.ryftlab.de.` →
`sites.framer.app.`, committed in `infra/gcp/site.auto.tfvars`. The apex stays here: the association
file, `/invite/<code>`, the URLs in pushes, the legal pages and the deploy gate all name `ryftlab.de`.
Every check of a deploy reads the apex only, so it passes before and after the apply. In order:

1. **Merge** the PR (D463). `deploy.yml` changes nothing live: the services roll as usual, and the `site`
   job deploys `web/` only if it changed (it didn't) and runs its live check on the apex.
2. **The one record.** Never a full plan of `ryft-gcp` (it destroys the nutrition job). Expect **0 to
   add, 1 to change, 0 to destroy**: `google_dns_record_set.site_www_cname[0]` updated in place (`~`),
   `rrdatas` `ryftlab-site.web.app.` → `sites.framer.app.`, name `www.ryftlab.de.`, TTL 300. **Stop if**
   anything else is listed, anything is added or destroyed, or the name or target differ. If the
   provider shows a replacement (`-/+`) instead, the counts read 1 to add, 0 to change, 1 to destroy and
   `www` has no record for a moment: stop and ask before you apply it. If `loops_domain_verification`
   isn't set in the workspace yet, the plan fails (D460).

   ```bash
   terraform -chdir=infra/gcp plan -target='google_dns_record_set.site_www_cname[0]' -out=www.tfplan
   terraform -chdir=infra/gcp apply www.tfplan
   rm infra/gcp/www.tfplan
   ```
3. **Firebase.** Console → project `ryftlab-site` → Hosting → site `ryftlab-site` → the domain
   `www.ryftlab.de` → Remove. Leave `ryftlab.de` (and `legal.ryftlab.de`) as they are.
4. **Framer.** Site settings → Domains → `www.ryftlab.de` → **Check again** *(the menu path unchecked;
   the button is the one Framer showed the owner)*. Wait until Framer shows the
   domain connected and its certificate issued (minutes to hours; CAA allows `sectigo.com`, D461).
   Until then `https://www.ryftlab.de` may show a certificate error. **Stop if** it is still pending
   after 24 hours.
5. **Check it.**

   ```bash
   dig +short CNAME www.ryftlab.de @"$(terraform -chdir=infra/gcp output -json name_servers | jq -r '.[0]')"   # sites.framer.app.
   curl -sS -o /dev/null -w '%{http_code} %{ssl_verify_result}\n' https://www.ryftlab.de/                      # 200 0 (0: the certificate verified)
   curl -sI https://www.ryftlab.de/ | grep -i '^server'                                                       # Framer
   curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' https://ryftlab.de/privacy                        # 200, no redirect
   curl -sI https://ryftlab.de/.well-known/apple-app-site-association | grep -i '^content-type'               # application/json, 200
   curl -sS -o /dev/null -w '%{http_code}\n' https://ryftlab.de/invite/x                                       # 200 ("Open in RYFT")
   node web/scripts/check-hosting.mjs --base https://ryftlab.de \
     --policy-version "$(sed -n 's/^PRIVACY_POLICY_VERSION=//p' deploy/run/config.env)"                        # every line ok
   ```

   The `server` header is how Framer answers today *(unchecked)*: if it differs, open the page in a
   browser instead.

**Rollback.** Revert the apex marketing redirects first and verify that `https://ryftlab.de/`
serves HTML. Redirecting www back to the apex while the apex redirects to www creates a loop.
Allow for cached permanent redirects. Then revert the DNS PR and merge the revert, run the same targeted plan and apply (back to
`ryftlab-site.web.app.`, 0 to add, 1 to change, 0 to destroy), then add `www.ryftlab.de` in the Firebase
console again with "Redirect to an existing website" → `ryftlab.de` (10c) and wait for its certificate.
The revert brings `--www` back into the live check, so the revert's `site` job is red until that redirect
answers; then `gh workflow run deploy.yml --ref main`. The services are not held by it. (A PR that only
sets `site_www_cname` back keeps the check on the apex and avoids the red run.)

**Before the apply** (D463, the owner's): the privacy policy in force says the site reaches only
Firebase Hosting and loads nothing from third parties; a version that names Framer goes first. **If the
Framer project ever drops the domain**, point the record back or remove it at once (a CNAME no project
claims can be claimed by another).

The apex issues 301s to the same paths on `https://www.ryftlab.de` for the home, about, beta,
FAQ and science pages in both languages (D463). Keep the apex on Firebase for every other route.
The live check compares each Location without following it. The separate `legal.ryftlab.de`
record is unchanged.

### The legal host (D462, superseded by D463)

**Superseded.** The apex stays here (D463), so the legal pages keep their apex addresses and the switch
(#472) was closed unmerged. The record below is applied or not; the second PR of D463 removes it. Kept for
that PR's rollback.

The legal pages get their own host, `https://legal.ryftlab.de`, on the same Hosting site
`ryftlab-site`, before the apex and www move to Framer. The host serves the same export as the apex
(one site answers every attached domain alike), so nothing on the apex changes. In order, after the
PR with `site_legal_cname` (D462) is merged:

1. **No workspace variable.** The value is committed: `site_legal_cname = "ryftlab-site.web.app"` in
   `infra/gcp/site.auto.tfvars`, like every site record (never a workspace variable).
2. **The one record.** Never a full plan of `ryft-gcp` (it destroys the nutrition job). Expect **1 to
   add, 0 to change, 0 to destroy**: `google_dns_record_set.site_legal_cname[0]`, `legal.ryftlab.de.`
   CNAME `ryftlab-site.web.app.`, TTL 300. **Stop if** anything else is listed, anything is changed or
   destroyed, or the name or target differ. If `loops_domain_verification` isn't set in the workspace
   yet, the plan fails (D460).

   ```bash
   terraform -chdir=infra/gcp plan -target='google_dns_record_set.site_legal_cname[0]' -out=legal.tfplan
   terraform -chdir=infra/gcp apply legal.tfplan
   rm infra/gcp/legal.tfplan
   ```
3. **The custom domain.** Firebase console → project `ryftlab-site` → Hosting → site `ryftlab-site` →
   Add custom domain → `legal.ryftlab.de`, no redirect. The wizard should show one CNAME to
   `ryftlab-site.web.app`, which is already in DNS. **Stop if** it asks for A records, an AAAA, a TXT
   or anything else for `legal.`: don't add records by hand.
4. **The certificate.** Wait until the console shows `legal.ryftlab.de` as connected: 15 minutes to 24
   hours. The CAA set already allows `pki.goog` and `letsencrypt.org` (D461). **Stop if** it is still
   pending after 24 hours.
5. **Check it.**

   ```bash
   dig +short CNAME legal.ryftlab.de @"$(terraform -chdir=infra/gcp output -json name_servers | jq -r '.[0]')"   # ryftlab-site.web.app.
   curl -sS -o /dev/null -w '%{http_code}\n' https://legal.ryftlab.de/privacy                                     # 200
   node web/scripts/check-hosting.mjs --base https://legal.ryftlab.de --policy-only \
     --policy-version "$(sed -n 's/^PRIVACY_POLICY_VERSION=//p' deploy/run/config.env)"                         # every line ok
   ```
6. **Only then** may the switch merge (the PR that points the deploy gate, `PRIVACY_POLICY_URL`, the
   uptime checks and the site's canonical addresses at `legal.ryftlab.de`). Before the host answers,
   that PR blocks every production deploy.

**Rollback.** Remove `legal.ryftlab.de` in the Firebase console, revert the PR, then the same targeted
plan: 0 to add, 0 to change, 1 to destroy. Not while the switch is merged: revert the switch first.

## Mail for ryftlab.de

**`support@ryftlab.de` runs on Microsoft 365, bought through GoDaddy** (D214, live since
2026-11-14). The mailbox, its users and any forwarding are configured at GoDaddy and Microsoft.
`infra/gcp` (Terraform, the user applies) publishes the records the tenant needs on Cloud DNS, as
code in `infra/gcp/dns.tf` (public values, no tfvars), next to the CAA records:

| Record | Name | Value |
| --- | --- | --- |
| MX | `ryftlab.de` | `0 ryftlab-de.mail.protection.outlook.com.` |
| TXT | `ryftlab.de` | `NETORGFT21311797.onmicrosoft.com` (the tenant's verification) and `v=spf1 include:secureserver.net -all`, next to Search Console's `google-site-verification=` and, once set (C1), Firebase Hosting's `hosting-site=` string, then Apple Business's two `apple-domain-verification=` strings: `zPCryB0JfylW6C5m` (issued for `www`, which is a CNAME and can't hold a TXT record; it stays until Apple shows the domain verified), then `WVHK9BZBbKZ4ukAF` (issued for `ryftlab.de`). 2026-12-21: the owner added each by hand with `gcloud dns record-sets update`, then it went into `local.apex_txt`; check with `terraform plan -target=google_dns_record_set.apex_txt` |
| TXT | `_dmarc.ryftlab.de` | `v=DMARC1; p=quarantine; adkim=r; aspf=r; rua=mailto:dmarc_rua@onsecureserver.net;` (GoDaddy collects the reports) |
| CNAME | `selector1._domainkey.ryftlab.de` | `selector1-ryftlab-de._domainkey.netorgft21311797.d-v1.dkim.mail.microsoft.` (DKIM) |
| CNAME | `selector2._domainkey.ryftlab.de` | `selector2-ryftlab-de._domainkey.netorgft21311797.d-v1.dkim.mail.microsoft.` (DKIM) |
| CNAME | `autodiscover.ryftlab.de` | `autodiscover.outlook.com.` |
| CNAME | `email.ryftlab.de` | `email.secureserver.net.` (GoDaddy's webmail) |
| CNAME | `lyncdiscover.ryftlab.de`, `sip.ryftlab.de` | `webdir.online.lync.com.`, `sipdir.online.lync.com.` |
| CNAME | `msoid.ryftlab.de` | `clientconfig.microsoftonline-p.net.` |
| SRV | `_sip._tls.ryftlab.de` | `100 1 443 sipdir.online.lync.com.` |
| SRV | `_sipfederationtls._tcp.ryftlab.de` | `100 1 5061 sipfed.online.lync.com.` |

The apex and `www` point at Firebase Hosting (`infra/gcp/site.tf`, C1). GoDaddy's parking A records
stay out of the zone. Keep both DKIM CNAMEs in place because Microsoft rotates between selectors.

**Check every record** against one of the zone's own nameservers (works before the delegation),
then once more against a public resolver after it:
```bash
ns=$(terraform -chdir=infra/gcp output -json name_servers | jq -r '.[0]')
d() { printf '%-5s %-38s ' "$1" "$2"; dig +short +norecurse "$1" "$2" @"$ns" | tr '\n' ' '; echo; }
d MX ryftlab.de; d TXT ryftlab.de; d TXT _dmarc.ryftlab.de; d CAA ryftlab.de; d CAA nothing-here.ryftlab.de
for n in selector1._domainkey selector2._domainkey autodiscover email lyncdiscover sip msoid; do d CNAME "$n.ryftlab.de"; done
d SRV _sip._tls.ryftlab.de; d SRV _sipfederationtls._tcp.ryftlab.de
```
Every line prints the table's value (CAA at the apex: `0 issue "letsencrypt.org"`, `0 issue "pki.goog"`,
`0 issuewild "letsencrypt.org"` and, from D461's apply on, `0 issue "sectigo.com"`; `nothing-here.ryftlab.de` prints nothing, so a CA climbs to the apex's set.
There is no `*.` CAA set on purpose: it would answer for every name that does not exist, RFC 8659).
For the public check, set `ns=1.1.1.1` and drop `+norecurse`. Then send a mail from an outside account to
`support@ryftlab.de` and one back, and check "Show original" for `SPF: PASS`, `DKIM: PASS`,
`DMARC: PASS`. If DKIM fails, compare the signing selector’s CNAME with the target from
`Get-DkimSigningConfig` for `ryftlab.de`.

**Who processes the mail:** Microsoft (with GoDaddy as the reseller) receives and stores what is sent
to `support@ryftlab.de`, and GoDaddy receives the DMARC aggregate reports. The privacy policy in force
(2026-10-26) still names Google Workspace for email: correcting that is a new policy text and version,
the owner's call (D214).

**Supabase Auth's mail** as the domain is its own setup at Microsoft: **GCP → 14a** (14a.1 to 14a.4).

**A change at the provider** (GoDaddy shows new values, a DKIM key rotates to a new target, DMARC
moves to `p=reject`): edit the value in `infra/gcp/dns.tf` in a PR, then from main
```bash
terraform -chdir=infra/gcp plan -out=mail.tfplan   # only the records you changed
terraform -chdir=infra/gcp apply mail.tfplan
rm infra/gcp/mail.tfplan
```
and run the check above. Each TXT value is its own string in the list, never two values inside one
pair of quotes (the first hand-made record's fault in 2026-10: its SPF did not count).

**A forwarding target is never in the repository.** Any private address mail is forwarded to
is configured at the provider only; it never appears in a DNS record, this repository or a
Terraform variable.

### CAA for Framer (D461)

The marketing site was rebuilt in Framer, and Framer issues its certificates through Sectigo. The apex
CAA set (`local.caa` in `infra/gcp/dns.tf`) gains `0 issue "sectigo.com"` (issue only, no issuewild)
after its three values. The site's records don't change: the apex and `www` still point at Firebase
Hosting (`site.tf`). Moving the site is a later, separate decision.

**The owner's steps, in order:**

1. **Merge** the PR. Nothing deploys: `deploy.yml` doesn't touch DNS.
2. **The targeted plan, then apply.** Never a full plan of this workspace: it destroys the nutrition job.
   ```bash
   terraform -chdir=infra/gcp plan -target='google_dns_record_set.caa' -out=caa.tfplan
   ```
   Expect **0 to add, 1 to change, 0 to destroy**: `google_dns_record_set.caa` in place, its `rrdatas`
   gaining `0 issue "sectigo.com"`. **Stop if** anything else is listed, anything is added or
   destroyed, or any other value changes. If the plan fails on `loops_domain_verification`, set that
   variable first (**Loops on mail.ryftlab.de** → 1). Then:
   ```bash
   terraform -chdir=infra/gcp apply caa.tfplan
   rm infra/gcp/caa.tfplan
   ```
3. **Check** against the zone's own name server (**Check every record** above): `d CAA ryftlab.de`
   prints four values, the three from before and `0 issue "sectigo.com"`.

**Rollback:** revert the PR, then the same targeted plan (0 to add, 1 to change, 0 to destroy).

### Loops on mail.ryftlab.de (D460)

List mail (the beta launch note, product updates) goes out through Loops from `mail.ryftlab.de`.
Loops delivers through Amazon SES in `us-east-1`. `infra/gcp/loops_dns.tf` holds its six record sets,
each with a TTL of 300. Nothing at the apex, none of Microsoft 365's records above and not `_dmarc`
changes: Loops already showed DMARC for the name as confirmed, through `_dmarc.ryftlab.de`.

| Record | Name | Value |
| --- | --- | --- |
| CNAME | `74764f3nflomcga2dkrbdcdpz5wqtucb._domainkey.mail.ryftlab.de` | `74764f3nflomcga2dkrbdcdpz5wqtucb.dkim.amazonses.com.` |
| CNAME | `hwjk4q5js4wwgbyua4vztlg7vzqwyrjp._domainkey.mail.ryftlab.de` | `hwjk4q5js4wwgbyua4vztlg7vzqwyrjp.dkim.amazonses.com.` |
| CNAME | `nxhrnn7wlmemwh43jgbhwsiag2m63x7g._domainkey.mail.ryftlab.de` | `nxhrnn7wlmemwh43jgbhwsiag2m63x7g.dkim.amazonses.com.` |
| TXT | `_loops-verification.mail.ryftlab.de` | the workspace variable `loops_domain_verification` (not in the repository) |
| MX | `envelope.mail.ryftlab.de` | `10 feedback-smtp.us-east-1.amazonses.com.` |
| TXT | `envelope.mail.ryftlab.de` | `v=spf1 include:amazonses.com ~all` |

**The owner's steps, in order:**

1. **The variable.** HCP Terraform → org `ryft-lab` → workspace `ryft-gcp` → Variables → Add variable:
   category Terraform variable, key `loops_domain_verification`, value from Loops' domain records page
   (the TXT value for `_loops-verification.mail`) **without its outer quotes**, HCL off, Sensitive on.
   Do this before the merge: from the merge on, **every plan of `ryft-gcp` fails until it is set**.
2. **Merge** the PR. Nothing deploys: `deploy.yml` doesn't touch DNS.
3. **The targeted plan, then apply.** Never a full plan of this workspace: it destroys the nutrition job.
   ```bash
   terraform -chdir=infra/gcp plan \
     -target='google_dns_record_set.loops_dkim' \
     -target='google_dns_record_set.loops_verification' \
     -target='google_dns_record_set.loops_envelope_mx' \
     -target='google_dns_record_set.loops_envelope_spf' \
     -out=loops-dns.tfplan
   ```
   Expect **6 to add, 0 to change, 0 to destroy**: `loops_dkim["74764f3nflomcga2dkrbdcdpz5wqtucb"]`,
   `loops_dkim["hwjk4q5js4wwgbyua4vztlg7vzqwyrjp"]`, `loops_dkim["nxhrnn7wlmemwh43jgbhwsiag2m63x7g"]`,
   `loops_verification`, `loops_envelope_mx`, `loops_envelope_spf`. **Stop if** anything else is
   listed, anything changes or is destroyed, or a name is not below `mail.ryftlab.de.`. A `409`
   "already exists" at apply means one of the sets was made by hand: import it
   (`terraform -chdir=infra/gcp import 'google_dns_record_set.<name>' 'projects/ryftlab-prod/managedZones/ryftlab-de/rrsets/<fqdn>./<TYPE>'`),
   then plan again. Then:
   ```bash
   terraform -chdir=infra/gcp apply loops-dns.tfplan
   rm infra/gcp/loops-dns.tfplan
   ```
4. **Check** against the zone's own name server (from **Check every record** above), then Loops' domain
   page: all records verified (DNS can take some minutes).
   ```bash
   for t in 74764f3nflomcga2dkrbdcdpz5wqtucb hwjk4q5js4wwgbyua4vztlg7vzqwyrjp nxhrnn7wlmemwh43jgbhwsiag2m63x7g; do d CNAME "$t._domainkey.mail.ryftlab.de"; done
   d TXT _loops-verification.mail.ryftlab.de; d MX envelope.mail.ryftlab.de; d TXT envelope.mail.ryftlab.de
   ```

**Before the first send** (the owner's): Loops, and Amazon SES behind it in the US, receive each
recipient's address and the mail's content. That is a recipient and a transfer to a third country that
the privacy text has to name, in a new policy text and version, before the first list mail goes out.
No sending is set up in this repository, and no Loops key is in it.

## App Review demo account

App Review signs in with an email account: `review@ryftlab.de`, filled by
`scripts/seed_demo.sh` with 60 days of synthetic Apple Watch and iPhone data (three
workouts a week), two logged strength sessions (the second yesterday, so a records
card shows), a week of journal, consent and beta access. The script checks that Today,
Sleep, Strain, Train and Insights all have data. Run it before every submission: it
deletes the old demo account (`DELETE /v1/me`, sign-in included) and creates it again,
so the data is always recent.

In zsh, from the repository root, with `ADMIN_API_KEY` exported as in **GCP → The beta gate: warn, then on → 1**
(Secret Manager, never on screen):

```bash
REF=$(sed -n 's/^SUPABASE_PROJECT_REF=//p' deploy/run/config.env)
V=$(sed -n 's/.*name: supabase-secret-key, key: "\([0-9]*\)".*/\1/p' deploy/run/api.yaml)   # the version the api reads
SUPABASE_SECRET_KEY=$(gcloud secrets versions access "$V" --secret=supabase-secret-key --project=ryftlab-prod) && export SUPABASE_SECRET_KEY
read -r "SUPABASE_ANON_KEY?Supabase publishable key (Project settings -> API Keys): "; export SUPABASE_ANON_KEY
read -rs "DEMO_PASSWORD?The demo account's password: "; echo; export DEMO_PASSWORD
SUPABASE_URL=https://$REF.supabase.co scripts/seed_demo.sh
unset SUPABASE_SECRET_KEY DEMO_PASSWORD
```

`DEMO_PASSWORD` is the password App Store Connect → App Review Information holds; it never goes
into the repo. Its old home, the in-cluster Vault's `kv-operator/demo`, is gone (D3). For a new
one, take it from 1Password's generator, run the script with it, and update App Store Connect.
Against the compose stack: `DEMO_TOKEN=dev-api-key-change-me:$(uuidgen) API_URL=http://localhost:8082
INGEST_URL=http://localhost:8081 ADMIN_API_KEY=dev-admin-key-change-me-0123456789abcdef
scripts/seed_demo.py`.

## Sentry

The four Go services share the Sentry settings in `deploy/run/config.env` (D388).

| Key | Cloud Run |
|---|---|
| `SENTRY_ENABLED` | `on` in the committed config. The live policy gate must pass before deploy injects the server DSN. |
| `SENTRY_DSN_VERSION` | Numbered version of `sentry-dsn-server`, initially `1`. |
| `SENTRY_ENVIRONMENT` | `production` |
| `SENTRY_TEST_EVENT` | Empty by default. Set to `on` for one deploy and empty it in the next. |
| `SENTRY_TRACES_SAMPLE_RATE` | `0.1` |

### Enable Sentry

1. The owner runs this targeted plan from a checkout of `main` after the merge (HCP workspace
   `ryft-gcp`). Expect `2 to add, 0 to change, 0 to destroy`: the container and its accessor binding
   for the four services. Apply the reviewed plan.

   ```bash
   terraform -chdir=infra/gcp plan -target='google_secret_manager_secret.this["sentry-dsn-server"]' -target='google_secret_manager_secret_iam_binding.accessor["sentry-dsn-server"]' -out=sentry-dsn-server.tfplan
   terraform -chdir=infra/gcp apply sentry-dsn-server.tfplan
   ```

2. Create a dedicated server client key in the EU project's **Settings → Client Keys (DSN)**.
   The client key has no rate limit; key rate limits need a paid Sentry plan.
   The owner adds the DSN as a secret version using a hidden prompt in zsh.

   ```zsh
   read -rs '?Value for sentry-dsn-server: ' V; echo; printf '%s' "$V" | gcloud secrets versions add sentry-dsn-server --project=ryftlab-prod --data-file=-; unset V
   ```

3. #338 publishes the privacy policy naming Sentry. The committed config sets `SENTRY_ENABLED=on`.
   For a new pin, bump `SENTRY_DSN_VERSION` to the version from step 2 in a PR and run
   `make cloudrun-check` on the PR.
   The renderer requires policy 2026-12-08 or later. Before any service rolls, deploy waits up to
   15 minutes for `https://ryftlab.de/privacy` to serve the configured revision, published and in
   force, with the Sentry disclosure. If the check times out, once that revision is live and in
   force, dispatch `gh workflow run deploy.yml --ref main`.

4. To check delivery, set `SENTRY_TEST_EVENT=on` in the deploy PR.
   In Sentry, look for `sentry test event` with the deployed git SHA as the release and each service's `service` tag.
   Each process start makes one attempt, including additional instances started by Cloud Run while
   the switch is on. Empty the value in the next deploy.

- **Rotate.** Create a new dedicated server client key and add its DSN as a new secret version
  with the prompt above. Merge a PR bumping `SENTRY_DSN_VERSION`, wait for all four services to
  roll to that version, then disable the old client key.
- **Disable.** Merge a PR setting `SENTRY_ENABLED=off`. For an immediate rollback, route traffic
  to revisions with Sentry off under **GCP → Deploy, roll back, rotate**.
- **Organization and project settings.** In the organization's **Settings → Security & Privacy**, enable
  **Data Scrubber**, **Use Default Scrubbers**, and **Prevent Storing of IP Addresses** so project admins
  cannot override those settings. Keep Seer and the generative AI features off because enabling them
  would send stack traces to subprocessors outside the policy's disclosure. The organization data
  scrubber and default scrubbers are on, IP storage is off, and Seer is inactive.
- **What is sent.** The service removes request material, users and arbitrary metadata before sending.
  Exception and breadcrumb text and span descriptions are reduced to approved diagnostics and
  redaction markers, so a message reads like `[redacted] [number]`. An event's use is its exception type,
  stack, `service`, `route`, `status`, release and count. For the cause, find the `request failed` or
  `panic` line in Cloud Logging by service, route and time (Sentry has no request id). Sentry reports
  panics and 5xx answers, excluding probes and expected 503s from startup, signing-key warm-up,
  key refresh throttling, load shedding and a RYFT Age save that lost a race (`busy`, `birth_year_changed`,
  `profile_changed`; OBSERVABILITY → `ryft age weeks not saved`). 4xx responses send no events. Traces require successful
  authentication or provider verification. Expected 503s send no traces. The async transport queues
  events during requests and flushes at shutdown.
  See [D388](DECISIONS.md#d388--sentry-for-the-go-services-shipped-off-what-it-may-carry-2026-12-07).
- **Location.** Sentry stored a city in `user.geo` for a local test event by deriving it from the
  sending IP, although the payload contained no IP. In production the sender is Google Cloud, so this
  is a data-centre location.

Compose uses `local` and `1.0` and reads the DSN from the shell. A local `SENTRY_RELEASE` override,
when supplied to the service, takes precedence over the image's commit stamp.

## Data protection (logs)

- **What is logged:** one access line per request (method, path, status, bytes,
  duration, route, request id, user id) and what the services decide: a sync's counts,
  a training import's counts (`train import`: source, result, items per
  status, days), which day was scored by which model (`scored day`: `day`,
  `model_version`, `inputs_changed`), a push's category and day, errors with their
  cause. The api's `admin signed in` (D244), once per operator session per instance,
  has no key of its own: only what every line has and what logx adds from the request,
  as on every line. Cloud Monitoring's `ryft_notices` counts it, `feedback received`
  and `admin auth rejected` by their message alone, and its alert names the policy and
  that message, no key of the line (GCP → 14a.9). A path that holds a date logs a
  placeholder whoever answers (the mux's redirect of an unclean path, a 401, 429, gate,
  404/405; `privateLogPath`, D300, D305): `/v1/days/{day}`, `/v1/journal/{day}`,
  `/v1/recovery/checkins/{date}`, `/v1/coaching/feedback/{date}`, `/v1/workouts/{id}/rpe`;
  nutrition logs `/v1/nutrition`. A handler behind some of them logs its route pattern
  with the method (`PUT /v1/coaching/feedback/{date}`). A path that is no route logs as sent.
  Other paths carry resource ids (`/v1/workouts/<uuid>`), and every line has its time,
  so the lines still show when someone used the app: personal data, read and kept as below.
- **Never logged:** health values (no score, sample, sleep or workout value, baseline,
  learned sleep need or readiness state, neither as a field nor in an error's text: a
  body that does not decode is named by its field and type, not by its value), request
  or response bodies, query strings, tokens (APNs device tokens too: a failed push's
  error does not quote its URL), the `Authorization` header, email addresses (the smoke
  user's too), device names, feedback messages and diagnostics, invite notes. Supabase's
  admin API errors are logged as the status and GoTrue's `error_code`, never the body.
- **Exceptions**, both from bugs and rare: a panic's stack trace (`debug.Stack()` in
  `httpx.Recover`) shows the arguments of the calls on it as hex words, and pgx's error
  for an argument it cannot encode (an int64 too large for an `int4` column) quotes that
  argument. Fixing the bug needs both; read such lines as health data.
- **Tests pin it:** `TestEngineLogsNoHealthValues` (scoring at debug level, every
  line's keys allowlisted), `TestSyncLogsCountsOnly` and
  `TestSyncErrorPathsLogNoHealthData` (ingest), `TestWritesLogNoBodies`,
  `TestErrorPathsLogNoBodies`, `TestTrainImportLogsCountsOnly`, `TestPrivateLogPath` and
  `TestPrivatePathsLogNoDateOrWorkoutID` (api), `TestSyncStripsNULBeforeTheDatabase` and
  `TestWritesRefuseNULBeforeTheDatabase` (a NUL removed, or refused with `422`/`400`,
  logs no text), `TestDecodeErrorsQuoteNoValues` (events), `TestJSONErrorDropsTheValue`
  (logx), `TestTransportErrorsHideTheDeviceToken` (apns), `TestAdminErrorsHoldNoBody`
  (auth). A new line on the paths they run fails them until its keys are listed there.
  - **Value kinds:** each allowed key also has a kind of value, pinned by the test-only
    package `internal/logx/logcheck` (a depguard rule keeps production code from importing
    it): UUIDs for user, request and device ids, `YYYY-MM-DD` for days, closed enums for
    category, code, gate, method, level, service and model version, booleans for flags,
    non-negative integers for counts (bounded where a bound is known: `request_ids` at most
    20, rescored days at most `MaxRangeDays`), an integer 100 to 599 for a status, RFC 3339
    for the time. A float, a score or a string under a count key fails; so does a key that
    appears twice on a line (`encoding/json` keeps the last, and logx appends `user_id` and
    the request's keys after the call site's, so a duplicate would hide one). The known
    values of each test (recovery, readiness, device tokens, the seeded samples) are
    scanned for in the raw line. `TestSyncLogKindsRejectMutations`,
    `TestWriteLogKindsRejectMutations`, `TestImportLogKindsRejectMutations`, `TestEngineLogKindsRejectMutations` and
    `TestNotifyLogKindsRejectMutations` feed the checker synthetic lines (a float under
    `applied`, a score under a renamed key, a non-UUID `user_id`, a duplicate key, …) and
    require a problem that names the mutated key; `TestNotifyLogsNoHealthValuesOrTokens`
    pins the notify service's lines.
  - **Third-party errors:** the admin (GoTrue), Sign in with Apple and APNs errors that are
    logged or shown hold the response's status code with the standard phrase
    (`logx.StatusLine`, never `resp.Status`, whose text is the server's), and from the body
    only a bare code: `error_code` / `error` as `[a-z_0-9]{1,64}`, an APNs `reason` as
    letters only (else "no error code" / "unrecognised"); an undecodable GoTrue body is a
    fixed "undecodable response".
  - **Accepted gaps:** an integer health value under an integer count key (`samples`,
    `days`, `bytes`) passes by type; only a known bound or the test's known values catch
    it. `err` is free text up to 1 KiB (including pgx's "unable to encode" quote of an
    argument, see above), covered only by the scans for the values a test knows.
    `client_request_id` accepts what httpx accepts (`[A-Za-z0-9._:-]{1,128}`, the
    contract of `X-Request-ID`), digits and dots included. The lines of the events panic
    paths, of auth, httpx and the account, admin and train handlers, and of
    `cmd/notify`'s stale-check loop have no key test yet.
- **Older lines:** before this change `scored day` carried the day's scores and inputs
  (readiness, state, recovery, strain, sleep, nap, sleep need, HRV, resting HR), a
  failed push's error the device token (`refresh push`, `sync stale` and the broker's
  retry lines), and a `bad event` line the number it could not decode, which the dead
  letter's `Ryft-Error` header kept as well. The logs and the dead-letter queues of that time
  kept 14 days, so all of it is gone 14 days after the deploy of this change
  (`make status` has the date).
- **Recovery without a watch (0064, 0065; D291–D295, D298, D299), the two tables:** `recovery_checkins` (a morning check-in:
  bed and wake time, the two 1–10 ratings, soreness, and what was computed from them) and `workout_ratings` (a
  workout's session RPE) hold health data a user typed in. Retention: **account-bound, no age limit**: kept until
  the user deletes a check-in or a rating (`DELETE /v1/recovery/checkins/{date}`, `DELETE /v1/workouts/{id}/rpe`),
  the workout (a HealthKit deletion, or the same-source fold, which moves the rating to the copy that stays first)
  or the account (`DELETE /v1/me`, `DeleteUser`: both tables; the foreign keys cascade as a safety net). The merge
  moves them (a check-in for a day the kept account has stays with the old one; a rating follows its workout).
  The export reads `GET /v1/recovery/checkins`; the workout export carries the rating. Backups keep them as long
  as any backup of the database (7 days on Pro). No other service reads a check-in; ingest and scoring may only
  repoint a rating, never read or write its value or delete one (0065: ingest reads the key columns and
  `updated_at`, scoring the key columns only; scoring also updates `start_at`/`end_at` of a session's own workout,
  so an edit of the session keeps its rating). Logs: the routes log their pattern (`/v1/recovery/checkins/{date}`),
  never the date, a rating, a time or a score. Turning `recovery.checkin` off deletes nothing (Feature flags).
- **Hydration (0104, D390, D396).** Live sticker presets and drink logs stay until the user erases them
  or deletes the account. Erasure clears the preset or drink values. The API tick prunes tombstones and
  clears retained tag erasure metadata after 90 days, in batches of up to 500 tag tombstones, 500 log
  tombstones and 500 live tags with expired erasure metadata. The step has its own database deadline and
  runs while the rollout flag is off. Sync state keeps the last pruned change and the revision floor until
  account deletion. See **Backups → Hydration** for the pre-restore snapshot and repair.
- **Where and how long:** Cloud Logging's bucket `ryft-logs` in `europe-west1`, **14 days**
  (`infra/gcp/logging.tf`); `_Default` is off, so what no sink takes is stored nowhere. From
  `edge = "built"` on the sink excludes most of Google's request logs (OBSERVABILITY → Logs →
  Google's request logs on GCP, D242). `infra/gcp` defines no other sink.
- **Who can read them:** the principals with a Logging read role on `ryftlab-prod`
  (`gcloud projects get-iam-policy ryftlab-prod`, GCP step 1). Treat any new grant as access to
  the users' personal data.

## Backups

**Supabase.** The database is Supabase's, and so are the backups: Database →
Backups. **The free plan keeps none and pauses a project after a week without
activity**, so the project moves to **Pro** before the first tester's data arrives: daily
backups kept 7 days; point-in-time recovery is an add-on (worth it once losing a day of
syncs matters more than its price; the app re-uploads only what HealthKit still holds).
There is no dump job of RYFT's own. Before restoring a backup:

1. In the SQL editor, run `SELECT * FROM deleted_users` and download the result as CSV.
   Accounts deleted after the backup was taken would otherwise come back.
2. Restore in the dashboard.
3. Insert the tombstones back: SQL editor → import the CSV into a temporary table,
   then `INSERT INTO deleted_users SELECT * FROM <tmp> ON CONFLICT (id) DO NOTHING`.
4. `gh workflow run deploy.yml --ref main -R timkrebs/ryft-platform`: every run runs `migrate`,
   which sets the role passwords in case the backup predates them (**GCP → Deploy, roll back,
   rotate**). The api's tick (its `account reconcile` step) erases the restored accounts.
5. **Direct connections** (D257, design §8, §12). A connection ended after the backup was taken comes
   back with it, its data and its tokens included: disconnects leave no tombstone. So, with step 1,
   also download `SELECT user_id, provider, status FROM connections` as CSV. After the restore, every
   restored `connected` or `needs_reauth` pair that the CSV lacks, or holds as `revoked`, is ended
   again by hand, one by one (**Direct connections → Disconnecting by hand**; its tokens then go to
   the queue and are deregistered). Then the direct rows that no live connection holds any more (the
   backup's rows of a connection already gone) are deleted and their days rescored, in one
   transaction:

   ```sql
   DO $$
   DECLARE r record; days text[];
   BEGIN
     FOR r IN
       SELECT x.user_id, x.vendor, min(x.t0) lo, max(x.t1) hi, u.tz FROM (
         SELECT user_id, vendor, min(start_at) t0, max(end_at) t1 FROM samples WHERE origin = 'direct' GROUP BY 1, 2
         UNION ALL
         SELECT user_id, vendor, min(start_at), max(end_at) FROM sleep_segments WHERE origin = 'direct' GROUP BY 1, 2) x
       JOIN users u ON u.id = x.user_id
       WHERE NOT EXISTS (SELECT 1 FROM connections c WHERE c.user_id = x.user_id AND c.provider = x.vendor
                           AND c.status IN ('connected', 'needs_reauth'))
       GROUP BY x.user_id, x.vendor, u.tz
     LOOP
       PERFORM pg_advisory_xact_lock(7419005, hashtext(r.user_id::text));
       DELETE FROM samples        WHERE user_id = r.user_id AND origin = 'direct' AND vendor = r.vendor;
       DELETE FROM sleep_segments WHERE user_id = r.user_id AND origin = 'direct' AND vendor = r.vendor;
       DELETE FROM user_sources   WHERE user_id = r.user_id AND origin = 'direct' AND name = 'ryft-direct-' || r.vendor;
       DELETE FROM provider_inbox WHERE user_id = r.user_id AND provider = r.vendor;
       SELECT array_agg(to_char(d, 'YYYY-MM-DD') ORDER BY d) INTO days
         FROM generate_series(greatest((r.lo AT TIME ZONE r.tz)::date - 1, (now() AT TIME ZONE r.tz)::date - 400),
                              (r.hi AT TIME ZONE r.tz)::date + 1, interval '1 day') d;
       INSERT INTO score_queue (user_id, day, queued_at, scored_at)
         SELECT r.user_id, d::date, now(), NULL FROM unnest(days) d
         ON CONFLICT (user_id, day) DO UPDATE SET queued_at = now(), scored_at = NULL;
       INSERT INTO outbox (publisher, user_id, routing_key, message_id, reason, payload)
         VALUES ('api', r.user_id, 'ingested', '', 'disconnect',
                 jsonb_build_object('user_id', r.user_id, 'days', to_jsonb(days), 'reason', 'disconnect', 'request_id', 'restore-orphans'));
       RAISE NOTICE 'orphaned direct rows of one account and %: % days queued', r.vendor, cardinality(days);
     END LOOP;
   END $$;
   ```

   A notice per account and provider, or none. api's next tick sends the events, and scoring rescores
   the days.
6. **Withdrawals and health data erased** (**Erasure after a withdrawal (automatic)**, **Erasure by email**) come back
   with a backup from before them, and so does the consent: a backup from before the withdrawal has no `revoked_at`, so
   the restored account looks consented again and neither the automatic erasure nor the manual route would run (the
   route refuses it with `409 consent_active`). With step 1, before restoring, also download `SELECT id, user_id,
   revoked_at, erase_due_at FROM consents WHERE kind = 'health_processing' AND revoked_at IS NOT NULL` as CSV.
   `erase_due_at` is the mark of the automatic erasure (empty for a withdrawal made before it existed). **The order:**
   restore, then **migrate first** (the block needs the columns of migration 0117, which a backup from before it lacks:
   run the migrate job on the restored database), with **every service closed, not only the api: ingest and scoring write
   health data, notify pushes it** (as for the hydration repair below, keep client traffic and application writes
   closed), then run the block, and only then open the services. The block matches a consent row by its id and its
   account, because a restore rewinds the id sequence: the id of a withdrawal in the CSV can belong to another account's
   newer consent in the restored database, and that one must not be withdrawn. The CSV holds every past withdrawal, so
   the transaction below touches only the accounts
   whose consent row it really reapplied (the restored database showed it as active) and that have no current
   health-data consent after that: an account that consented again is left alone. It reapplies the withdrawals and
   deletes what a withdrawal deletes at once (RYFT Age weeks, the heart-zone minutes of each day, the coach's data and
   its push claims; the meal-photo drafts go with the `revoked_at` update by a trigger). Where the CSV has an
   `erase_due_at`, it also sets it again on the reapplied account's rows and clears `erased_at`, so the account's
   erasure is pending again: the api's tick runs it by itself once the services are open, because the restored database
   holds the health data of before. A withdrawal that the backup already had keeps its own marks: if its erasure ran only
   after the backup, the row comes back pending by itself and the tick erases it again; if the backup was taken after
   the erasure, the row is done and the data is already gone. Run it in `psql` as the owner, with the absolute path of
   the CSV:

   <!-- restore-withdrawals -->
   ```sql
   BEGIN;
   CREATE TEMP TABLE withdrawn_before (id bigint, user_id uuid, revoked_at timestamptz, erase_due_at timestamptz) ON COMMIT DROP;
   \copy withdrawn_before FROM '/absolute/private/path/withdrawals.csv' WITH (FORMAT csv, HEADER true)
   CREATE TEMP TABLE reapplied (user_id uuid PRIMARY KEY) ON COMMIT DROP;
   WITH u AS (
       UPDATE consents c SET revoked_at = t.revoked_at FROM withdrawn_before t
       WHERE c.id = t.id AND c.user_id = t.user_id AND c.kind = 'health_processing' AND c.revoked_at IS NULL RETURNING c.user_id)
   INSERT INTO reapplied SELECT DISTINCT user_id FROM u;
   DELETE FROM reapplied r WHERE EXISTS (SELECT 1 FROM consents c
       WHERE c.user_id = r.user_id AND c.kind = 'health_processing' AND c.revoked_at IS NULL);
   UPDATE consents c SET erase_due_at = t.erase_due_at, erase_attempted_at = NULL, erased_at = NULL
       FROM withdrawn_before t
       WHERE c.id = t.id AND c.user_id = t.user_id AND t.erase_due_at IS NOT NULL AND c.user_id IN (SELECT user_id FROM reapplied);
   UPDATE users SET consent_rev = consent_rev + 1 WHERE id IN (SELECT user_id FROM reapplied);
   DELETE FROM ryft_age_weeks WHERE user_id IN (SELECT user_id FROM reapplied);
   UPDATE daily_scores SET details = details - 'heart_zone_minutes' - 'hr_minutes_awake'
       WHERE user_id IN (SELECT user_id FROM reapplied);
   DELETE FROM coach_decisions WHERE user_id IN (SELECT user_id FROM reapplied);
   DELETE FROM coach_decision_pending WHERE user_id IN (SELECT user_id FROM reapplied);
   DELETE FROM coach_guardrail_periods WHERE user_id IN (SELECT user_id FROM reapplied);
   DELETE FROM notifications_sent WHERE category = 'COACH_GUARDRAIL' AND user_id IN (SELECT user_id FROM reapplied);
   COMMIT;
   ```

   A Postgres test (`TestRestoreWithdrawalsSQL`) runs this exact block. Then open the services. The accounts with a
   pending automatic erasure are erased by the api's next tick (within 15 minutes; **Erasure after a withdrawal
   (automatic)** shows how to watch it). Repeat the manual route, `DELETE /v1/admin/users/<id>/health-data`, for every
   account in your record of erasure requests by email whose erasure is later than the backup. An account that has
   granted its consent again since is refused with `409 consent_active`: note it down and decide separately.

**Hydration** (D390, D396). Keep client traffic and application writes closed from the pre-restore exports
through the database repairs. With step 1, export one snapshot of every hydration tag and log and the
accounts' hydration eligibility and revision floors. Use a private local directory. Along with record keys
and erasure metadata, the CSV holds the preset fields of live tags that have erasure metadata, including
the replacement name, volume, drink type, mode and any caffeine value. Keep the CSV private and remove it
after verifying the restore.

```bash
umask 077
snapshot_dir=$(mktemp -d)
psql "$SOURCE_DATABASE_URL" -X -v ON_ERROR_STOP=1 --csv \
  -f scripts/sql/hydration_restore_export.sql -o "$snapshot_dir/hydration-restore.csv"
```

On the restored database, after reimporting `deleted_users` and applying migration 0104, run the following
as the migration owner in one `psql` session from the repository root. Replace the CSV path with the
absolute path from the export. If the source predates migration 0104, skip the export and the `\copy` and
run the repair with the empty temporary table to rotate the generation.

```sql
\set ON_ERROR_STOP on
BEGIN;
CREATE TEMP TABLE hydration_restore_snapshot (
    kind text NOT NULL CHECK (kind IN ('tag', 'log', 'state')),
    user_id uuid NOT NULL,
    id uuid NOT NULL,
    revision int CHECK (revision > 0),
    deleted_at timestamptz,
    erased_revision int,
    erased_at timestamptz,
    name text,
    volume_ml int,
    drink_type text,
    default_mode text,
    caffeine_mg numeric,
    unknown_delete boolean,
    eligible_at timestamptz,
    revision_floor int,
    PRIMARY KEY (kind, user_id, id)
) ON COMMIT DROP;
\copy hydration_restore_snapshot FROM '/absolute/private/path/hydration-restore.csv' WITH (FORMAT csv, HEADER true)
\i scripts/sql/hydration_restore_tombstones.sql
COMMIT;
```

The repair rotates the change-feed generation and skips accounts in `deleted_users`. Each repaired tag or
log advances above both its backed-up and exported revisions with a fresh change sequence. An exported row
missing from the backup becomes a cleared tombstone unless it is a live replacement tag. If the backed-up
tag predates the exported erasure, the repair uses the latest exported replacement when present or clears
the preset. Existing drink erasures are replayed. Reopen traffic after the repair commits, any service roll
in step 4 finishes and the other restore steps are complete.

**Recognition** (D411). With step 1, export each account's recognition learning setting and erasure
revision. Keep client traffic and application writes closed through the repair. Use the private snapshot
directory from Hydration and remove the CSV after verifying the restore.

```bash
psql "$SOURCE_DATABASE_URL" -X -v ON_ERROR_STOP=1 --csv \
  -f scripts/sql/recognition_restore_export.sql -o "$snapshot_dir/recognition-restore.csv"
```

After reimporting `deleted_users` and applying migration 0105, start from the repository root and connect as
the migration owner.

```bash
psql "$RESTORED_DATABASE_URL" -X -v ON_ERROR_STOP=1
```

In that session, substitute the absolute CSV path and run the transaction.

```sql
\set ON_ERROR_STOP on
BEGIN;
CREATE TEMP TABLE recognition_restore_snapshot (
    id uuid PRIMARY KEY,
    recognition_memory_enabled boolean,
    recognition_memory_revision bigint NOT NULL
) ON COMMIT DROP;
\copy recognition_restore_snapshot FROM '/absolute/private/path/recognition-restore.csv' WITH (FORMAT csv, HEADER true)
\i scripts/sql/recognition_restore_repair.sql
COMMIT;
```

If the source predates migration 0105 or the snapshot is unavailable, skip the export and the `\copy` and
run the same repair with the empty temporary table. It erases all restored recognition memory and open-week
contributions, adjusts their counts, redacts personal candidates from ready drafts and advances every
account's memory revision. After the repair commits, complete the other restore steps, including
account-deletion reconciliation, before reopening traffic.

**Restore drill, monthly** (Pro): **GCP → 14a.7** (D239). It replaces the drill that stood here:
its copy is connected to nothing, so no service and no smoke runs against it.

## Upgrading

Migrations run in the migrate job before the services (`deploy.yml` runs it first, and no service
rolls when it fails; advisory lock, so two migrate runs at once are safe).
New columns on `daily_scores` (readiness, sleep detail, strain detail, baselines) are
filled when a day is scored (`steps` and `active_kcal` too), and source
de-duplication (`SCORING.md`) changes strain and sleep for anyone with two devices. Rescore history once after upgrading to this
version:

```bash
curl -fsS -X POST https://<host>/v1/recompute -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"from\":\"$(date -v-90d +%F 2>/dev/null || date -d '-90 days' +%F)\",\"to\":\"$(date +%F)\"}"
```

## RYFT Plus

The API serves the entitlement on `GET /v1/me`. `plus.enabled` controls the app's purchase surface and purchase
routes. `PLUS_SANDBOX=beta` lets every TestFlight tester get Plus without a charge. Before App Store release,
follow the [cutover](#app-store-release-cutover) and make sure the review account is in the sandbox tester
table. App Review buys in the sandbox against production. `accept` is for local and CI.

- **Grant or revoke.** Send `POST /v1/admin/users/{id}/plus` with an RFC 3339 `until` up to 730 days ahead, a
  `reason` of `founder`, `tester`, `support`, `press` or `other`, and an optional `note` up to 200 characters.
  To end a grant, send the same reason enum to `POST /v1/admin/users/{id}/plus/revoke`.
- **Inspect.** Use the admin key on `GET /v1/admin/users/{id}/plus` to see the entitlement, purchase state, grant
  history, links and recent notifications. Keep the returned purchase identifiers in support tools.
- **Refund.** Direct the buyer to Apple's refund flow. Apple updates the App Store purchase and sends its notification.
- **Unbind.** For a purchase on the wrong account, call
  `POST /v1/admin/users/{id}/plus/purchases/{original_transaction_id}/unbind` with the admin key. A subsequent
  verified transaction carrying the original account's token can bind it again. **Known gap:** when a link put the
  wrong account's token on the purchase at Apple (a forwarded receipt, D365), a later link to the real buyer answers
  `409` for as long as that account lives, because Apple's current token names it. There is no route for this case
  yet (a contract question on the B2 PR): escalate to the platform lead and do not delete accounts to work around it.
- **Link.** Send the buyer's production order ID as `order_id` to `POST /v1/admin/users/{id}/plus/link` using the
  admin key. A `409` means support must resolve the conflicting owner first. After a `502`, resend the same
  request and inspect the link state. Keep the order ID out of logs and audit notes.
- **Reconcile and purge.** With the App Store key, every tick (15 min) asks Apple about up to 20 bound purchases
  not asked about for 20 hours, the longest-unchecked first, so each is checked about once a day, under the step's
  own 25 s deadline and after the connect steps. Each tick also resumes links whose token Apple already holds.
  A bound purchase whose period (or billing grace) has ended stays in the batch until Apple has answered
  successfully after that end (`plus_purchases.apple_answered_at`, moved only by an answer about the latest stored
  period or a newer one: a stale answer about an older period retires nothing), so a renewal whose notification never
  arrived is found; a call that fails is marked as asked (`reconciled_at`) and tried again the next day. Only Apple's
  `404` with `errorCode` 4040005 or 4040010 counts as "no such subscription"; any other `404` (4040003 means our key
  or app, not the purchase) is a failed call.
  Links still pending after seven days fail and are audited. Purging runs without the key. It clears notification
  rows after 30 days and unbound purchases 60 days after they became unbound, except one with a pending link.
- **A deleted account's purchase.** `DELETE /v1/me` erases everything Plus holds for the account and keeps nothing
  (D362): its purchases, the unbound purchases whose periods carry its token, its token on other accounts'
  periods and its sandbox tester entry. A later account on the same Apple ID is treated as for any purchase: a period carrying its own token binds
  to it by the app's normal submission; a restore that carries only the deleted account's token answers
  `409 plus_unlinked`, and support resolves it with **Link** above (the order ID from Apple's receipt e-mail), on the
  account the buyer names. If the user did not cancel the subscription, Apple keeps notifying: each notification
  creates a new unbound record (Apple's transaction IDs and the deleted account's token, which names nobody), which
  `plus purge` deletes 60 days after it became unbound.
- **Audit.** `admin_audit` carries no transaction, original transaction or order ID for Plus: the link records the
  outcome and the number of purchases, the unbind its outcome. Find the purchase in `GET /v1/admin/users/{id}/plus`
  while the account exists.

### Going live for the beta

1. **Set up the products in App Store Connect.** Open **Business → Agreements, Tax, and Banking**. The Account
   Holder accepts the Paid Apps agreement. Submit tax forms and add the bank account, then check that the agreement
   is **Active** and the tax and bank sections are complete. In **Apps → RYFT → Monetization → Subscriptions**,
   create the RYFT Plus group and copy its subscription group ID. Add `dev.timkrebs.ryft.plus.monthly` (1 month)
   and `dev.timkrebs.ryft.plus.yearly` (1 year). Set prices, availability and localisations. Upload the review
   screenshot for each product and check both show **Ready to Submit** with IDs identical to `PLUS_PRODUCT_IDS`.
   Confirm the published privacy version names RYFT Plus purchases and meal photos before opening the flags.
   In **App Privacy → Data Types → Edit**, select **Purchases → Purchase History**, mark it linked to the user
   and used for **App Functionality**, then publish and check the label. On the app version page, select the build
   and add both subscriptions under **In-App Purchases and Subscriptions**. Submit the first subscriptions with the
   app version and check that all items are in the same submission. Under **App Review Information**, provide a
   working demo account and instructions for opening Plus. Add that account as a sandbox tester with the PUT in
   step 5 as soon as the route is deployed. Check it appears in the list so App Review can buy in `allowlist` mode.
   [Apple's App Store Connect workflow](https://developer.apple.com/help/app-store-connect/get-started/app-store-connect-workflow),
   [subscription fields](https://developer.apple.com/help/app-store-connect/reference/in-app-purchases-and-subscriptions/auto-renewable-subscription-information/),
   [App Privacy](https://developer.apple.com/help/app-store-connect/manage-app-information/manage-app-privacy),
   [first purchase submission](https://developer.apple.com/help/app-store-connect/manage-submissions-to-app-review/submit-an-in-app-purchase).

2. **Provision the App Store Server API key.** In **Users and Access → Integrations → Keys → In-App Purchase**,
   click **Generate In-App Purchase Key** (or **+** if a key exists). Name it, generate it and download the
   `.p8` once. Copy the Issuer ID and Key ID. Add the file as a new version of the API-only secret using the
   production project. Set `APPSTORE_KEY_FILE` to the downloaded file and `APPSTORE_SECRET_VERSION` to the
   version number returned by the first command. Check that the version is enabled.
   [Generate keys for In-App Purchases](https://developer.apple.com/help/app-store-connect/configure-in-app-purchase-settings/generate-keys-for-in-app-purchases).

   ```bash
   gcloud secrets versions add appstore-key-p8 --data-file="$APPSTORE_KEY_FILE" --project ryftlab-prod
   gcloud secrets versions describe "$APPSTORE_SECRET_VERSION" --secret=appstore-key-p8 --project ryftlab-prod
   ```

   Open a config PR. Add the following rows to the API's `env` in `deploy/run/api.yaml`, beside its `PLUS_*`
   rows. Replace the placeholders with the actual IDs and the numeric secret version. Keep the key file out of Git.
   The API serves the group as `plus.subscription_group_id`. Run `make cloudrun-check` before merging the PR.
   After rollout, check `GET /v1/config` for the expected group and product IDs. Check the new revision's
   startup log for `sandbox purchases count for every account`, and its tick for Plus reconcile errors.

   ```yaml
   - { name: PLUS_SUBSCRIPTION_GROUP_ID, value: "<subscription-group-id>" }
   - { name: APPSTORE_ISSUER_ID, value: "<issuer-id>" }
   - { name: APPSTORE_KEY_ID, value: "<key-id>" }
   - { name: APPSTORE_KEY_P8, valueFrom: { secretKeyRef: { name: appstore-key-p8, key: "<version>" } } }
   ```

3. **Set up App Store Server Notifications V2.** After the product IDs and key PR are live, go to
   **Apps → RYFT → General → App Information → App Store Server Notifications**. Set both **Production Server URL**
   and **Sandbox Server URL** to `https://api.ryftlab.de/v1/webhooks/app-store`, choose **Version 2** for each
   and save. With an App Store Server API bearer signed by the key from step 2, call **Request a Test Notification**
   (`POST /inApps/v1/notifications/test`) on `https://api.storekit-sandbox.apple.com` and
   `https://api.storekit.apple.com`. For each returned `testNotificationToken`, call
   `GET /inApps/v1/notifications/test/{testNotificationToken}` on the same host and check for `SUCCESS`.
   Run these commands in a shell with `APPSTORE_SERVER_JWT` set to the short-lived bearer. Rerun the GET if
   Apple's delivery is still pending. [Create the bearer JWT](https://developer.apple.com/documentation/appstoreserverapi/generating-json-web-tokens-for-api-requests).

   ```bash
   for host in https://api.storekit-sandbox.apple.com https://api.storekit.apple.com; do
     token=$(printf 'Authorization: Bearer %s\n' "$APPSTORE_SERVER_JWT" |
       curl -fsS -H @- -X POST "$host/inApps/v1/notifications/test" | jq -er .testNotificationToken)
     printf 'Authorization: Bearer %s\n' "$APPSTORE_SERVER_JWT" |
       curl -fsS -H @- "$host/inApps/v1/notifications/test/$token" | jq '.sendAttempts[0].sendAttemptResult'
   done
   ```

   In Logs Explorer, confirm the matching API access line `jsonPayload.message="http"` with
   `jsonPayload.method="POST"`, `jsonPayload.path="/v1/webhooks/app-store"` and `jsonPayload.status=200`.
   [Configure the notification URLs](https://developer.apple.com/help/app-store-connect/configure-in-app-purchase-settings/enter-server-urls-for-app-store-server-notifications/),
   [request and verify a test notification](https://developer.apple.com/documentation/appstoreservernotifications/enabling-app-store-server-notifications).

4. **Apply the spend notice.** In the owner's Terraform session, run `terraform -chdir=infra/gcp plan` and
   check that the log metric `ryft_notices` and policy 6 update in place. Apply the reviewed plan with
   `terraform -chdir=infra/gcp apply`. In Google Cloud Console, open **Logging → Logs-based Metrics** and inspect
   the `ryft_notices` filter for `meal photo spend high`. The current metric keeps its live label descriptor
   under D269. Check the first-look entry under **Monitoring → Alerting**.
   In Anthropic Console, check the workspace spend limit is at most $150.

5. **Add the demo tester and open the flags.** Use `adm` and `API` from **Feature flags**. Set `REVIEW_USER_ID`
   to the demo account UUID reported by its `GET /v1/me`. The tester PUT and DELETE each answer `204`.
   For the photo command, set up `as_smoke` with a fresh token as in
   [the beta gate's step 3](#the-beta-gate-warn-then-on-d238).

   ```bash
   adm -X PUT "$API/v1/admin/plus/sandbox-testers/${REVIEW_USER_ID}" \
     -d '{"reason":"App Review demo account"}'
   adm "$API/v1/admin/plus/sandbox-testers" | jq --arg id "$REVIEW_USER_ID" '.[] | select(.user_id == $id)'
   adm -X PUT "$API/v1/admin/flags/plus.enabled" -d '{"enabled":true,"rollout_pct":100}'
   # nutrition.recognition stays as scripts/beta_flags.py leaves it: privacy 2026-12-17 (D440) names no meal photos.
   adm "$API/v1/admin/flags" | jq '.[] | select(.key | IN("plus.enabled","nutrition.recognition","nutrition.diary_enabled"))'
   ```

   To remove a tester, run `adm -X DELETE "$API/v1/admin/plus/sandbox-testers/${TESTER_USER_ID}"` with that
   account's UUID and check it disappears from the list. Keep the demo account listed for App Review.

   Check the purchase rollout shows `enabled: true` and `rollout_pct: 100`. Privacy 2026-12-17, in force with
   D440, is the beta-scope text: it names neither meal photos nor the food diary, and the API refuses both
   under a 2026-12-17 grant. So `nutrition.recognition` and `nutrition.diary_enabled` are **not** opened to
   100 % here. A flag PUT without `allow_user_ids` empties that flag's allow-list. Opening either one needs a
   later privacy version that names it, and a decision of its own.

   ```bash
   unset TOKEN
   ```

   To close purchases, photo dispatch or push delivery, run the corresponding command and
   verify that flag reads `enabled: false`.

   ```bash
   adm -X PUT "$API/v1/admin/flags/plus.enabled" -d '{"enabled":false,"rollout_pct":100}'
   adm -X PUT "$API/v1/admin/flags/nutrition.recognition" -d '{"enabled":false,"rollout_pct":0}'
   adm -X PUT "$API/v1/admin/flags/push.enabled" -d '{"enabled":false,"rollout_pct":100}'
   ```

   A committed photo flag change takes effect on the next admission, claim or final check. As a hard stop, set
   `MEAL_PHOTO_MODEL_CALLS=off` in `deploy/run/config.env` and merge the config PR, then check an eligible new
   photo returns `503`. Turning `push.enabled` off stops the next server send check for already registered
   devices too.

6. **Check a real TestFlight run.** With a tester account outside the sandbox tester table, restart the app
   to refresh config and buy one Plus product. Check `GET /v1/me` shows `plus.environment: "sandbox"` and
   `plus.active: true`. Complete the current health-data and meal-photo consents on the same age-eligible account.
   If the photo rollout is still at 0 %, put this account on the photo flag's allow-list for the check.
   Log a meal from a photo and check it returns a draft in the app, then confirm it and check the meal in the diary.
   While privacy 2026-12-17 is in force (D440), skip the photo and diary part: that version names neither,
   so the API refuses both under its grant. The Plus purchase check above is the whole check then.

### App Store release cutover

**Before the merge of PR #346**, the owner creates the empty secret and grants the deployer access in
Terraform. Deploys fail closed until the secret can be read. In the owner's session, review the targeted
plan and apply it:

```bash
terraform -chdir=infra/gcp plan \
  -target='google_secret_manager_secret.this["plus-sandbox-cutover"]' \
  -target='google_secret_manager_secret_iam_binding.accessor["plus-sandbox-cutover"]' \
  -target=google_secret_manager_secret_iam_binding.plus_cutover_viewer
terraform -chdir=infra/gcp apply \
  -target='google_secret_manager_secret.this["plus-sandbox-cutover"]' \
  -target='google_secret_manager_secret_iam_binding.accessor["plus-sandbox-cutover"]' \
  -target=google_secret_manager_secret_iam_binding.plus_cutover_viewer
```

1. In a config PR, set `PLUS_SANDBOX=allowlist` in `deploy/run/config.env` and leave
   `PLUS_SANDBOX_CUTOVER=` empty. Merge and let `deploy.yml` roll out the API.
2. The allowlist revision must pass `make smoke-prod` in the deploy's rollout step. On that same serving
   revision, read `GET /v1/me` as an account outside the sandbox tester table with a still-valid bound sandbox
   purchase and check `plus.active: false`. Read it as an account with an active paid production purchase
   and check `plus.active: true` and `plus.environment: "production"`.
3. In a second commit, set `PLUS_SANDBOX_CUTOVER=<date>` with the date in `YYYY-MM-DD` format.
   Merge and wait for `deploy.yml` to finish successfully.
4. The owner sets `CUTOVER_DATE` to that committed date, writes it once, and checks the value read back.
   The secret has one enabled version from then on. Never disable or destroy that version.

   ```bash
   printf '%s' "$CUTOVER_DATE" | gcloud secrets versions add plus-sandbox-cutover --data-file=- --project=ryftlab-prod
   readback=$(python3 -I scripts/plus_cutover_state.py --read-persisted) && test "$readback" = "$CUTOVER_DATE"
   ```

5. Release the app on the App Store after the read-back check succeeds.

From then on, deploys and config reverts require `PLUS_SANDBOX=allowlist` and a nonempty committed marker.
Deploys and direct traffic rollbacks use the persisted date. During the interval between steps 3 and 4,
the date from the deployed config provides the rollback guard. Before a manual API rollback, set
`REV` to the ready target and `COMMITTED_CUTOVER` to the marker from the current deploy's config
(empty before step 3). Run the following in Bash with credentials allowed to read the cutover secret:

```bash
persisted=$(python3 -I scripts/plus_cutover_state.py --read-persisted) &&
  revision=$(gcloud run revisions describe "$REV" --region=europe-west1 --project=ryftlab-prod --format=json) &&
  python3 -I scripts/plus_rollback_guard.py "${persisted:-${COMMITTED_CUTOVER?set the current deploy marker}}" <<< "$revision"
```

After the command succeeds, move traffic to that revision using the
[rollback instructions](#deploy-roll-back-rotate). If it fails, leave traffic in place. Resolve the secret
read failure or choose a ready revision with literal `PLUS_SANDBOX=allowlist` and
`PLUS_SANDBOX_SCHEMA=testers`. Both values must be present exactly once after cutover.

### Notifications

Check the `App Store notification rejected` line and its `step` when the notices alert opens. The line is written
only when Apple's outer payload verified and an object inside it failed, so it is Apple's data meeting a wrong
configuration, never a stranger's request (a refusal of the outer payload is only counted,
`ryft_plus_rejected_total`). Compare the offered and retired product IDs with App Store Connect. Keep signed payloads in Apple's tools.
A 503 requests a retry. The daily reconcile covers missed production and sandbox deliveries. For a dead-lettered
processing event, inspect the API hold with `scripts/dlq.sh --project ryftlab-prod show api`. Its body carries the
internal notification row ID.

### Export on request

Run this statement for the account after verifying the requester's identity. It exports the purchase facts,
tokens, grants, links, sandbox tester reason and date, and retained notification history. The operator's
identity or key fingerprint is excluded from grants and the tester record.

```sql
-- plus account export
WITH account AS (SELECT '<user-id>'::uuid AS user_id),
purchases AS (SELECT p.* FROM plus_purchases p JOIN account a USING (user_id))
SELECT jsonb_build_object(
    'tokens', (SELECT coalesce(jsonb_agg(t), '[]'::jsonb) FROM plus_tokens t JOIN account a USING (user_id)),
    'purchases', (SELECT coalesce(jsonb_agg(p), '[]'::jsonb) FROM purchases p),
    'transactions', (SELECT coalesce(jsonb_agg(t), '[]'::jsonb) FROM plus_transactions t JOIN purchases p USING (original_id)),
    'renewals', (SELECT coalesce(jsonb_agg(r), '[]'::jsonb) FROM plus_renewals r JOIN purchases p USING (original_id)),
    'grants', (SELECT coalesce(jsonb_agg(jsonb_build_object('until_at', g.until_at, 'reason', g.reason, 'note', g.note,
                   'created_at', g.created_at, 'ended_at', g.ended_at, 'ended_reason', g.ended_reason)), '[]'::jsonb)
               FROM plus_grants g JOIN account a USING (user_id)),
    'links', (SELECT coalesce(jsonb_agg(l), '[]'::jsonb) FROM plus_links l JOIN account a USING (user_id)),
    'sandbox_testers', (SELECT coalesce(jsonb_agg(jsonb_build_object('reason', t.reason, 'added_at', t.added_at)), '[]'::jsonb)
                        FROM plus_sandbox_testers t JOIN account a USING (user_id)),
    'notifications', (SELECT coalesce(jsonb_agg(n), '[]'::jsonb) FROM plus_notifications n JOIN purchases p USING (original_id))
);
```
