# D270: N2R runs in the existing API and tick. Only catalog imports need a separate job.
variable "nutrition_etl" {
  description = "Opt-in Nutrition ETL. An empty object creates the identities and secret container. Pin an image digest and a secret version to create the job."
  type = object({
    image_digest            = optional(string)
    database_secret_version = optional(number)
    schedule_enabled        = optional(bool, false)
    row_limit               = optional(number, 10000)
    full_import             = optional(bool, false)
    # D474 (RB4): an email when an ETL execution fails (policy RYFT · Nutrition ETL failed, alerts gate on). Off by
    # default: on, it is a ninth alert condition, above D441's cap of eight, so it waits for the owner's decision.
    failure_alert = optional(bool, false)
    # D474: the monthly catalog release of DE on a schedule, prepared and INACTIVE. On, it creates a Cloud Scheduler
    # job that is always created paused (paused = true below): a complete, stage-only run of the latest OFF revision
    # (--resolve-latest), compared with the catalog and validated; it never promotes (the owner does, OPERATIONS.md).
    # Unpausing it is the owner's decision in a reviewed change, not a variable.
    release_schedule = optional(bool, false)
    cloud_sql = optional(object({
      instance_connection_name = string
      database                 = string
      user                     = string
    }))
    # D474: the optional storage path for catalog extracts (Supabase Storage, a private bucket). `{}` creates only
    # the secret container and its accessor; a secret_version (and the project's region) puts the credential and the
    # storage settings on the job. Unset: no storage resources, the job reads OFF upstream as before.
    storage = optional(object({
      secret_version = optional(number)
      region         = optional(string)
      bucket         = optional(string, "catalog-extracts")
    }))
  })
  default = null

  validation {
    condition = var.nutrition_etl == null ? true : (
      (var.nutrition_etl.image_digest == null && var.nutrition_etl.database_secret_version == null && !var.nutrition_etl.schedule_enabled && !var.nutrition_etl.release_schedule) || (
        can(regex("^sha256:[a-f0-9]{64}$", var.nutrition_etl.image_digest)) &&
        try(var.nutrition_etl.database_secret_version >= 1 && floor(var.nutrition_etl.database_secret_version) == var.nutrition_etl.database_secret_version, false)
      )
    )
    error_message = "Set an immutable image_digest and a positive integer database_secret_version together before creating or scheduling the job."
  }

  validation {
    condition     = var.nutrition_etl == null ? true : var.nutrition_etl.row_limit >= 1 && var.nutrition_etl.row_limit <= 5000000 && floor(var.nutrition_etl.row_limit) == var.nutrition_etl.row_limit
    error_message = "The row_limit must be an integer from 1 to 5000000. Use full_import only after validating a bounded import."
  }

  # D474 (RB3): the scheduled run stays bounded. With full_import the default args are `--source all --full`, an
  # unbounded scan of every OFF market (not a write, but far beyond the job's 1800 s, retried once, every month). A
  # complete OFF run is an explicit execution per market (docs/OPERATIONS.md, Nutrition catalog).
  validation {
    condition     = var.nutrition_etl == null ? true : !(var.nutrition_etl.full_import && var.nutrition_etl.schedule_enabled)
    error_message = "full_import and schedule_enabled exclude each other: the monthly run is bounded (row_limit). Run a complete market as an explicit execution (docs/OPERATIONS.md, Nutrition catalog)."
  }

  validation {
    condition = try(var.nutrition_etl.cloud_sql, null) == null ? true : (
      can(regex("^${var.project_id}:[a-z0-9-]+:[a-z0-9][a-z0-9-]*$", var.nutrition_etl.cloud_sql.instance_connection_name)) &&
      can(regex("^[a-zA-Z0-9_-]+$", var.nutrition_etl.cloud_sql.database)) &&
      can(regex("^[a-zA-Z0-9_-]+$", var.nutrition_etl.cloud_sql.user))
    )
    error_message = "Cloud SQL requires an existing instance connection name in this project and a database and user name."
  }

  validation {
    condition = try(var.nutrition_etl.storage.secret_version, null) == null ? true : (
      try(var.nutrition_etl.storage.secret_version >= 1 && floor(var.nutrition_etl.storage.secret_version) == var.nutrition_etl.storage.secret_version, false) &&
      can(regex("^[a-z]{2}-[a-z]+-[0-9]$", var.nutrition_etl.storage.region)) &&
      can(regex("^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$", var.nutrition_etl.storage.bucket))
    )
    error_message = "Storage needs a positive integer secret_version, the Supabase project's region (for example eu-central-1) and a bucket name."
  }
}

