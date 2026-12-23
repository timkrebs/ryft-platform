# The site's records (site.tf, C1, runbook step 10): empty adds nothing; the wizard's values become
# exactly their record sets; www is A (+TXT) or a CNAME, never both. Plan-only, mocked, with the
# mocks of dns.tftest.hcl. rrdatas is a list, so the literals are tolist([...]).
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

# See dns.tftest.hcl: with serve = true (gates.auto.tfvars) the mappings plan, and their status is mocked.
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
  site_apex_a                = []
  site_apex_txt              = ""
  site_www_a                 = []
  site_www_txt               = ""
  site_www_cname             = ""
  site_docs_cname            = ""
  site_legal_cname           = ""
  # The edge's phases are tests/edge.tftest.hcl; here off, whatever gates.auto.tfvars holds.
  edge = "off"
}

run "empty_adds_nothing" {
  command = plan

  assert {
    condition = (
      length(google_dns_record_set.site_apex_a) == 0 &&
      length(google_dns_record_set.site_www_a) == 0 &&
      length(google_dns_record_set.site_www_txt) == 0 &&
      length(google_dns_record_set.site_www_cname) == 0 &&
      length(google_dns_record_set.site_docs_cname) == 0 &&
      length(google_dns_record_set.site_legal_cname) == 0 &&
      length(google_dns_record_set.apex_txt.rrdatas) == 5
    )
    error_message = "with the variables empty, the site adds no record and the apex TXT set is the five of dns.tf"
  }
}

run "apex_and_www_by_a_records" {
  command = plan

  variables {
    site_apex_a   = ["199.36.158.100"]
    site_apex_txt = "hosting-site=ryftlab-site"
    site_www_a    = ["199.36.158.100"]
    site_www_txt  = "hosting-site=ryftlab-site"
  }

  assert {
    condition = (
      google_dns_record_set.site_apex_a[0].name == "ryftlab.de." &&
      google_dns_record_set.site_apex_a[0].type == "A" &&
      google_dns_record_set.site_apex_a[0].ttl == 300 &&
      google_dns_record_set.site_apex_a[0].rrdatas == tolist(["199.36.158.100"])
    )
    error_message = "the apex A set holds exactly the wizard's addresses"
  }

  assert {
    condition = (
      toset(google_dns_record_set.apex_txt.rrdatas) == toset([
        "\"NETORGFT21311797.onmicrosoft.com\"",
        "\"v=spf1 include:secureserver.net -all\"",
        "\"google-site-verification=example-only\"",
        "\"hosting-site=ryftlab-site\"",
        "\"apple-domain-verification=zPCryB0JfylW6C5m\"",
        "\"apple-domain-verification=WVHK9BZBbKZ4ukAF\"",
      ]) &&
      length(google_dns_record_set.apex_txt.rrdatas) == 6 &&
      google_dns_record_set.apex_txt.rrdatas[3] == "\"hosting-site=ryftlab-site\"" &&
      google_dns_record_set.apex_txt.rrdatas[4] == "\"apple-domain-verification=zPCryB0JfylW6C5m\"" &&
      google_dns_record_set.apex_txt.rrdatas[5] == "\"apple-domain-verification=WVHK9BZBbKZ4ukAF\""
    )
    error_message = "the apex hosting-site= value joins the one apex TXT set, quoted like the others"
  }

  assert {
    condition = (
      google_dns_record_set.site_www_a[0].name == "www.ryftlab.de." &&
      google_dns_record_set.site_www_a[0].type == "A" &&
      google_dns_record_set.site_www_a[0].rrdatas == tolist(["199.36.158.100"]) &&
      google_dns_record_set.site_www_txt[0].name == "www.ryftlab.de." &&
      google_dns_record_set.site_www_txt[0].type == "TXT" &&
      google_dns_record_set.site_www_txt[0].rrdatas == tolist(["\"hosting-site=ryftlab-site\""]) &&
      length(google_dns_record_set.site_www_cname) == 0
    )
    error_message = "www gets the wizard's A set and its own TXT, and no CNAME"
  }
}

