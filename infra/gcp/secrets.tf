# Secret Manager containers only (D222). The values are added by the user with
# `gcloud secrets versions add ... --data-file=...` (runbook step 5) and never pass through Terraform:
# there is no google_secret_manager_secret_version in this root (tests/guards.tftest.hcl). Cloud Run
# pins each secret by version number (deploy/run), never `latest`.
locals {
  # Secret ID => the only accounts that may read it (ticket B's table). Bound on the secret itself,
  # authoritatively for the role, never at project level.
  secret_accessors = {
    "db-password-api"     = ["ryft-api", "ryft-migrate"]
    "db-password-ingest"  = ["ryft-ingest", "ryft-migrate"]
    "db-password-scoring" = ["ryft-scoring", "ryft-migrate"]
    "db-password-notify"  = ["ryft-notify", "ryft-migrate"]
    "db-password-owner"   = ["ryft-migrate"]
    "supabase-secret-key" = ["ryft-api"]
    "admin-api-key"       = ["ryft-api"]
    "apple-key-p8"        = ["ryft-api"]
    "apns-key-p8"         = ["ryft-notify"]
    "data-key"            = ["ryft-api"]
    # The App Store Server API's in-app purchase key (RYFT Plus, D378), read as APPSTORE_KEY_P8.
    # Container only. The owner adds a version before the API template pins it.
    "appstore-key-p8" = ["ryft-api"]
    # Meal-photo recognition (D384), read as ANTHROPIC_API_KEY by api.
    # The owner creates the container and version 1 by gcloud, then adopts it once with
    # `terraform import` (OPERATIONS → Meal recognition from a photo → Before the merge).
    "anthropic-api-key" = ["ryft-api"]
    # PostHog's project API key, served to the app by GET /v1/config (D231). Its pin in deploy/run/api.yaml
    # comes after the first version: a revision that reads a missing version does not start.
    "posthog-project-key" = ["ryft-api"]
    # App Attest's token ring (D245, D247), read as APP_ATTEST_TOKEN_KEYS: 1 to 3 lines
    # `<kid>:<base64 of 32 bytes>`; the first signs (api), every line verifies (api and ingest). The value
    # never passes through Terraform (OPERATIONS -> GCP -> App Attest); deploy/run pins it from the warn flip on.
    "app-attest-token-key" = ["ryft-api", "ryft-ingest"]
    # D456: only api reads the credentials and confidential endpoints. The owner
    # supplies the versions. Pin all seven by number only in the activation PR.
    "connect-garmin-client-id"        = ["ryft-api"]
    "connect-garmin-client-secret"    = ["ryft-api"]
    "connect-garmin-authorize-url"    = ["ryft-api"]
    "connect-garmin-token-url"        = ["ryft-api"]
    "connect-garmin-user-id-url"      = ["ryft-api"]
    "connect-garmin-permissions-url"  = ["ryft-api"]
    "connect-garmin-registration-url" = ["ryft-api"]
    # The backfill request endpoints and the three limits from the provider agreement, read by api alone.
    # Empty containers. The owner adds the versions; deploy/run pins them by number afterwards.
    "connect-garmin-backfill-sleep-url"    = ["ryft-api"]
    "connect-garmin-backfill-hrv-url"      = ["ryft-api"]
    "connect-garmin-backfill-max-days"     = ["ryft-api"]
    "connect-garmin-backfill-max-age-days" = ["ryft-api"]
    "connect-garmin-backfill-spacing"      = ["ryft-api"]
    # D453: ingest's path segment (two version pins during rotation) and network list.
    # Empty containers. The owner adds versions and mirrors the ranges in garmin_push_cidrs.
    "connect-garmin-push-segment" = ["ryft-ingest"]
    "connect-garmin-push-cidrs"   = ["ryft-ingest"]
    # The dedicated Sentry EU server client key (D388), read as SENTRY_DSN by the four Go services.
    # Container only. The owner adds a version before enabling the Cloud Run pin.
    "sentry-dsn-server" = ["ryft-api", "ryft-ingest", "ryft-scoring", "ryft-notify"]
    # Production release marker (D418). The owner adds its only version at cutover.
    "plus-sandbox-cutover" = ["ryft-deployer"]
    # The waitlist's Microsoft Graph mail credentials (D450, docs/WAITLIST-DEPLOY.md step 1), read by api
    # alone as WAITLIST_TENANT_ID, WAITLIST_CLIENT_ID, WAITLIST_CLIENT_SECRET and WAITLIST_SENDER_OBJECT_ID.
    # Containers only. The owner adds each version; deploy/run/api.yaml pins them in a separate PR.
    "waitlist-tenant-id"        = ["ryft-api"]
    "waitlist-client-id"        = ["ryft-api"]
    "waitlist-client-secret"    = ["ryft-api"]
    "waitlist-sender-object-id" = ["ryft-api"]
  }

  # Retired secrets, on their way out (docs/OPERATIONS.md -> GCP, step 11.6). prevent_destroy on
  # google_secret_manager_secret.this stops a plain removal, so a retired secret first moves here, the
  # same container and binding without prevent_destroy (apply 1: 0 to add, change or destroy, 2 moved),
  # then its own PR deletes these blocks (apply 2: 2 to destroy). tests/guards.tftest.hcl pins the keys.
  retired_secret_accessors = {
    # Unread since D236: deploy/run pins it no more, and no serving revision read it on 2026-11-18.
    "otlp-token" = ["ryft-api", "ryft-ingest", "ryft-scoring", "ryft-notify"]
  }
}

resource "google_secret_manager_secret" "this" {
  for_each = local.secret_accessors

  project   = var.project_id
  secret_id = each.key

  # Delayed destruction (design 5.3): a destroyed version is disabled first and restorable for 30 days.
  version_destroy_ttl = "2592000s"

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }

  # The data key's container among them: deleting a secret deletes every version at once.
  lifecycle {
    prevent_destroy = true
  }
}

resource "google_secret_manager_secret_iam_binding" "accessor" {
  for_each = local.secret_accessors

  project   = var.project_id
  secret_id = google_secret_manager_secret.this[each.key].secret_id
  role      = "roles/secretmanager.secretAccessor"
  members   = [for a in each.value : local.member[a]]
}

resource "google_secret_manager_secret_iam_binding" "plus_cutover_viewer" {
  project   = var.project_id
  secret_id = google_secret_manager_secret.this["plus-sandbox-cutover"].secret_id
  role      = "roles/secretmanager.viewer"
  members   = [local.member["ryft-deployer"]]
}

# The retired secrets: the same arguments as above, so the move changes nothing; no prevent_destroy.
resource "google_secret_manager_secret" "retired" {
  for_each = local.retired_secret_accessors

  project   = var.project_id
  secret_id = each.key

  version_destroy_ttl = "2592000s"

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }
}

resource "google_secret_manager_secret_iam_binding" "retired" {
  for_each = local.retired_secret_accessors

  project   = var.project_id
  secret_id = google_secret_manager_secret.retired[each.key].secret_id
  role      = "roles/secretmanager.secretAccessor"
  members   = [for a in each.value : local.member[a]]
}

moved {
  from = google_secret_manager_secret.this["otlp-token"]
  to   = google_secret_manager_secret.retired["otlp-token"]
}

moved {
  from = google_secret_manager_secret_iam_binding.accessor["otlp-token"]
  to   = google_secret_manager_secret_iam_binding.retired["otlp-token"]
}
