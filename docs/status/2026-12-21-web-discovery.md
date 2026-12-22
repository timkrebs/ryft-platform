## Search and sharing on the public site (2026-12-21)

- **PR.** `web/ryft-discovery`
- **Done.** Both homes, About and Beta, plus Science, FAQ and Support share their page titles and descriptions with social cards. The homes identify the app and its publisher and link to a bilingual `/llms.txt`. The guide points to published pages in the sitemap. Beta availability still follows the existing switch and TestFlight URL.
- **Open.** Check public responses after release. Search engines and agents decide when to refresh their results.
- **Deploy.** The site job in `deploy.yml` publishes the static export on merge when `SITE_DEPLOY` is on. No new settings.