run "www_by_cname" {
  command = plan

  variables {
    site_www_cname = "ryftlab-site.web.app"
  }

  assert {
    condition = (
      google_dns_record_set.site_www_cname[0].name == "www.ryftlab.de." &&
      google_dns_record_set.site_www_cname[0].type == "CNAME" &&
      google_dns_record_set.site_www_cname[0].rrdatas == tolist(["ryftlab-site.web.app."]) &&
      length(google_dns_record_set.site_www_a) == 0 &&
      length(google_dns_record_set.site_www_txt) == 0
    )
    error_message = "www's CNAME is fully qualified, and nothing else is at www"
  }
}

run "www_by_framer_cname" {
  command = plan

  variables {
    site_www_cname = "sites.framer.app"
  }

  assert {
    condition = (
      google_dns_record_set.site_www_cname[0].name == "www.ryftlab.de." &&
      google_dns_record_set.site_www_cname[0].type == "CNAME" &&
      google_dns_record_set.site_www_cname[0].ttl == 300 &&
      google_dns_record_set.site_www_cname[0].rrdatas == tolist(["sites.framer.app."]) &&
      length(google_dns_record_set.site_www_a) == 0 &&
      length(google_dns_record_set.site_www_txt) == 0
    )
    error_message = "www gets only Framer's CNAME with a TTL of 300 (D463)"
  }
}

run "www_by_framer_cname_with_trailing_dot" {
  command = plan

  variables {
    site_www_cname = "sites.framer.app."
  }

  assert {
    condition     = google_dns_record_set.site_www_cname[0].rrdatas == tolist(["sites.framer.app."])
    error_message = "Framer's CNAME target ends in exactly one dot"
  }
}

run "docs_by_cname" {
  command = plan

  variables {
    site_docs_cname = "ryftlab-docs.web.app"
  }

  assert {
    condition = (
      google_dns_record_set.site_docs_cname[0].name == "docs.ryftlab.de." &&
      google_dns_record_set.site_docs_cname[0].type == "CNAME" &&
      google_dns_record_set.site_docs_cname[0].ttl == 300 &&
      google_dns_record_set.site_docs_cname[0].rrdatas == tolist(["ryftlab-docs.web.app."])
    )
    error_message = "docs.ryftlab.de gets the science docs site's CNAME with a 300-second TTL"
  }
}

run "docs_by_cname_with_trailing_dot" {
  command = plan

  variables {
    site_docs_cname = "ryftlab-docs.web.app."
  }

  assert {
    condition     = google_dns_record_set.site_docs_cname[0].rrdatas == tolist(["ryftlab-docs.web.app."])
    error_message = "the docs CNAME target ends in exactly one dot"
  }
}

# legal.ryftlab.de (D462): the main site's CNAME, like docs.
run "legal_by_cname" {
  command = plan

  variables {
    site_legal_cname = "ryftlab-site.web.app"
  }

  assert {
    condition = (
      google_dns_record_set.site_legal_cname[0].name == "legal.ryftlab.de." &&
      google_dns_record_set.site_legal_cname[0].type == "CNAME" &&
      google_dns_record_set.site_legal_cname[0].ttl == 300 &&
      google_dns_record_set.site_legal_cname[0].rrdatas == tolist(["ryftlab-site.web.app."]) &&
      length(google_dns_record_set.site_docs_cname) == 0 &&
      length(google_dns_record_set.site_www_cname) == 0
    )
    error_message = "legal.ryftlab.de gets the main site's CNAME with a 300-second TTL, and nothing else is added"
  }
}

run "legal_by_cname_with_trailing_dot" {
  command = plan

  variables {
    site_legal_cname = "ryftlab-site.web.app."
  }

  assert {
    condition     = google_dns_record_set.site_legal_cname[0].rrdatas == tolist(["ryftlab-site.web.app."])
    error_message = "the legal CNAME target ends in exactly one dot"
  }
}

