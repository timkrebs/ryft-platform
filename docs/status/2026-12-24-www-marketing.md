## Marketing redirects to www (2026-12-24, D463)

- **PR.** `web/www-marketing`
- **Done.** Ten fixed 301s preserve the page and language. Hosting checks cover the exact
  destinations, legal documents, AASA and app fallbacks. Framer serves the bilingual landing pages.
- **Open.** Check the release after merge. No DNS or Terraform change.
- **Deploy.** Merge to main runs `deploy.yml`. Verify with
  `node web/scripts/check-hosting.mjs --base https://ryftlab.de` and
  `curl -fsSI https://www.ryftlab.de/de/beta`.
