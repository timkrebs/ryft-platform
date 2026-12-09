# Ryft science documentation

Run `npm run build:science-docs` in `web/` to build the standalone site into `out/science/docs/`. Run `npm run preview:science-docs` to serve the clean URLs at `http://localhost:4398`. A normal web build includes the same pages. Topic IDs correspond to the section anchors in `content/science/en.mdx`. Formulas, tables, model version and review date come from that file; the short reading guides live in `topics.mjs`.

The public host is `docs.ryftlab.de`. In the existing Firebase project `ryftlab-site`, provision the secondary Hosting site `ryftlab-docs`, attach the custom domain, and complete the DNS and certificate steps shown by Firebase. The checked-in Hosting configuration serves only the docs export. Once the domain is ready, set the repository variable `SCIENCE_DOCS_DEPLOY=on` and dispatch the existing site deployment workflow on main. The existing GCP and site deployment switches must also be on. The workflow publishes the docs before switching the main site's Science links to the custom domain.

Only the exact value `on` enables the guide. Otherwise the main site's Science links open `/science` and the reference omits the documentation link. Main-site Hosting excludes `science/docs/**` from every release. The reference keeps its section anchors, including `/science#sources`.

After turning the switch off, run `gh workflow run deploy.yml --ref main` to restore the public links. A push can skip the site deploy when `web/` has no changes. The secondary site's last release remains available at its own domain, unlinked and no longer checked; to take it down, the owner runs `firebase hosting:disable --site ryftlab-docs --project ryftlab-site` (web D32).
