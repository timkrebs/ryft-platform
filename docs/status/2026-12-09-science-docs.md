## Science documentation (2026-12-09)

- **PR.** #359 (`web/science-docs-r1`)
- **Done.** The script-free guide has 11 pages, including the overview, the topic index and nine articles from the versioned scoring reference. Main-site Hosting excludes the docs export on every release. The deploy step pins each artifact to its Hosting site. With docs enabled, it checks the custom domain’s overview, 404 and security policy before publishing the main site’s links. The score methods carry the wellness notice, and the FAQ and scoring reference explain the 455-day rescore.
- **Open.** Run Hosting e2e on a runner with loopback access and smoke on a machine with a container runtime. Provision the secondary Firebase Hosting site and its custom domain before enabling the release switch.
- **Deploy.** With the domain verified, the site deployment enabled and `SCIENCE_DOCS_DEPLOY=on`, run `gh workflow run deploy.yml --ref main`. After turning the switch off, run the same command to restore the links to `/science`.
