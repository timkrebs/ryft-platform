# Logs stay at Google, in the EU, for 14 days: what the privacy text promises (design 6, D224).
# Outside this bucket: _Required (audit logs, Google's fixed 400 days).
resource "google_logging_project_bucket_config" "ryft_logs" {
  project        = var.project_id
  location       = var.region
  bucket_id      = "ryft-logs"
  retention_days = 14
  description    = "Every log of ryftlab-prod, 14 days (infra/gcp)"
}

# The sink's exclusions: name => what it drops, in Logging's query language (lines are ANDed). What
# no sink takes is stored nowhere: _Default is off (checks.tf), and _Required takes audit logs only.
locals {
  # Always, whatever the edge's phase (D257, review S4).
  log_exclusions_always = {
    # Direct connections' OAuth callback: GET /v1/connect/<provider>/callback carries the state and the
    # provider's authorization code in its query. Every entry with that URL goes, whichever log it is
    # in: api's Cloud Run request log (every request with edge = off, its 5xx from built on) and the
    # load balancer's kept entries (a denial, a preview match). Both write requestUrl absolute (scheme,
    # host, path, query: https://api.ryftlab.de/..., or the run.app host), so the match is anchored to
    # exactly that path, a query or the end after it (review P2-1): a substring would let any probe
    # carrying ?x=/v1/connect/ drop its own denial or 5xx. http:// too, for a callback that reached the
    # redirect to HTTPS. RE2, written without a backslash ([?], not \?), so neither HCL nor the Logging
    # string unescapes it. The api's own access line (stdout, no query, no httpRequest field) still
    # records the request and its status, and the 5xx alert reads Cloud Run's request metrics, not this
    # log.
    "connect-callback" = {
      description = "Every request entry whose URL is a direct-connection callback, with its OAuth state and code (infra/gcp, D257)"
      query = join("\n", [
        "httpRequest.requestUrl=~\"^https?://[^/]+/v1/connect/[a-z0-9]+/callback([?]|$)\"",
      ])
    }
    # Drop Cloud Run and load balancer requests even for a refusal, a preview match or a 5xx.
    "connect-garmin-push" = {
      description = "Garmin delivery URLs contain a secret path segment (D453)"
      query       = "httpRequest.requestUrl=~\"^https?://[^/]+/connect/garmin/\""
    }
    "plus-unbind" = {
      description = "Request URLs for operator unbinds contain the App Store original transaction ID (D378)"
      query       = "httpRequest.requestUrl=~\"^https?://[^/]+/v1/admin/users/[^/?]+/plus/purchases/[^/?]+/unbind([?]|$)\""
    }
  }

  # The edge's (D242), from edge = built on. With them a client's IP address is stored only with a
  # request Cloud Armor denied or a preview rule flagged, or one that failed with a 5xx on api or
  # ingest (Cloud Run's request log, below), here for 14 days.
  log_exclusions_edge = {
    # The load balancer logs every request (sample 1.0, edge.tf) with the client's IP, the URL and the
    # user agent. Kept: Cloud Armor's denials (a WAF rule enforced, the rate rule's 429 and ban:
    # enforcedSecurityPolicy.outcome DENY) and preview matches (previewSecurityPolicy, present only when
    # a preview rule matched; outcome DENY for a deny rule). Everything else goes, the redirects to
    # the site and to HTTPS included.
    "lb-requests-unflagged" = {
      description = "The edge's request logs but Cloud Armor's denials and preview matches (infra/gcp, D242)"
      query = join("\n", [
        "resource.type=\"http_load_balancer\"",
        "NOT (jsonPayload.enforcedSecurityPolicy.outcome=\"DENY\" OR jsonPayload.previewSecurityPolicy.outcome=\"DENY\")",
      ])
    }

    # Cloud Run's own request log of api and ingest: every caller's IP, URL and user agent. Without
    # this exclusion an IP would be kept for every request to them. Kept: their 5xx, the only record
    # of a failure Cloud Run makes itself (a request timeout, no instance), which the services' access
    # line never sees and the 5xx alert's text sends you to (alerts.tf: httpRequest.status>=500). An
    # entry without a status is kept too (the comparison fails). scoring's and notify's request logs
    # stay whole: their callers are Pub/Sub's pushes, Google's addresses, and the event backlog alert
    # reads their 429s. The user's decision, 2026-11-19 (D242).
    "run-requests" = {
      description = "Cloud Run's request log of api and ingest below 5xx, with every caller's IP (infra/gcp, D242)"
      query = join("\n", [
        "logName=\"projects/${var.project_id}/logs/run.googleapis.com%2Frequests\"",
        "resource.labels.service_name=(\"api\" OR \"ingest\")",
        "httpRequest.status<500",
      ])
    }
  }
}

# Everything into ryft-logs (no inclusion filter) less the private URLs, and from edge = built on less
# the edge's two exclusions as well. The bucket is in this project, so the sink's writer identity
# needs no grant.
resource "google_logging_project_sink" "ryft_logs" {
  project                = var.project_id
  name                   = "ryft-logs"
  destination            = "logging.googleapis.com/projects/${var.project_id}/locations/${google_logging_project_bucket_config.ryft_logs.location}/buckets/${google_logging_project_bucket_config.ryft_logs.bucket_id}"
  description            = "Every log into the regional bucket ryft-logs (infra/gcp)"
  unique_writer_identity = true

  dynamic "exclusions" {
    for_each = merge(local.log_exclusions_always, local.edge_built ? local.log_exclusions_edge : {})

    content {
      name        = exclusions.key
      description = exclusions.value.description
      filter      = exclusions.value.query
    }
  }
}

# The global _Default sink (30 days, global bucket) is switched off by hand once, after apply 1, with
#   gcloud logging sinks update _Default --disabled --project=ryftlab-prod
# (runbook step 4). Not an import block: it would make every `terraform test` run import through the
# mocked provider, and a destroy of this root would delete the project's _Default sink. checks.tf warns
# on every plan while it is still on.
