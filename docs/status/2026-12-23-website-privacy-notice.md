## 2026-12-23 — Website privacy notice for www.ryftlab.de (D465)

- **PR.** #475 (`legal/website-privacy-notice`).
- **Done.** A separate notice for the Framer site, served from the apex: `https://ryftlab.de/website-privacy`
  and `https://ryftlab.de/de/website-privacy`, both published, effective 2026-12-23. The owner's answers of
  23 Dec are in both languages (GA4 14 months, "Cookie settings", consent for the lists, safeguards for Loops
  and Amazon SES, replies to support@ryftlab.de). The app's policy, `PRIVACY_POLICY_VERSION` and the
  versioned legal files are unchanged.
- **Open.** The German page still shows the `TODO(user)` on which language version is binding (RFT-156,
  the lawyer).
- **Deploy.** The merge deploys the site (`deploy.yml`'s `site` job, `SITE_DEPLOY=on`); no service rolls.
  Nothing to run by hand.
