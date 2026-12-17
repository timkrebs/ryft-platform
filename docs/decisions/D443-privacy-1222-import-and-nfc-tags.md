## D443 — Privacy 2026-12-22 in force, with the training import and NFC tags (2026-12-17)

The owner decided on 2026-12-17 that the beta includes the training import and drinks by hand or NFC tag. Privacy
`2026-12-22` describes both and goes in force on or after 22 December 2026, when the owner merges #431. It widens the
beta scope of D433 and follows D440.

- **The text.** Version and effective date are 2026-12-22. English is published, German stays a draft (counsel,
  RFT-156). The text is #430's, word for word.
- **Legal basis.** Both features rest on explicit consent to health-data processing (Art. 9(2)(a) with Art. 6(1)(a)
  GDPR). Every account is asked to consent again.
- **Named for this version:** the training import, hydration, profile body (sex and weight), athlete status, RYFT Age with the
  heart-zone minutes, sex in Strain. **Not named:** the food diary, meal photos, direct connections, the coach brief, the
  decision log, the nutrition pilot, sex in coaching. `policy_in_force_test.go` pins each answer.
- **The flags** `train.import` and `hydration.enabled` go on only after the deploy, with
  `scripts/beta_flags.py --policy-in-force 2026-12-22 --apply`. The merge changes no flag.
- **Export (the owner, 2026-12-17).** Drinks and NFC tags are in the app's "Export my data", which calls
  `GET /v1/me/hydration-export`. The app release that does so ships before the merge.
- **Erasure after a withdrawal** is automatic from this version on (D442, #432). #432 is deployed before the merge.
- **Open before the merge.** §8, one list in §9, the homepage, the support pages and the app's confirmation still say
  that data stays until the user asks, or that a copy is on request. The owner approves the replacement sentences in
  `docs/work/2026-12-17-privacy-import-hydration/erasure-copy-for-approval.md`.
- **Rollback.** A version in force is not reverted; a wrong text is fixed by a newer one. Either feature is switched
  off by its flag. Pause grants before rolling the services back to 2026-12-17.
