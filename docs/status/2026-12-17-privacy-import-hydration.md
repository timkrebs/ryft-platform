## A privacy draft for the training import and drinks by NFC tag, and the API check (2026-12-17)

- **PR.** #430, legal/privacy-import-hydration
- **Done.** A privacy draft in English and German (`web/content/legal/{en,de}/privacy/2026-12-22.mdx`, `status: draft`)
  that describes both features, with the owner's answers of 17 Dec. The API check is in
  `docs/work/2026-12-17-privacy-import-hydration/api-check.md`: the routes are deployed and pass their tests, but the
  policy in force (`2026-12-17`) names neither feature, so the server refuses the import and every hydration write
  with `403 consent_required`, also with the flag on. No policy version, flag, route or number changed.
  §8 and §9 say that a withdrawal erases the health data without a request, and that drinks and NFC tags are in the
  app's export, in the sentences the owner approved on 17 December at 22:45
  (`docs/work/2026-12-17-privacy-import-hydration/erasure-copy-for-approval.md`).
- **Open.** The owner reads the German change note: the approval gave that correction in English only. He also answers
  that file's section 5. The lawyer reviews the full text before the beta. The text describes things that have to ship before it is in force: the erasure of health data
  (#432), the app's export with drinks and tags, and the app deleting its list of Apple Health entries. An app release
  also has to carry `2026-12-22` in its own version lists. The live check with a test account was not run: this
  session may not call production.
- **Deploy.** Nothing to deploy by hand. The merge ships the site with the two draft pages, at `/privacy/2026-12-22`
  and `/de/privacy/2026-12-22` only (noindex, linked from nowhere). `/privacy` stays on `2026-12-17`.