# The committed file sets the seven site variables once each and nothing else: no gate, no ID and no
# other value can ride along in the site's DNS PR.
run "site_file_sets_only_the_site_variables" {
  command = plan

  assert {
    condition = (
      length(regexall("(?m)^[a-z_]+\\s*=", file("${path.module}/site.auto.tfvars"))) == 7 &&
      alltrue([
        for k in ["site_apex_a", "site_apex_txt", "site_www_a", "site_www_txt", "site_www_cname", "site_docs_cname", "site_legal_cname"] :
        length(regexall("(?m)^${k}\\s*=", file("${path.module}/site.auto.tfvars"))) == 1
      ])
    )
    error_message = "site.auto.tfvars sets site_apex_a, site_apex_txt, site_www_a, site_www_txt, site_www_cname, site_docs_cname and site_legal_cname, once each, and nothing else"
  }

  assert {
    condition     = can(regex("(?m)^site_www_cname[ \\t]*=[ \\t]*\"sites\\.framer\\.app\"$", file("${path.module}/site.auto.tfvars")))
    error_message = "site.auto.tfvars points www.ryftlab.de at sites.framer.app without a trailing dot (D463)"
  }

  assert {
    condition     = can(regex("(?m)^site_docs_cname[ \\t]*=[ \\t]*\"ryftlab-docs\\.web\\.app\"$", file("${path.module}/site.auto.tfvars")))
    error_message = "site.auto.tfvars points docs.ryftlab.de at ryftlab-docs.web.app without a trailing dot"
  }

  assert {
    condition     = can(regex("(?m)^site_legal_cname[ \\t]*=[ \\t]*\"ryftlab-site\\.web\\.app\"$", file("${path.module}/site.auto.tfvars")))
    error_message = "site.auto.tfvars points legal.ryftlab.de at ryftlab-site.web.app (the main site, D462) without a trailing dot"
  }
}

run "rejects_a_legal_cname_to_another_host" {
  command = plan

  variables {
    site_legal_cname = "evil.example."
  }

  expect_failures = [var.site_legal_cname]
}

run "rejects_a_cname_next_to_a_records" {
  command = plan

  variables {
    site_www_a     = ["199.36.158.100"]
    site_www_cname = "ryftlab-site.web.app"
  }

  expect_failures = [var.site_www_cname]
}

run "rejects_a_docs_cname_to_another_host" {
  command = plan

  variables {
    site_docs_cname = "evil.example."
  }

  expect_failures = [var.site_docs_cname]
}

run "rejects_an_address_that_is_not_ipv4" {
  command = plan

  variables {
    site_apex_a = ["199.36.158.1000"]
  }

  expect_failures = [var.site_apex_a]
}

run "rejects_a_txt_value_without_its_prefix" {
  command = plan

  variables {
    site_apex_txt = "ryftlab-site"
  }

  expect_failures = [var.site_apex_txt]
}

run "rejects_a_cname_to_another_host" {
  command = plan

  variables {
    site_www_cname = "evil.example."
  }

  expect_failures = [var.site_www_cname]
}

run "rejects_another_framer_subdomain" {
  command = plan

  variables {
    site_www_cname = "evil.framer.app"
  }

  expect_failures = [var.site_www_cname]
}

run "rejects_a_prefixed_framer_target" {
  command = plan

  variables {
    site_www_cname = "xsites.framer.app"
  }

  expect_failures = [var.site_www_cname]
}

run "rejects_a_suffixed_framer_target" {
  command = plan

  variables {
    site_www_cname = "sites.framer.app.evil.example"
  }

  expect_failures = [var.site_www_cname]
}

run "rejects_the_framer_apex" {
  command = plan

  variables {
    site_www_cname = "framer.app"
  }

  expect_failures = [var.site_www_cname]
}

run "rejects_two_trailing_dots_on_the_framer_target" {
  command = plan

  variables {
    site_www_cname = "sites.framer.app.."
  }

  expect_failures = [var.site_www_cname]
}
