## German documents and bilingual site copy (2027-01-02, D440, D442, D465, D478)

- **PR.** web/de-en-notices
- **Done.** The owner approved the four current German translations and confirmed the provider,
  identification number status and dispute resolution statement. Publish the translations at their
  existing versions. Clarify retention, objections, the complaint channel and optional email signup on
  the website. Separate waitlist signup from invitations and account deletion from withdrawal. Put the
  scope and beta-end explanations outside the accepted documents. Update licences and app-link help.
- **Open.** The 2027-01-02 privacy texts are for review only. Before activating re-consent, reconcile
  other pending texts, check D442 erasure wording and app UI, retain the intended feature lists and
  review connection consent cutoffs. The 2026-12-31 review stays private. No change to policy history,
  smoke consent or rollout here. RFT-156 remains an internal language precedence question.
- **Deploy.** Merge to main runs deploy.yml including site and production smoke checks. Verify with
  `node web/scripts/check-hosting.mjs --base https://ryftlab.de --www https://www.ryftlab.de --policy-version 2026-12-17`.
  Check /de/privacy, /de/terms, /de/impressum, /de/support and /de/website-privacy for German content
  and reciprocal links. Review texts must be absent from the export and the sitemap.
