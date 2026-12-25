# The site's records (C1, design 8, D233): ryftlab.de stays on Firebase Hosting in the project
# ryftlab-site. Framer serves the marketing site at www.ryftlab.de (CNAME sites.framer.app, D463).
# This zone owns the records. Framer's target and the Firebase wizard's values go into
# site.auto.tfvars (committed and reviewed, like gates.auto.tfvars) and apply 3 adds them. Public
# values. Every variable defaults to empty, and empty adds nothing, so the plan of this root doesn't
# change until site.auto.tfvars is filled in.
#
# The apex has no other A, AAAA or CNAME record (D215), as Firebase asks. The apex `hosting-site=`
# string joins the apex TXT set (dns.tf). For a rollback, www still accepts Firebase's A records
# (with their own `hosting-site=` TXT) or its CNAME. A CNAME can't share its name with anything else.
# docs.ryftlab.de points to a second Hosting site (ryftlab-docs, D431) with one CNAME. Firebase can
# issue the certificate over HTTP, so we omit its optional _acme-challenge TXT, which changes per issuance.
# legal.ryftlab.de (D462) points to the main site, ryftlab-site, with one CNAME in the same way.

variable "site_apex_a" {
  description = "The A records the Firebase wizard shows for ryftlab.de (runbook step 10). Empty: no apex A record"
  type        = list(string)
  default     = []

  validation {
    condition = alltrue([
      for ip in var.site_apex_a :
      can(regex("^(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])(\\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3}$", ip))
    ]) && length(distinct(var.site_apex_a)) == length(var.site_apex_a)
    error_message = "site_apex_a holds IPv4 addresses exactly as the wizard shows them (for example 199.36.158.100), each once."
  }
}

variable "site_apex_txt" {
  description = "The TXT value the Firebase wizard shows for ryftlab.de (hosting-site=<site id>). Empty: none"
  type        = string
  default     = ""

  validation {
    condition     = var.site_apex_txt == "" || can(regex("^hosting-site=[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$", var.site_apex_txt))
    error_message = "site_apex_txt is empty or the whole value the wizard shows: hosting-site=<site id>."
  }
}

variable "site_www_a" {
  description = "The A records the Firebase wizard shows for www.ryftlab.de. Empty when it shows a CNAME (site_www_cname)"
  type        = list(string)
  default     = []

  validation {
    condition = alltrue([
      for ip in var.site_www_a :
      can(regex("^(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])(\\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3}$", ip))
    ]) && length(distinct(var.site_www_a)) == length(var.site_www_a)
    error_message = "site_www_a holds IPv4 addresses exactly as the wizard shows them, each once."
  }
}

variable "site_www_txt" {
  description = "The TXT value the Firebase wizard shows for www.ryftlab.de (hosting-site=<site id>), with A records only"
  type        = string
  default     = ""

  validation {
    condition     = var.site_www_txt == "" || can(regex("^hosting-site=[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$", var.site_www_txt))
    error_message = "site_www_txt is empty or the whole value the wizard shows: hosting-site=<site id>."
  }
}

variable "site_www_cname" {
  description = "The CNAME target for www.ryftlab.de is Framer's sites.framer.app (D463) or Firebase's <site id>.web.app or <site id>.firebaseapp.com, with an optional trailing dot. Empty means no CNAME."
  type        = string
  default     = ""

  validation {
    condition = (
      var.site_www_cname == "" ||
      contains(["sites.framer.app", "sites.framer.app."], var.site_www_cname) ||
      can(regex("^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]\\.(web\\.app|firebaseapp\\.com)\\.?$", var.site_www_cname))
    )
    error_message = "Leave site_www_cname empty or use Framer's exact target sites.framer.app (D463), <site id>.web.app or <site id>.firebaseapp.com, with at most one trailing dot."
  }

  validation {
    condition     = var.site_www_cname == "" || (length(var.site_www_a) == 0 && var.site_www_txt == "")
    error_message = "www.ryftlab.de gets either the wizard's A records (and TXT) or its CNAME, never both: a CNAME can't share its name."
  }
}

variable "site_docs_cname" {
  description = "The CNAME target for docs.ryftlab.de, the Firebase Hosting site ryftlab-docs (<site id>.web.app). Empty: no docs record"
  type        = string
  default     = ""

  validation {
    condition     = var.site_docs_cname == "" || can(regex("^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]\\.(web\\.app|firebaseapp\\.com)\\.?$", var.site_docs_cname))
    error_message = "site_docs_cname is empty or the site's own name the wizard shows: <site id>.web.app (or .firebaseapp.com)."
  }
}

variable "site_legal_cname" {
  description = "The CNAME target for legal.ryftlab.de, the Firebase Hosting site ryftlab-site (<site id>.web.app, D462). Empty: no legal record"
  type        = string
  default     = ""

  validation {
    condition     = var.site_legal_cname == "" || can(regex("^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]\\.(web\\.app|firebaseapp\\.com)\\.?$", var.site_legal_cname))
    error_message = "site_legal_cname is empty or the site's own name the wizard shows: <site id>.web.app (or .firebaseapp.com)."
  }
}

resource "google_dns_record_set" "site_apex_a" {
  count = length(var.site_apex_a) > 0 ? 1 : 0

  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = google_dns_managed_zone.ryftlab_de.dns_name
  type         = "A"
  ttl          = 300
  rrdatas      = var.site_apex_a
}

resource "google_dns_record_set" "site_www_a" {
  count = length(var.site_www_a) > 0 ? 1 : 0

  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "www.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "A"
  ttl          = 300
  rrdatas      = var.site_www_a
}

resource "google_dns_record_set" "site_www_txt" {
  count = var.site_www_txt != "" ? 1 : 0

  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "www.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "TXT"
  ttl          = 300
  rrdatas      = ["\"${var.site_www_txt}\""]
}

resource "google_dns_record_set" "site_www_cname" {
  count = var.site_www_cname != "" ? 1 : 0

  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "www.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "CNAME"
  ttl          = 300
  rrdatas      = ["${trimsuffix(var.site_www_cname, ".")}."]
}

resource "google_dns_record_set" "site_docs_cname" {
  count = var.site_docs_cname != "" ? 1 : 0

  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "docs.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "CNAME"
  ttl          = 300
  rrdatas      = ["${trimsuffix(var.site_docs_cname, ".")}."]
}

resource "google_dns_record_set" "site_legal_cname" {
  count = var.site_legal_cname != "" ? 1 : 0

  project      = var.project_id
  managed_zone = google_dns_managed_zone.ryftlab_de.name
  name         = "legal.${google_dns_managed_zone.ryftlab_de.dns_name}"
  type         = "CNAME"
  ttl          = 300
  rrdatas      = ["${trimsuffix(var.site_legal_cname, ".")}."]
}
