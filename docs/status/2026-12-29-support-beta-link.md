## Direct invitation link in Support (2026-12-29)

- **PR.** `web/support-beta-link` follows #514.
- **Done.** The Support invitation paragraph now links directly to the English beta page. The export test checks every anchor on the apex sitemap pages, including repeated destinations in the text. No wording, consent, app or redirect changes.
- **Open.** Confirm the live Support article and navigation both link directly to www.
- **Deploy.** Merge after green checks. The `site` job in `deploy.yml` publishes Hosting. Verify with `gh run watch RUN_ID --exit-status`.
