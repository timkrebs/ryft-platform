# Who may do what: the accounts, the secret accessors, the deployer, the GitHub pool. Plan-only, mocked.
mock_provider "google" {
  mock_data "google_logging_sink" {
    defaults = {
      disabled = true
    }
  }
}
mock_provider "google-beta" {}

override_data {
  target = data.google_project.this
  values = {
    number = "123456789012"
  }
}

# Cloud Run fills in a domain mapping's status only at apply, so with serve = true checks.tf's
# domain_mappings_ready is unknown in a plan, and an unknown check fails the run. Mocked as a Ready
# mapping with the one CNAME Cloud Run returns for a subdomain (dns.tf's records read it); the per-host
# fields nothing reads stay empty. In every test file: once gates.auto.tfvars says serve = true, every
# run without its own serve plans the mappings.
override_resource {
  target          = google_cloud_run_domain_mapping.host
  override_during = plan
  values = {
    status = [{
      conditions          = [{ type = "Ready", status = "True", reason = "", message = "" }]
      mapped_route_name   = ""
      observed_generation = 1
      resource_records    = [{ name = "", type = "CNAME", rrdata = "ghs.googlehosted.com." }]
    }]
  }
}

variables {
  garmin_push_cidrs          = ["192.0.2.0/24", "2001:db8::/32"]
  github_repository_id       = "100000001"
  github_repository_owner_id = "200000002"
  google_site_verification   = "google-site-verification=example-only"
  loops_domain_verification  = "loops-example-only"
  # The edge's phases are tests/edge.tftest.hcl; here off, whatever gates.auto.tfvars holds.
  edge = "off"
}

