# The Cloud DNS zone carries every record the Route 53 zone held (D214), with the same values and TTLs, plus
# later additions including Microsoft's selector1. Plan-only, mocked. rrdatas is a list, so the
# literals are tolist([...]): a list never equals a tuple.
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
  # A public value Loops issues (loops_dns.tf); the real one is a workspace variable only.
  loops_domain_verification = "loops-example-only"
  # The site's records (site.tf) are tested in site.tftest.hcl; empty here, whatever site.auto.tfvars holds.
  site_apex_a      = []
  site_apex_txt    = ""
  site_www_a       = []
  site_www_txt     = ""
  site_www_cname   = ""
  site_docs_cname  = ""
  site_legal_cname = ""
  # api. and ingest.'s records follow the edge (tests/edge.tftest.hcl); here off, whatever
  # gates.auto.tfvars holds.
  edge = "off"
}

run "zone_for_the_domain" {
  command = plan

  assert {
    condition = (
      google_dns_managed_zone.ryftlab_de.dns_name == "ryftlab.de." &&
      google_dns_managed_zone.ryftlab_de.visibility == "public" &&
      google_dns_managed_zone.ryftlab_de.dnssec_config[0].state == "off"
    )
    error_message = "the public zone ryftlab.de, DNSSEC off (no DS may appear at the parent)"
  }

  assert {
    condition = alltrue([
      for n in concat(
        [google_dns_record_set.caa.name, google_dns_record_set.mx.name, google_dns_record_set.apex_txt.name, google_dns_record_set.dmarc.name],
        [for r in google_dns_record_set.mail_cname : r.name],
        [for r in google_dns_record_set.mail_srv : r.name],
        [for r in google_dns_record_set.loops_dkim : r.name],
        [google_dns_record_set.loops_verification.name, google_dns_record_set.loops_envelope_mx.name, google_dns_record_set.loops_envelope_spf.name],
      ) : n == "ryftlab.de." || endswith(n, ".ryftlab.de.")
    ])
    error_message = "every record is in ryftlab.de, fully qualified"
  }

  assert {
    condition = alltrue(concat(
      [google_dns_record_set.caa.ttl == 3600, google_dns_record_set.mx.ttl == 3600, google_dns_record_set.apex_txt.ttl == 3600, google_dns_record_set.dmarc.ttl == 3600],
      [for r in google_dns_record_set.mail_cname : r.ttl == 3600],
      [for r in google_dns_record_set.mail_srv : r.ttl == 3600],
    ))
    error_message = "the TTLs of the Route 53 records (3600)"
  }
}

