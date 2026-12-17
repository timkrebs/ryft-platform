## A privacy draft for the training import and drinks by NFC tag, and the API check (2026-12-17)

- **PR.** #430, legal/privacy-import-hydration
- **Done.** A privacy draft in English and German (`web/content/legal/{en,de}/privacy/2026-12-22.mdx`, `status: draft`)
  that describes both features, with the owner's answers of 17 Dec. The API check is in
  `docs/work/2026-12-17-privacy-import-hydration/api-check.md`: the routes are deployed and pass their tests, but the
  policy in force (`2026-12-17`) names neither feature, so the server refuses the import and every hydration write
  with `403 consent_required`, also with the flag on. No policy version, flag, route or number changed.
- **Open.** §9's question is answered: drinks and NFC tags are in the app's export. §8 and one list in §9 still say the
  opposite of the owner's two answers ("ask us to erase it", "on request"). The proposed sentences wait for his
  approval in `docs/work/2026-12-17-privacy-import-hydration/erasure-copy-for-approval.md`. The lawyer reviews the full
  text before the beta. The text describes things that have to ship before it is in force: the erasure of health data
  (#432), the app's export with drinks and tags, and the app deleting its list of Apple Health entries. An app release
  also has to carry `2026-12-22` in its own version lists. The live check with a test account was not run: this
  session may not call production.
- **Deploy.** Nothing to deploy by hand. The merge ships the site with the two draft pages, at `/privacy/2026-12-22`
  and `/de/privacy/2026-12-22` only (noindex, linked from nowhere). `/privacy` stays on `2026-12-17`.
