## Private push alerts and eligibility queries (2026-12-27, D327, D429, D435)

- **PR.** `fix/notify-privacy`. Independent dependency update in #474.
- **Done.** All six alerts use fixed German or English copy. Session taps open the day. The queries return eligibility without scores, exercise names or session titles. Consent, binding and expiry checks remain.
- **Open.** Confirm the day links on iOS. Replacing the account UUID needs a coordinated app change. The pending server copy in #460 overlaps this change. The head architect assigns the decision number.
- **Deploy.** Merge this code before the grant migration. Run `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status`. Confirm only the new notify revision serves traffic before merging the grant change.
