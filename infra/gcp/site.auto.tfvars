# The site's DNS records (site.tf, runbook step 10). Committed on purpose: filling these in is a
# reviewed PR, then apply 3. HCP Terraform loads *.auto.tfvars in remote runs. Never set these as
# workspace variables: this file must stay the only place. Empty adds nothing.
#
# Copy the values from Firebase console -> Hosting -> Add custom domain, exactly as the wizard shows
# them ("Quick setup"). The apex: its A record(s) and its TXT. www: either its A record(s) and TXT, or
# its CNAME (then leave site_www_a and site_www_txt empty). If the wizard asks for anything else for
# the apex or www (an AAAA, an _acme-challenge TXT), stop. docs.ryftlab.de and legal.ryftlab.de get
# only their CNAMEs.

# ryftlab.de
site_apex_a   = ["199.36.158.100"]
site_apex_txt = "hosting-site=ryftlab-site"

# www.ryftlab.de is Framer's marketing site (D463)
site_www_a     = []
site_www_txt   = ""
site_www_cname = "sites.framer.app"

# docs.ryftlab.de (D431)
site_docs_cname = "ryftlab-docs.web.app"

# legal.ryftlab.de (D462): the legal pages on the main site, ryftlab-site
site_legal_cname = "ryftlab-site.web.app"