locals {
  nutrition_etl_name = "nutrition-etl-job"
  nutrition_etl_identities = var.nutrition_etl == null ? {} : {
    runtime   = "ryft-nutrition-etl"
    scheduler = "ryft-nutrition-schedule"
  }
  nutrition_etl_job       = try(var.nutrition_etl.image_digest, null) != null
  nutrition_etl_cloud_sql = try(var.nutrition_etl.cloud_sql, null)
  nutrition_etl_sa        = { for k, a in google_service_account.nutrition_etl : k => "${a.account_id}@${a.project}.iam.gserviceaccount.com" }
  nutrition_etl_storage   = try(var.nutrition_etl.storage, null)
  # The failure alert (alerts.tf) exists only with the job, the alerting gate and the owner's opt-in.
  nutrition_etl_failure_alert = local.nutrition_etl_job && try(var.nutrition_etl.failure_alert, false)
  # The scheduled release (D474): only with the job and the opt-in, and then always paused.
  nutrition_release_schedule = local.nutrition_etl_job && try(var.nutrition_etl.release_schedule, false)
  nutrition_release_args = [
    "--source", "off", "--market", "DE", "--full", "--write", "--stage-only", "--resolve-latest",
  ]

  # The job reads storage only with a pinned credential version; until then RYFT_ETL_STORAGE is unset (off).
  nutrition_etl_storage_env = try(local.nutrition_etl_storage.secret_version, null) == null ? {} : {
    RYFT_ETL_STORAGE        = "supabase"
    RYFT_ETL_STORAGE_REGION = local.nutrition_etl_storage.region
    RYFT_ETL_STORAGE_BUCKET = local.nutrition_etl_storage.bucket
  }
}

resource "google_service_account" "nutrition_etl" {
  for_each = local.nutrition_etl_identities

  project      = var.project_id
  account_id   = each.value
  display_name = "RYFT Nutrition ETL ${each.key}"
}

resource "google_secret_manager_secret" "nutrition_etl_db" {
  count = var.nutrition_etl != null ? 1 : 0

  project             = var.project_id
  secret_id           = "nutrition-etl-db"
  version_destroy_ttl = "2592000s"

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }

  lifecycle {
    prevent_destroy = true
  }
}

resource "google_secret_manager_secret_iam_binding" "nutrition_etl_db" {
  count = var.nutrition_etl != null ? 1 : 0

  project   = var.project_id
  secret_id = google_secret_manager_secret.nutrition_etl_db[0].secret_id
  role      = "roles/secretmanager.secretAccessor"
  members   = ["serviceAccount:${local.nutrition_etl_sa["runtime"]}"]
}

# D474: Supabase Storage's S3 access key pair, as JSON {"access_key_id": …, "secret_access_key": …}. No
# database, no Auth, but project-wide within Storage (every bucket, bypassing Storage RLS): Storage on this
# project holds no personal data. The value and its rotation are the owner's (OPERATIONS.md, Nutrition catalog).
resource "google_secret_manager_secret" "nutrition_etl_storage" {
  count = local.nutrition_etl_storage != null ? 1 : 0

  project             = var.project_id
  secret_id           = "nutrition-etl-storage"
  version_destroy_ttl = "2592000s"

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }

  lifecycle {
    prevent_destroy = true
  }
}

resource "google_secret_manager_secret_iam_binding" "nutrition_etl_storage" {
  count = local.nutrition_etl_storage != null ? 1 : 0

  project   = var.project_id
  secret_id = google_secret_manager_secret.nutrition_etl_storage[0].secret_id
  role      = "roles/secretmanager.secretAccessor"
  members   = ["serviceAccount:${local.nutrition_etl_sa["runtime"]}"]
}

resource "google_project_service" "nutrition_cloud_sql" {
  count = local.nutrition_etl_cloud_sql != null ? 1 : 0

  project            = var.project_id
  service            = "sqladmin.googleapis.com"
  disable_on_destroy = false
}

resource "google_project_iam_member" "nutrition_cloud_sql" {
  count = local.nutrition_etl_cloud_sql != null ? 1 : 0

  project = var.project_id
  role    = "roles/cloudsql.client"
  member  = "serviceAccount:${local.nutrition_etl_sa["runtime"]}"
}

