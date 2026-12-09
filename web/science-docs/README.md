# Ryft science documentation

Run `npm run build:science-docs` in `web/` to build the standalone site into `out/science/docs/`. Run `npm run preview:science-docs` to serve the clean URLs at `http://localhost:4398`. A normal web build includes the same pages. Topic IDs correspond to the section anchors in `content/science/en.mdx`. Formulas, tables, model version and review date come from that file; the short reading guides live in `topics.mjs`.

The public host is `docs.ryftlab.de`. In the existing Firebase project `ryftlab-site`, provision the secondary Hosting site `ryftlab-docs`, attach the custom domain, and complete the DNS and certificate steps shown by Firebase. The checked-in Hosting configuration serves only the docs export. Once the domain is ready, set the repository variable `SCIENCE_DOCS_DEPLOY=on` and dispatch the existing site deployment workflow on main. The existing GCP and site deployment switches must also be on. The workflow publishes the docs before switching the main site's Science links to the custom domain.

With the switch unset, Science opens the same guide at `/science/docs/overview`. Existing links into the long-form reference, including `/science#sources`, continue to work.
