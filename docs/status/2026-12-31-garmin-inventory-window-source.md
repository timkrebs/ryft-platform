## 2026-12-31 · Garmin inventory history and empty source

- **PR.** Branch `fix/garmin-inventory-coverage`.
- **Done.** Follow up on #500: distinguish a valid empty source name from no reading; include scoring-window sample days in the history even when the fixed window lacked a sample. Sleep alone and empty requested days stay outside history. Added synthetic PostgreSQL and source-choice regressions. Inventory remains read-only, no scoring, grants or response changes.
- **Open.** Run CI against disposable PostgreSQL; #497 must integrate this inventory change while adapting the HRV method. No owner inventory run or live provider action.
- **Deploy.** Owner review and merge only. No configuration or migration change.