resource "google_cloud_run_v2_job" "nutrition_etl" {
  count = local.nutrition_etl_job ? 1 : 0

  project             = var.project_id
  location            = var.region
  name                = local.nutrition_etl_name
  deletion_protection = true

  template {
    task_count  = 1
    parallelism = 1

    template {
      service_account       = local.nutrition_etl_sa["runtime"]
      execution_environment = "EXECUTION_ENVIRONMENT_GEN2"
      timeout               = "1800s"
      max_retries           = 1

      containers {
        image = "${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.ryft.repository_id}/${local.nutrition_etl_name}@${var.nutrition_etl.image_digest}"
        # D318: the default (and the scheduled) execution is a dry run. It prints each release's sha256 and counts and
        # writes nothing. The ETL refuses --write of an official USDA download without that dry run's digest
        # (--foundation-sha256, --sr-legacy-sha256), so a default --write would exit 1 and retry. A write is always an
        # explicit `gcloud run jobs execute ... --args=...` per source (--args replaces these defaults).
        args = concat(
          ["--source", "all"],
          var.nutrition_etl.full_import ? ["--full"] : ["--limit", tostring(var.nutrition_etl.row_limit)],
        )

        resources {
          limits = { cpu = "2", memory = "4Gi" }
        }

        env {
          name = local.nutrition_etl_cloud_sql == null ? "DATABASE_URL" : "PGPASSWORD"
          value_source {
            secret_key_ref {
              secret  = google_secret_manager_secret.nutrition_etl_db[0].secret_id
              version = tostring(var.nutrition_etl.database_secret_version)
            }
          }
        }

        dynamic "env" {
          for_each = local.nutrition_etl_cloud_sql == null ? {} : {
            INSTANCE_CONNECTION_NAME = local.nutrition_etl_cloud_sql.instance_connection_name
            PGDATABASE               = local.nutrition_etl_cloud_sql.database
            PGUSER                   = local.nutrition_etl_cloud_sql.user
          }
          content {
            name  = env.key
            value = env.value
          }
        }

        dynamic "env" {
          for_each = local.nutrition_etl_storage_env
          content {
            name  = env.key
            value = env.value
          }
        }

        dynamic "env" {
          for_each = length(local.nutrition_etl_storage_env) > 0 ? ["RYFT_ETL_STORAGE_CREDENTIALS"] : []
          content {
            name = env.value
            value_source {
              secret_key_ref {
                secret  = google_secret_manager_secret.nutrition_etl_storage[0].secret_id
                version = tostring(local.nutrition_etl_storage.secret_version)
              }
            }
          }
        }

        dynamic "volume_mounts" {
          for_each = local.nutrition_etl_cloud_sql[*]
          content {
            name       = "cloudsql"
            mount_path = "/cloudsql"
          }
        }
      }

      dynamic "volumes" {
        for_each = local.nutrition_etl_cloud_sql[*]
        content {
          name = "cloudsql"
          cloud_sql_instance {
            instances = [volumes.value.instance_connection_name]
          }
        }
      }
    }
  }

  depends_on = [
    google_project_service.keep["run.googleapis.com"],
    google_project_service.nutrition_cloud_sql,
    google_project_iam_member.nutrition_cloud_sql,
    google_secret_manager_secret_iam_binding.nutrition_etl_db,
    google_secret_manager_secret_iam_binding.nutrition_etl_storage,
  ]
}

# D474 (RB4): the job's failures, counted from its own log lines (no price at this volume, D236). The ETL prints one
# `ETL failed: <reason>` line on stderr for every refused or failed run (run_etl.main: the reason, never row data);
# an uncaught error starts with `Traceback`; a kill (out of memory, the task timeout) leaves only Cloud Run's own
# ERROR lines in the system log. One retried attempt counts too: a failure the retry recovered is still worth a look.
# No label (closed sets only, and none is needed). The policy that reads it is alerts.tf's nutrition_etl_failed.
resource "google_logging_metric" "nutrition_etl_failures" {
  count = local.nutrition_etl_job ? 1 : 0

  project     = var.project_id
  name        = "ryft_nutrition_etl_failures"
  description = "nutrition-etl-job's failed attempts: its ETL failed and Traceback lines and Cloud Run's ERROR system lines (infra/gcp, D474)"
  filter = join("\n", [
    "resource.type=\"cloud_run_job\"",
    "resource.labels.job_name=\"${local.nutrition_etl_name}\"",
    "((logName=\"projects/${var.project_id}/logs/run.googleapis.com%2Fstderr\" AND (textPayload=~\"^ETL failed: \" OR textPayload=~\"^Traceback \")) OR (logName=\"projects/${var.project_id}/logs/run.googleapis.com%2Fvarlog%2Fsystem\" AND severity>=ERROR))",
  ])

  metric_descriptor {
    metric_kind  = "DELTA"
    value_type   = "INT64"
    unit         = "1"
    display_name = "RYFT nutrition ETL failures"
  }
}

