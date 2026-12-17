## Privacy 2026-12-22 prepared to go in force, with the training import and drinks by NFC tag (2026-12-17)

- **PR.** legal/publish-2026-12-22, a draft on top of #430. Not merged: the owner merges it on or after 22 December.
- **Done.** English 2026-12-22 is `published` with the effective date 2026-12-22; German stays a draft (RFT-156). The
  version moves in `config.env`, compose and `privacy-versions.json`. The server's lists name it for the training
  import, hydration, profile body, athlete status, RYFT Age and sex in Strain, and for nothing else.
  `beta_flags.py` turns `train.import` and `hydration.enabled` on once that version is in force, and runs from stdin.
  The page an NFC tag opens, the homepage's withdrawal answer and the German support page follow the new text.
- **Open.** The question in §9 (copies of drinks and NFC tags on request): two web tests fail until its marker is gone
  from both texts. Also before the merge: the lawyer's review, the erasure (#432), and the app release that deletes its
  list of Apple Health entries and knows `2026-12-22`. A decision number is needed from the head architect.
- **Deploy.** `docs/OPERATIONS.md` → **Going live with privacy 2026-12-22**: pause grants, the smoke account's consent,
  merge, check, reopen grants, then `python3 -I scripts/beta_flags.py --policy-in-force 2026-12-22` and the same with
  `--apply`.
