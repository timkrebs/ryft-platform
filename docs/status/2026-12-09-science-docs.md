## Science documentation (2026-12-09)

- **PR.** `web/science-docs`
- **Done.** The script-free guide has 11 pages, including the overview, the topic index and nine articles from the versioned scoring reference. Main-site Hosting excludes the docs export on every release. The deploy step checks the build against the current switch before publishing either site.
- **Open.** Provision the secondary Firebase Hosting site and its custom domain before enabling the release switch.
- **Deploy.** With the domain verified, the site deployment enabled and `SCIENCE_DOCS_DEPLOY=on`, run `gh workflow run deploy.yml --ref main`. After turning the switch off, run the same command to restore the links to `/science`.