resource "google_cloud_run_v2_job_iam_member" "nutrition_scheduler" {
  count = local.nutrition_etl_job ? 1 : 0

  project  = var.project_id
  location = google_cloud_run_v2_job.nutrition_etl[0].location
  name     = google_cloud_run_v2_job.nutrition_etl[0].name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${local.nutrition_etl_sa["scheduler"]}"
}

# D318: the monthly run executes the job's default args, a dry run (no --write). It reports the current releases'
# sha256 and counts; it never writes. Writes are run by hand with the digest from a dry run.
resource "google_cloud_scheduler_job" "nutrition_etl" {
  count = local.nutrition_etl_job ? 1 : 0

  project          = var.project_id
  region           = var.region
  name             = local.nutrition_etl_name
  schedule         = "0 4 1 * *"
  time_zone        = "Etc/UTC"
  paused           = !var.nutrition_etl.schedule_enabled || !local.tick
  attempt_deadline = "60s"

  retry_config {
    retry_count = 0
  }

  http_target {
    http_method = "POST"
    uri         = "https://run.googleapis.com/v2/projects/${var.project_id}/locations/${var.region}/jobs/${google_cloud_run_v2_job.nutrition_etl[0].name}:run"
    oauth_token {
      service_account_email = local.nutrition_etl_sa["scheduler"]
      scope                 = "https://www.googleapis.com/auth/cloud-platform"
    }
  }

  depends_on = [google_cloud_run_v2_job_iam_member.nutrition_scheduler, google_project_service_identity.agent]
}

# D474: the catalog release of DE on a schedule, prepared but INACTIVE (paused = true, whatever the variables say).
# Monthly, a day after the bounded dry run: a complete comparison of the latest OFF revision with the catalog, staged
# and validated as a release with its comparison stored (--stage-only --resolve-latest). It never promotes: the owner
# reads the comparison and runs --promote (docs/OPERATIONS.md, Nutrition catalog). A release still waiting for that
# promote makes the run report `waiting` and end. The run's arguments and its 5400 s timeout are per-execution
# overrides, which need run.jobs.runWithOverrides (not in run.invoker) on this job only.
resource "google_cloud_run_v2_job_iam_member" "nutrition_release_scheduler" {
  count = local.nutrition_release_schedule ? 1 : 0

  project  = var.project_id
  location = google_cloud_run_v2_job.nutrition_etl[0].location
  name     = google_cloud_run_v2_job.nutrition_etl[0].name
  role     = "roles/run.jobsExecutorWithOverrides"
  member   = "serviceAccount:${local.nutrition_etl_sa["scheduler"]}"
}

resource "google_cloud_scheduler_job" "nutrition_release" {
  count = local.nutrition_release_schedule ? 1 : 0

  project          = var.project_id
  region           = var.region
  name             = "nutrition-release-de"
  description      = "Monthly stage-only OFF DE catalog release (D474). Paused: the owner unpauses it in a reviewed change."
  schedule         = "0 3 2 * *"
  time_zone        = "Etc/UTC"
  paused           = true
  attempt_deadline = "60s"

  retry_config {
    retry_count = 0
  }

  http_target {
    http_method = "POST"
    uri         = "https://run.googleapis.com/v2/projects/${var.project_id}/locations/${var.region}/jobs/${google_cloud_run_v2_job.nutrition_etl[0].name}:run"
    headers     = { "Content-Type" = "application/json" }
    body = base64encode(jsonencode({
      overrides = {
        containerOverrides = [{ args = local.nutrition_release_args }]
        timeout            = "5400s"
      }
    }))
    oauth_token {
      service_account_email = local.nutrition_etl_sa["scheduler"]
      scope                 = "https://www.googleapis.com/auth/cloud-platform"
    }
  }

  depends_on = [google_cloud_run_v2_job_iam_member.nutrition_release_scheduler, google_project_service_identity.agent]
}
