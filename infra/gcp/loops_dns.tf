# RYFT · Loops domain verification and delivery for mail.ryftlab.de
# Review alongside infra/gcp/dns.tf. The zone and project are already declared there.
# Set loops_domain_verification in HCP Terraform from the Loops domain records UI.
# No apex, Microsoft 365 or DMARC records are modified.
variable "loops_domain_verification" {
  type        = string
  description = "Public TXT value from Loops for _loops-verification.mail, without outer quotes"
  sensitive   = true
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9._=:+/-]{6,255}$", var.loops_domain_verification))
    error_message = "Supply the single unquoted verification value shown by Loops."
  }
}

resource "google_dns_record_set" "loops_dkim" {
  for_each = toset([
    "74764f3nflomcga2dkrbdcdpz5wqtucb",
    "hwjk4q5js4wwgbyua4vztlg7vzqwyrjp",
    "nxhrnn7wlmemwh43jgbhwsiag2m63x7g",
  ])
  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "${each.key}._domainkey.mail.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "CNAME"
  ttl          = 300
  rrdatas      = ["${each.key}.dkim.amazonses.com."]
}

resource "google_dns_record_set" "loops_verification" {
  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "_loops-verification.mail.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "TXT"
  ttl          = 300
  rrdatas      = [jsonencode(var.loops_domain_verification)]
}

resource "google_dns_record_set" "loops_envelope_mx" {
  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "envelope.mail.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "MX"
  ttl          = 300
  rrdatas      = ["10 feedback-smtp.us-east-1.amazonses.com."]
}

resource "google_dns_record_set" "loops_envelope_spf" {
  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "envelope.mail.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "TXT"
  ttl          = 300
  rrdatas      = [jsonencode("v=spf1 include:amazonses.com ~all")]
}
