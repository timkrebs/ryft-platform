## D443 — Privacy 2026-12-23 in force, with the training import and NFC tags (2026-12-17)

Amended 2026-12-22 by D458: the version was `2026-12-22` and is now `2026-12-23`, which also holds the Garmin
connection (D455). `2026-12-22` was withdrawn before publication. The scope below is otherwise unchanged.

The owner decided on 2026-12-17 that the beta includes the training import and drinks by hand or NFC tag. Privacy
`2026-12-23` describes both and goes in force on the chain's date, by 2 January 2027, when the owner merges #431. It
widens the beta scope of D433 and follows D440.

- **The text.** Version and effective date are 2026-12-23. English is published, German stays a draft (counsel, RFT-156). The text is #430's, word for word.
- **Legal basis.** Both features rest on explicit consent to health-data processing (Art. 9(2)(a) with Art. 6(1)(a)
  GDPR). Every account is asked to consent again.
- **Named for this version:** the training import, hydration, profile body (sex and weight), athlete status, RYFT Age with the
  heart-zone minutes, sex in Strain, and the Garmin connection on its own list (D455). **Not named:** the food diary,
  meal photos, every other direct connection, the coach brief, the decision log, the nutrition pilot, sex in coaching.
  `policy_in_force_test.go` pins each answer.
- **The flags** `train.import` and `hydration.enabled` go on only after the deploy, with
  `scripts/beta_flags.py --policy-in-force 2026-12-23 --apply`. The merge changes no flag.
- **Export (the owner, 2026-12-17).** Drinks and NFC tags are in the app's "Export my data", which calls
  `GET /v1/me/hydration-export`. The app release that does so ships before the merge.
- **Erasure after a withdrawal** is automatic from this version on (D442, #432). #432 is deployed before the merge.
- **The erasure in words.** §8, §9, the homepage and the support pages say it in the sentences the owner approved on
  2026-12-17 at 22:45 (`docs/work/2026-12-17-privacy-import-hydration/erasure-copy-for-approval.md`).
- **Open before the merge.** The app's confirmation of a withdrawal still says that the scores stay. The owner also
  decides whether accounts that agreed only to `2026-12-17` keep the old rule (section 5 of that file).
- **Rollback.** A version in force is not reverted; a wrong text is fixed by a newer one. Either feature is switched
  off by its flag. Pause grants before rolling the services back to 2026-12-17.