run "caa_set_at_the_apex" {
  command = plan

  assert {
    condition = (
      google_dns_record_set.caa.name == "ryftlab.de." &&
      google_dns_record_set.caa.type == "CAA" &&
      tolist(google_dns_record_set.caa.rrdatas) == tolist(["0 issue \"letsencrypt.org\"", "0 issue \"pki.goog\"", "0 issuewild \"letsencrypt.org\"", "0 issue \"sectigo.com\""]) &&
      length(google_dns_record_set.caa.rrdatas) == 4
    )
    error_message = "CAA: issue letsencrypt.org, pki.goog and sectigo.com (D461), issuewild letsencrypt.org, in that order, one set at the apex"
  }

  # D461: Sectigo issues per name for Framer; it never gets issuewild.
  assert {
    condition     = length([for v in google_dns_record_set.caa.rrdatas : v if strcontains(v, "issuewild") && strcontains(v, "sectigo")]) == 0
    error_message = "issuewild stays Let's Encrypt only (D461)"
  }

  # RFC 8659: a `*.` CAA set would answer for every name that does not exist.
  assert {
    condition     = length(regexall("(?m)^\\s*name\\s*=\\s*\"\\*\\.", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 0
    error_message = "no wildcard record set: the apex CAA set covers every name"
  }

  assert {
    condition     = length(regexall("(?m)^\\s*type\\s*=\\s*\"CAA\"", join("\n", [for f in fileset(path.module, "*.tf") : file("${path.module}/${f}")]))) == 1
    error_message = "exactly one CAA record set in the root"
  }
}

run "microsoft_365_mail" {
  command = plan

  assert {
    condition     = google_dns_record_set.mx.rrdatas == tolist(["0 ryftlab-de.mail.protection.outlook.com."])
    error_message = "MX points at the tenant's Exchange Online endpoint"
  }

  assert {
    condition = (
      toset(google_dns_record_set.apex_txt.rrdatas) == toset([
        "\"NETORGFT21311797.onmicrosoft.com\"",
        "\"v=spf1 include:secureserver.net -all\"",
        "\"google-site-verification=example-only\"",
        "\"apple-domain-verification=zPCryB0JfylW6C5m\"",
        "\"apple-domain-verification=WVHK9BZBbKZ4ukAF\"",
      ]) &&
      length(google_dns_record_set.apex_txt.rrdatas) == 5 &&
      google_dns_record_set.apex_txt.rrdatas[3] == "\"apple-domain-verification=zPCryB0JfylW6C5m\"" &&
      google_dns_record_set.apex_txt.rrdatas[4] == "\"apple-domain-verification=WVHK9BZBbKZ4ukAF\""
    )
    error_message = "the apex TXT set: the tenant's verification, the SPF (one quoted string each), Search Console's value, then Apple Business's two codes (www's first, then ryftlab.de's)"
  }

  assert {
    condition = (
      google_dns_record_set.dmarc.name == "_dmarc.ryftlab.de." &&
      google_dns_record_set.dmarc.type == "TXT" &&
      google_dns_record_set.dmarc.rrdatas == tolist(["\"v=DMARC1; p=quarantine; adkim=r; aspf=r; rua=mailto:dmarc_rua@onsecureserver.net;\""])
    )
    error_message = "DMARC quarantines with relaxed alignment and reports to GoDaddy's address"
  }

  assert {
    condition = (
      length(google_dns_record_set.mail_cname) == 7 &&
      alltrue([for r in google_dns_record_set.mail_cname : r.type == "CNAME"]) &&
      google_dns_record_set.mail_cname["autodiscover"].rrdatas == tolist(["autodiscover.outlook.com."]) &&
      google_dns_record_set.mail_cname["selector1._domainkey"].name == "selector1._domainkey.ryftlab.de." &&
      google_dns_record_set.mail_cname["selector1._domainkey"].rrdatas == tolist(["selector1-ryftlab-de._domainkey.netorgft21311797.d-v1.dkim.mail.microsoft."]) &&
      google_dns_record_set.mail_cname["selector2._domainkey"].name == "selector2._domainkey.ryftlab.de." &&
      google_dns_record_set.mail_cname["selector2._domainkey"].rrdatas == tolist(["selector2-ryftlab-de._domainkey.netorgft21311797.d-v1.dkim.mail.microsoft."]) &&
      google_dns_record_set.mail_cname["email"].rrdatas == tolist(["email.secureserver.net."]) &&
      google_dns_record_set.mail_cname["lyncdiscover"].rrdatas == tolist(["webdir.online.lync.com."]) &&
      google_dns_record_set.mail_cname["sip"].rrdatas == tolist(["sipdir.online.lync.com."]) &&
      google_dns_record_set.mail_cname["msoid"].rrdatas == tolist(["clientconfig.microsoftonline-p.net."])
    )
    error_message = "the seven mail CNAMEs must include both Microsoft DKIM selectors"
  }

  assert {
    condition = (
      length(google_dns_record_set.mail_srv) == 2 &&
      alltrue([for r in google_dns_record_set.mail_srv : r.type == "SRV"]) &&
      google_dns_record_set.mail_srv["_sip._tls"].name == "_sip._tls.ryftlab.de." &&
      google_dns_record_set.mail_srv["_sip._tls"].rrdatas == tolist(["100 1 443 sipdir.online.lync.com."]) &&
      google_dns_record_set.mail_srv["_sipfederationtls._tcp"].rrdatas == tolist(["100 1 5061 sipfed.online.lync.com."])
    )
    error_message = "the two SRV records as GoDaddy shows them"
  }
}

run "rejects_a_verification_value_without_its_prefix" {
  command = plan

  variables {
    google_site_verification = "abc123"
  }

  expect_failures = [var.google_site_verification]
}

# Loops sends list mail from mail.ryftlab.de (D460, loops_dns.tf): three DKIM CNAMEs at Amazon SES, the
# verification TXT, and MX and SPF for the bounce domain envelope.mail. All below mail., TTL 300.
run "loops_records_for_mail_subdomain" {
  command = plan

  assert {
    condition = (
      length(google_dns_record_set.loops_dkim) == 3 &&
      alltrue([for k, r in google_dns_record_set.loops_dkim : (
        r.name == "${k}._domainkey.mail.ryftlab.de." &&
        r.type == "CNAME" &&
        r.ttl == 300 &&
        r.rrdatas == tolist(["${k}.dkim.amazonses.com."])
      )]) &&
      toset(keys(google_dns_record_set.loops_dkim)) == toset([
        "74764f3nflomcga2dkrbdcdpz5wqtucb",
        "hwjk4q5js4wwgbyua4vztlg7vzqwyrjp",
        "nxhrnn7wlmemwh43jgbhwsiag2m63x7g",
      ])
    )
    error_message = "the three Loops DKIM CNAMEs: <token>._domainkey.mail.ryftlab.de. at <token>.dkim.amazonses.com., TTL 300"
  }

  assert {
    condition = (
      google_dns_record_set.loops_verification.name == "_loops-verification.mail.ryftlab.de." &&
      google_dns_record_set.loops_verification.type == "TXT" &&
      google_dns_record_set.loops_verification.ttl == 300 &&
      nonsensitive(google_dns_record_set.loops_verification.rrdatas == tolist(["\"loops-example-only\""]))
    )
    error_message = "Loops' verification TXT holds the workspace value as one quoted string"
  }

  assert {
    condition = (
      google_dns_record_set.loops_envelope_mx.name == "envelope.mail.ryftlab.de." &&
      google_dns_record_set.loops_envelope_mx.type == "MX" &&
      google_dns_record_set.loops_envelope_mx.ttl == 300 &&
      google_dns_record_set.loops_envelope_mx.rrdatas == tolist(["10 feedback-smtp.us-east-1.amazonses.com."]) &&
      google_dns_record_set.loops_envelope_spf.name == "envelope.mail.ryftlab.de." &&
      google_dns_record_set.loops_envelope_spf.type == "TXT" &&
      google_dns_record_set.loops_envelope_spf.ttl == 300 &&
      google_dns_record_set.loops_envelope_spf.rrdatas == tolist(["\"v=spf1 include:amazonses.com ~all\""])
    )
    error_message = "envelope.mail.ryftlab.de.: MX at SES us-east-1's feedback endpoint and the SES SPF, one quoted string"
  }

  # Nothing Loops adds sits at the apex or at _dmarc: those stay dns.tf's (Microsoft 365, D214).
  assert {
    condition = alltrue([
      for n in concat(
        [for r in google_dns_record_set.loops_dkim : r.name],
        [google_dns_record_set.loops_verification.name, google_dns_record_set.loops_envelope_mx.name, google_dns_record_set.loops_envelope_spf.name],
      ) : endswith(n, ".mail.ryftlab.de.")
    ])
    error_message = "every Loops record is below mail.ryftlab.de."
  }
}

# Cloud DNS holds one record set per name and type, and a CNAME allows no other type at its name. Every
# record set this root plans with known names (dns.tf, site.tf with every site variable set, the Loops
# file; the edge's authorization CNAMEs are _acme-challenge.api. and .ingest., read at apply) is
# collected here: no name and type twice, and no CNAME next to anything.
run "no_record_set_twice" {
  command = plan

  variables {
    site_apex_a      = ["199.36.158.100"]
    site_apex_txt    = "hosting-site=ryftlab-site"
    site_www_a       = ["199.36.158.100"]
    site_www_txt     = "hosting-site=ryftlab-site"
    site_docs_cname  = "ryftlab-docs.web.app"
    site_legal_cname = "ryftlab-site.web.app"
  }

  assert {
    condition = (
      length(google_dns_record_set.site_apex_a) == 1 &&
      length(google_dns_record_set.site_www_a) == 1 &&
      length(google_dns_record_set.site_www_txt) == 1 &&
      length(google_dns_record_set.site_docs_cname) == 1 &&
      length(google_dns_record_set.site_legal_cname) == 1
    )
    error_message = "the run plans the site's record sets, so they are part of the check"
  }

  assert {
    condition = length(distinct(concat(
      [for r in [google_dns_record_set.caa, google_dns_record_set.mx, google_dns_record_set.apex_txt, google_dns_record_set.dmarc] : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.mail_cname : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.mail_srv : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.host : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.site_apex_a : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.site_www_a : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.site_www_txt : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.site_www_cname : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.site_docs_cname : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.site_legal_cname : "${r.name} ${r.type}"],
      [for r in google_dns_record_set.loops_dkim : "${r.name} ${r.type}"],
      [for r in [google_dns_record_set.loops_verification, google_dns_record_set.loops_envelope_mx, google_dns_record_set.loops_envelope_spf] : "${r.name} ${r.type}"],
      ))) == (
      4 + length(google_dns_record_set.mail_cname) + length(google_dns_record_set.mail_srv) +
      length(google_dns_record_set.host) + 5 + length(google_dns_record_set.site_www_cname) +
      length(google_dns_record_set.loops_dkim) + 3
    )
    error_message = "a name and type appear twice among the zone's record sets"
  }

  # A CNAME's name holds nothing else: every CNAME name occurs once among all names.
  assert {
    condition = alltrue([
      for c in concat(
        [for r in google_dns_record_set.mail_cname : r.name],
        [for r in google_dns_record_set.site_docs_cname : r.name],
        [for r in google_dns_record_set.site_legal_cname : r.name],
        [for r in google_dns_record_set.loops_dkim : r.name],
        ) : length([
          for n in concat(
            [google_dns_record_set.caa.name, google_dns_record_set.mx.name, google_dns_record_set.apex_txt.name, google_dns_record_set.dmarc.name],
            [for r in google_dns_record_set.mail_cname : r.name],
            [for r in google_dns_record_set.mail_srv : r.name],
            [for r in google_dns_record_set.host : r.name],
            [for r in google_dns_record_set.site_apex_a : r.name],
            [for r in google_dns_record_set.site_www_a : r.name],
            [for r in google_dns_record_set.site_www_txt : r.name],
            [for r in google_dns_record_set.site_docs_cname : r.name],
            [for r in google_dns_record_set.site_legal_cname : r.name],
            [for r in google_dns_record_set.loops_dkim : r.name],
            [google_dns_record_set.loops_verification.name, google_dns_record_set.loops_envelope_mx.name, google_dns_record_set.loops_envelope_spf.name],
          ) : n if n == c
      ]) == 1
    ])
    error_message = "a CNAME shares its name with another record set"
  }
}

run "loops_verification_accepts_an_unquoted_value" {
  command = plan

  variables {
    loops_domain_verification = "Ab9.x_y=z:+/-"
  }

  assert {
    condition     = nonsensitive(google_dns_record_set.loops_verification.rrdatas == tolist(["\"Ab9.x_y=z:+/-\""]))
    error_message = "a value of the allowed characters is accepted and quoted once"
  }
}

run "loops_verification_rejects_outer_quotes" {
  command = plan

  variables {
    loops_domain_verification = "\"loops-example-only\""
  }

  expect_failures = [var.loops_domain_verification]
}

run "loops_verification_rejects_a_space" {
  command = plan

  variables {
    loops_domain_verification = "loops example only"
  }

  expect_failures = [var.loops_domain_verification]
}

run "loops_verification_rejects_a_short_value" {
  command = plan

  variables {
    loops_domain_verification = "abc12"
  }

  expect_failures = [var.loops_domain_verification]
}

run "loops_verification_rejects_empty" {
  command = plan

  variables {
    loops_domain_verification = ""
  }

  expect_failures = [var.loops_domain_verification]
}