run "the_accounts" {
  command = plan

  assert {
    condition = toset(keys(google_service_account.this)) == toset([
      "ryft-api", "ryft-ingest", "ryft-scoring", "ryft-notify", "ryft-migrate", "ryft-push", "ryft-deployer", "ryft-smoke",
    ])
    error_message = "five runtime accounts, ryft-push, ryft-deployer and ryft-smoke (D286), nothing else (grafana-reader went with Grafana Cloud, D236)"
  }

  # The deployer bootstrap and the optional Cloud SQL client are the two project-level members.
  assert {
    condition = (
      length(regexall("(?m)^[^#\\n]*grafana", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 0 &&
      toset([for match in regexall("(?m)^\\s*resource\\s+\"google_project_iam_member\"\\s+\"([^\"]+)\"", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")])) : match[0]]) == toset(["deployer_run_developer", "nutrition_cloud_sql"])
    )
    error_message = "The only project-level member resources are the deployer bootstrap and the conditional Nutrition Cloud SQL client."
  }

  assert {
    condition     = alltrue([for a in google_service_account.this : a.project == "ryftlab-prod"])
    error_message = "every account lives in ryftlab-prod"
  }
}

# Ticket B's table, exactly: each secret's accessors, bound on the secret.
run "secret_accessors_exactly" {
  command = plan

  assert {
    condition = toset(keys(google_secret_manager_secret.this)) == toset([
      "db-password-api", "db-password-ingest", "db-password-scoring", "db-password-notify", "db-password-owner",
      "supabase-secret-key", "admin-api-key", "apple-key-p8", "apns-key-p8", "data-key",
      "posthog-project-key", "app-attest-token-key", "connect-garmin-client-id", "connect-garmin-client-secret", "appstore-key-p8",
      "anthropic-api-key", "sentry-dsn-server", "plus-sandbox-cutover",
      "connect-garmin-push-segment", "connect-garmin-push-cidrs",
      "connect-garmin-authorize-url", "connect-garmin-token-url", "connect-garmin-user-id-url", "connect-garmin-permissions-url", "connect-garmin-registration-url",
      "connect-garmin-backfill-sleep-url", "connect-garmin-backfill-hrv-url",
      "connect-garmin-backfill-max-days", "connect-garmin-backfill-max-age-days", "connect-garmin-backfill-spacing",
      "waitlist-tenant-id", "waitlist-client-id", "waitlist-client-secret", "waitlist-sender-object-id",
    ])
    error_message = "the 10 secret containers of ticket B still in use, posthog-project-key (D231), app-attest-token-key (D247), the seven Garmin api secrets (D456), the two Garmin backfill endpoints and three limits, appstore-key-p8 (D378), anthropic-api-key (D384), sentry-dsn-server (D388), plus-sandbox-cutover (D418), the two Garmin delivery secrets (D453) and the four waitlist mail containers (D450); otlp-token is retired (step 11.6)"
  }

  assert {
    condition = (
      toset(keys(google_secret_manager_secret_iam_binding.accessor)) == toset(keys(google_secret_manager_secret.this)) &&
      alltrue([
        for k, b in google_secret_manager_secret_iam_binding.accessor :
        b.role == "roles/secretmanager.secretAccessor" && b.secret_id == k
      ])
    )
    error_message = "one accessor binding per secret, on that secret"
  }

  assert {
    condition = alltrue([
      for s in ["api", "ingest", "scoring", "notify"] :
      google_secret_manager_secret_iam_binding.accessor["db-password-${s}"].members == toset([
        "serviceAccount:ryft-${s}@ryftlab-prod.iam.gserviceaccount.com",
        "serviceAccount:ryft-migrate@ryftlab-prod.iam.gserviceaccount.com",
      ])
    ])
    error_message = "a role's password: that service and migrate"
  }

  assert {
    condition     = google_secret_manager_secret_iam_binding.accessor["db-password-owner"].members == toset(["serviceAccount:ryft-migrate@ryftlab-prod.iam.gserviceaccount.com"])
    error_message = "the owner's password: migrate only"
  }

  assert {
    condition = alltrue([
      for s in [
        "supabase-secret-key", "admin-api-key", "apple-key-p8", "data-key", "posthog-project-key", "connect-garmin-client-id", "connect-garmin-client-secret", "appstore-key-p8", "anthropic-api-key",
        "connect-garmin-authorize-url", "connect-garmin-token-url", "connect-garmin-user-id-url", "connect-garmin-permissions-url", "connect-garmin-registration-url",
        "connect-garmin-backfill-sleep-url", "connect-garmin-backfill-hrv-url",
        "connect-garmin-backfill-max-days", "connect-garmin-backfill-max-age-days", "connect-garmin-backfill-spacing",
        "waitlist-tenant-id", "waitlist-client-id", "waitlist-client-secret", "waitlist-sender-object-id",
      ] :
      google_secret_manager_secret_iam_binding.accessor[s].members == toset(["serviceAccount:ryft-api@ryftlab-prod.iam.gserviceaccount.com"])
    ])
    error_message = "the Supabase secret key, ADMIN_API_KEY, the Apple key, the data key, the PostHog key, Garmin's credentials and five endpoints (D456), the App Store in-app purchase key (D378), the Anthropic key (D384) and the four waitlist mail secrets (D450) are for api only"
  }

  # The waitlist's mail credentials (D450): containers that keep prevent_destroy (`this`, not `retired`),
  # each with its own accessor binding for api alone (tests/guards.tftest.hcl keeps every value and
  # version out of this root).
  assert {
    condition = alltrue([
      for s in ["waitlist-tenant-id", "waitlist-client-id", "waitlist-client-secret", "waitlist-sender-object-id"] :
      google_secret_manager_secret.this[s].secret_id == s &&
      !contains(keys(google_secret_manager_secret.retired), s) &&
      google_secret_manager_secret_iam_binding.accessor[s].secret_id == s &&
      google_secret_manager_secret_iam_binding.accessor[s].role == "roles/secretmanager.secretAccessor" &&
      length(google_secret_manager_secret_iam_binding.accessor[s].members) == 1
    ])
    error_message = "the four waitlist mail secrets: containers with prevent_destroy (this), each with one accessor binding on itself, for api only"
  }

  assert {
    condition     = google_secret_manager_secret_iam_binding.accessor["apns-key-p8"].members == toset(["serviceAccount:ryft-notify@ryftlab-prod.iam.gserviceaccount.com"])
    error_message = "the APNs key: notify only"
  }

  assert {
    condition = alltrue([for k in ["connect-garmin-push-segment", "connect-garmin-push-cidrs"] :
      google_secret_manager_secret_iam_binding.accessor[k].members == toset(["serviceAccount:ryft-ingest@ryftlab-prod.iam.gserviceaccount.com"])
    ])
    error_message = "Ingest alone reads the Garmin delivery secrets."
  }

  # App Attest's token ring (D245, D247): api signs and verifies, ingest verifies. Nobody else, migrate
  # included; a container with prevent_destroy (`this`, not `retired`), so its versions survive a refactor.
  assert {
    condition = (
      google_secret_manager_secret_iam_binding.accessor["app-attest-token-key"].members == toset([
        "serviceAccount:ryft-api@ryftlab-prod.iam.gserviceaccount.com",
        "serviceAccount:ryft-ingest@ryftlab-prod.iam.gserviceaccount.com",
      ]) &&
      google_secret_manager_secret_iam_binding.accessor["app-attest-token-key"].role == "roles/secretmanager.secretAccessor" &&
      google_secret_manager_secret.this["app-attest-token-key"].secret_id == "app-attest-token-key" &&
      !contains(keys(google_secret_manager_secret.retired), "app-attest-token-key")
    )
    error_message = "the App Attest token ring: api and ingest only, bound on the secret, in the containers that keep prevent_destroy"
  }

  assert {
    condition = google_secret_manager_secret_iam_binding.accessor["sentry-dsn-server"].members == toset([
      for s in ["api", "ingest", "scoring", "notify"] :
      "serviceAccount:ryft-${s}@ryftlab-prod.iam.gserviceaccount.com"
    ])
    error_message = "the Sentry server DSN is readable by api, ingest, scoring and notify only"
  }

  # Retired (step 11.6, PR 1): the same container and binding as before the move, so the apply changes
  # nothing. PR 2 deletes them.
  assert {
    condition = (
      toset(keys(google_secret_manager_secret.retired)) == toset(["otlp-token"]) &&
      toset(keys(google_secret_manager_secret_iam_binding.retired)) == toset(["otlp-token"])
    )
    error_message = "one retired secret, otlp-token, with its binding"
  }

  assert {
    condition = (
      google_secret_manager_secret_iam_binding.retired["otlp-token"].role == "roles/secretmanager.secretAccessor" &&
      google_secret_manager_secret_iam_binding.retired["otlp-token"].secret_id == "otlp-token" &&
      google_secret_manager_secret_iam_binding.retired["otlp-token"].members == toset([
        "serviceAccount:ryft-api@ryftlab-prod.iam.gserviceaccount.com",
        "serviceAccount:ryft-ingest@ryftlab-prod.iam.gserviceaccount.com",
        "serviceAccount:ryft-scoring@ryftlab-prod.iam.gserviceaccount.com",
        "serviceAccount:ryft-notify@ryftlab-prod.iam.gserviceaccount.com",
      ])
    )
    error_message = "the retired OTLP token: the four services, not migrate, as before the move"
  }

  assert {
    condition = alltrue([
      for s in concat(values(google_secret_manager_secret.this), values(google_secret_manager_secret.retired)) :
      s.version_destroy_ttl == "2592000s" &&
      toset(flatten([for rep in s.replication : [for um in rep.user_managed : [for r in um.replicas : r.location]]])) == toset(["europe-west1"]) &&
      length(flatten([for rep in s.replication : [for um in rep.user_managed : um.replicas]])) == 1
    ])
    error_message = "every secret, retired ones included: delayed destruction of 30 days, one replica in europe-west1"
  }

  # Never at project level: the role appears in the whole root only in the per-secret bindings (the
  # accessor one and, until step 11.6's PR 2, the retired one), and no authoritative project IAM resource
  # exists (it would also wipe the bootstrap's bindings).
  assert {
    condition = (
      length(regexall("(?m)^[^#\\n]*secretmanager\\.secretAccessor", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 3 &&
      can(regex("(?m)^resource \"google_secret_manager_secret_iam_binding\" \"nutrition_etl_db\" \\{[^}]*role\\s*=\\s*\"roles/secretmanager\\.secretAccessor\"", file("${path.module}/nutrition.tf"))) &&
      length(regexall("(?m)^\\s*resource\\s+\"google_project_iam_(binding|policy)\"", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 0 &&
      length(regexall("(?m)^\\s*(resource|data)\\s+\"google_secret_manager_secret_iam_(member|policy)", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 0
    )
    error_message = "secretAccessor only on each secret, authoritatively; no project-level grant, no project IAM binding or policy"
  }

  assert {
    condition     = alltrue([for b in google_project_iam_member.deployer_run_developer : b.role != "roles/secretmanager.secretAccessor"])
    error_message = "no project-level secretAccessor"
  }

  assert {
    condition = (
      toset([
        for b in concat(values(google_secret_manager_secret_iam_binding.accessor), values(google_secret_manager_secret_iam_binding.retired), google_secret_manager_secret_iam_binding.nutrition_etl_db, [google_secret_manager_secret_iam_binding.plus_cutover_viewer]) :
        "${b.secret_id} ${b.role}" if contains(b.members, "serviceAccount:ryft-deployer@ryftlab-prod.iam.gserviceaccount.com")
      ]) == toset(["plus-sandbox-cutover roles/secretmanager.secretAccessor", "plus-sandbox-cutover roles/secretmanager.viewer"]) &&
      google_secret_manager_secret_iam_binding.accessor["plus-sandbox-cutover"].members == toset(["serviceAccount:ryft-deployer@ryftlab-prod.iam.gserviceaccount.com"]) &&
      google_secret_manager_secret_iam_binding.plus_cutover_viewer.members == toset(["serviceAccount:ryft-deployer@ryftlab-prod.iam.gserviceaccount.com"]) &&
      length(regexall("(?m)^[^#\n]*secretmanager\\.viewer", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 1
    )
    error_message = "the deployer alone has the two bindings for plus-sandbox-cutover and has no other Secret Manager bindings"
  }
}

# Every secret read and every token mint is logged: Secret Manager, the token exchange (STS) and the
# IAM credentials API (the deployer's access token after the exchange).
run "data_access_audit_logs" {
  command = plan

  assert {
    condition = (
      toset(keys(google_project_iam_audit_config.data_read)) == toset([
        "secretmanager.googleapis.com", "sts.googleapis.com", "iam.googleapis.com",
      ]) &&
      alltrue([
        for k, a in google_project_iam_audit_config.data_read :
        a.project == "ryftlab-prod" && a.service == k && [for c in a.audit_log_config : c.log_type] == ["DATA_READ"]
      ])
    )
    error_message = "Data Access audit logs (DATA_READ) for Secret Manager, STS and IAM credentials, nothing else"
  }

  assert {
    condition     = length(regexall("(?m)^\\s*resource\\s+\"google_project_iam_audit_config\"", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 1
    error_message = "one audit config resource (data_read)"
  }
}

# The deployer before apply 2: run.developer project-wide, because CI creates the services at step 8.
run "deployer_before_apply_2" {
  command = plan

  variables {
    serve = false
  }

  assert {
    condition = (
      length(google_project_iam_member.deployer_run_developer) == 1 &&
      google_project_iam_member.deployer_run_developer[0].role == "roles/run.developer" &&
      google_project_iam_member.deployer_run_developer[0].member == "serviceAccount:ryft-deployer@ryftlab-prod.iam.gserviceaccount.com" &&
      length(google_cloud_run_v2_service_iam_member.deployer_run_developer) == 0 &&
      length(google_cloud_run_v2_job_iam_member.deployer_run_developer) == 0
    )
    error_message = "before apply 2 the deployer's one project role is run.developer"
  }

  assert {
    condition = toset(concat(
      [for b in google_project_iam_member.deployer_run_developer : b.role],
      [for b in google_cloud_run_v2_service_iam_member.deployer_run_developer : b.role],
      [for b in google_cloud_run_v2_job_iam_member.deployer_run_developer : b.role],
      [for b in google_service_account_iam_member.deployer_act_as : b.role],
      [google_artifact_registry_repository_iam_member.deployer_writer.role],
      [google_secret_manager_secret_iam_binding.accessor["plus-sandbox-cutover"].role, google_secret_manager_secret_iam_binding.plus_cutover_viewer.role],
    )) == toset(["roles/run.developer", "roles/iam.serviceAccountUser", "roles/artifactregistry.writer", "roles/secretmanager.secretAccessor", "roles/secretmanager.viewer"])
    error_message = "the deployer holds exactly run.developer, serviceAccountUser (runtime accounts), artifactregistry.writer and the two roles on plus-sandbox-cutover"
  }
}

# From apply 2 on, run.developer only on the four services and the job (tests/gates.tftest.hcl pins
# the project-wide binding gone). The roles below hold either way, the fallback PR included.
run "deployer_holds_no_iam_admin_role" {
  command = plan

  variables {
    serve = true
  }

  assert {
    condition = (
      length(google_cloud_run_v2_service_iam_member.deployer_run_developer) == 4 &&
      length(google_cloud_run_v2_job_iam_member.deployer_run_developer) == 1 &&
      alltrue(concat(
        [for b in google_cloud_run_v2_service_iam_member.deployer_run_developer : b.role == "roles/run.developer"],
        [for b in google_cloud_run_v2_job_iam_member.deployer_run_developer : b.role == "roles/run.developer"],
      ))
    )
    error_message = "after apply 2 the deployer's run.developer is on the four services and the job"
  }

  assert {
    condition = (
      toset([for b in google_service_account_iam_member.deployer_act_as : b.service_account_id]) == toset([
        for s in ["api", "ingest", "scoring", "notify", "migrate"] : "projects/ryftlab-prod/serviceAccounts/ryft-${s}@ryftlab-prod.iam.gserviceaccount.com"
      ]) &&
      alltrue([
        for b in google_service_account_iam_member.deployer_act_as :
        b.role == "roles/iam.serviceAccountUser" && b.member == "serviceAccount:ryft-deployer@ryftlab-prod.iam.gserviceaccount.com"
      ])
    )
    error_message = "actAs on the five runtime accounts, never on ryft-push"
  }

  assert {
    condition = (
      google_artifact_registry_repository_iam_member.deployer_writer.role == "roles/artifactregistry.writer" &&
      google_artifact_registry_repository_iam_member.deployer_writer.repository == "ryft" &&
      google_artifact_registry_repository_iam_member.deployer_writer.member == "serviceAccount:ryft-deployer@ryftlab-prod.iam.gserviceaccount.com"
    )
    error_message = "the deployer writes to the one repository"
  }

  # Every role the deployer holds, collected from every binding that names it.
  assert {
    condition = toset(concat(
      [for b in google_project_iam_member.deployer_run_developer : b.role],
      [for b in google_cloud_run_v2_service_iam_member.deployer_run_developer : b.role],
      [for b in google_cloud_run_v2_job_iam_member.deployer_run_developer : b.role],
      [for b in google_service_account_iam_member.deployer_act_as : b.role],
      [google_artifact_registry_repository_iam_member.deployer_writer.role],
      [google_secret_manager_secret_iam_binding.accessor["plus-sandbox-cutover"].role, google_secret_manager_secret_iam_binding.plus_cutover_viewer.role],
    )) == toset(["roles/run.developer", "roles/iam.serviceAccountUser", "roles/artifactregistry.writer", "roles/secretmanager.secretAccessor", "roles/secretmanager.viewer"])
    error_message = "the deployer holds exactly run.developer, serviceAccountUser (runtime accounts), artifactregistry.writer and the two roles on plus-sandbox-cutover"
  }

  # Seven direct member references, including the ID token role on ryft-smoke (D286)
  # and the cutover viewer (D418). The cutover accessor uses the secret_accessors map.
  assert {
    condition     = length(regexall("(?m)^[^#\\n]*member\\[\"ryft-deployer\"\\]", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 7
    error_message = "the deployer's member appears directly in exactly seven bindings (run.developer project-wide, on the services, on the job; actAs; the repository; ID tokens of ryft-smoke; cutover viewer)"
  }

  assert {
    condition = !anytrue([
      for r in concat(
        [for b in google_project_iam_member.deployer_run_developer : b.role],
        [for b in google_cloud_run_v2_service_iam_member.deployer_run_developer : b.role],
        [for b in google_cloud_run_v2_job_iam_member.deployer_run_developer : b.role],
        [for b in google_service_account_iam_member.deployer_act_as : b.role],
        [google_artifact_registry_repository_iam_member.deployer_writer.role],
        [google_secret_manager_secret_iam_binding.accessor["plus-sandbox-cutover"].role, google_secret_manager_secret_iam_binding.plus_cutover_viewer.role],
      ) : can(regex("(?i)admin|owner|editor|iam\\.securityReviewer|tokenCreator|workloadIdentityUser|run\\.invoker", r))
    ])
    error_message = "no admin, owner, editor, token or invoker role for the deployer"
  }
}

run "wif_condition_by_ids" {
  command = plan

  assert {
    condition = google_iam_workload_identity_pool_provider.github.attribute_condition == join(" && ", [
      "assertion.repository_id == '100000001'",
      "assertion.repository_owner_id == '200000002'",
      "assertion.ref == 'refs/heads/main'",
      "assertion.event_name in ['push', 'workflow_dispatch']",
      "assertion.environment in ['deploy', 'site']",
      "assertion.job_workflow_ref == 'timkrebs/ryft-platform/.github/workflows/deploy.yml@refs/heads/main'",
      "assertion.runner_environment == 'github-hosted'",
    ])
    error_message = "the condition names repository_id, repository_owner_id, ref, event_name, the environments deploy and site, job_workflow_ref (by ID) and a GitHub-hosted runner"
  }

  # D233's split: exactly two environments, each its own principal set; nothing binds the repository's whole set.
  assert {
    condition = (
      length(regexall("assertion\\.environment", google_iam_workload_identity_pool_provider.github.attribute_condition)) == 1 &&
      google_iam_workload_identity_pool_provider.github.attribute_mapping["attribute.environment"] == "assertion.environment" &&
      length(regexall("attribute\\.repository_id/", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 0
    )
    error_message = "the condition admits the environments once, the mapping carries environment, and no .tf file names the repository's principal set (attribute.repository_id/…)"
  }

  assert {
    condition = (
      !strcontains(google_iam_workload_identity_pool_provider.github.attribute_condition, "assertion.repository ==") &&
      !strcontains(google_iam_workload_identity_pool_provider.github.attribute_condition, "assertion.repository_owner ==")
    )
    error_message = "no name-based repository or owner check: names can be re-registered"
  }

  assert {
    condition = (
      google_iam_workload_identity_pool.github.workload_identity_pool_id == "github" &&
      google_iam_workload_identity_pool_provider.github.workload_identity_pool_provider_id == "github-actions" &&
      google_iam_workload_identity_pool_provider.github.oidc[0].issuer_uri == "https://token.actions.githubusercontent.com" &&
      google_iam_workload_identity_pool_provider.github.attribute_mapping["attribute.repository_id"] == "assertion.repository_id" &&
      google_iam_workload_identity_pool_provider.github.attribute_mapping["google.subject"] == "assertion.sub"
    )
    error_message = "the pool github, the provider github-actions on GitHub's issuer, repository_id mapped"
  }

  assert {
    condition = (
      google_service_account_iam_member.deployer_workload_identity.service_account_id == "projects/ryftlab-prod/serviceAccounts/ryft-deployer@ryftlab-prod.iam.gserviceaccount.com" &&
      google_service_account_iam_member.deployer_workload_identity.role == "roles/iam.workloadIdentityUser" &&
      google_service_account_iam_member.deployer_workload_identity.member == "principalSet://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/github/attribute.environment/deploy"
    )
    error_message = "the deployer is usable by the GitHub pool's environment deploy only (not site, not the whole repository)"
  }

  # The one binding of this root that lets the pool become an account, replaced without a gap (create_before_destroy).
  assert {
    condition = (
      length(regexall("(?m)^[^#\\n]*roles/iam\\.workloadIdentityUser", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 1 &&
      length(regexall("resource \"google_service_account_iam_member\" \"deployer_workload_identity\" \\{[^}]*\\n\\s*lifecycle\\s*\\{\\s*create_before_destroy\\s*=\\s*true", file("${path.module}/wif.tf"))) == 1
    )
    error_message = "deployer_workload_identity is this root's only workloadIdentityUser binding, with its own lifecycle create_before_destroy = true (a deploy is never without its binding)"
  }

  # attribute.environment/deploy spans the pool, so it is only as narrow as the one provider's condition:
  # a second provider (another repository's deploy environment) would widen it (D233).
  assert {
    condition = (
      length(regexall("(?m)^resource \"google_iam_workload_identity_pool\" ", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 1 &&
      length(regexall("(?m)^resource \"google_iam_workload_identity_pool_provider\" ", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 1
    )
    error_message = "one pool and one provider in this root: a second provider would admit its own deploy environment into ryft-deployer's set"
  }

  assert {
    condition = (
      output.github_workload_identity_provider == "projects/123456789012/locations/global/workloadIdentityPools/github/providers/github-actions" &&
      output.deployer_email == "ryft-deployer@ryftlab-prod.iam.gserviceaccount.com" &&
      output.deployer_principal_set == google_service_account_iam_member.deployer_workload_identity.member &&
      output.site_principal_set == "principalSet://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/github/attribute.environment/site" &&
      output.site_principal_set != output.deployer_principal_set
    )
    error_message = "the outputs deploy.yml and step 10a use: the deploy set is the deployer's binding, the site set is another"
  }
}

run "rejects_a_repository_name_for_its_id" {
  command = plan

  variables {
    github_repository_id = "timkrebs/ryft-platform"
  }

  expect_failures = [var.github_repository_id]
}

run "rejects_an_owner_name_for_its_id" {
  command = plan

  variables {
    github_repository_owner_id = "timkrebs"
  }

  expect_failures = [var.github_repository_owner_id]
}
