## A privacy draft for the training import and the hydration sticker, and the API check (2026-12-17)

- **PR.** legal/privacy-import-hydration
- **Done.** A privacy draft in English and German (`web/content/legal/{en,de}/privacy/2027-01-02.mdx`, `status: draft`,
  the date is a placeholder) that describes both features as the code works today. Seven `[OWNER: …]` questions are
  open in each language. The API check is in `docs/work/2026-12-17-privacy-import-hydration/api-check.md`: the routes
  are deployed and pass their tests, but the policy in force (`2026-12-17`) names neither feature, so the server
  refuses the import and every hydration write with `403 consent_required`, also with the flag on. No policy
  version, flag, route or number changed.
- **Open.** The owner answers the questions and approves the wording, after the lawyer's review. A later PR puts the
  version in force and adds it to the server's lists (`trainImportPolicyVersions`, `hydrationPolicyVersions` and the
  others that must stay open). Before that, an app release has to carry the version in its own lists. The live check
  with a test account was not run: this session may not call production. The other gaps are in the API check.
- **Deploy.** Nothing to deploy by hand. The merge ships the site with the two draft pages, at `/privacy/2027-01-02`
  and `/de/privacy/2027-01-02` only (noindex, linked from nowhere). `/privacy` stays on `2026-12-17`.
