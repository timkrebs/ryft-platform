## 2026-12-31 · Garmin inventory history and empty source

- **PR.** Branch `fix/garmin-inventory-coverage`.
- **Done.** Follow up on #500: distinguish a valid empty source name from no reading; include scoring-window sample days in the history even when the fixed window lacked a sample. Sleep alone and empty requested days stay outside history. Preserved synthetic PostgreSQL regressions and extended parity to the merged model: blank-source SDNN alone, with an RMSSD summary, and with Garmin points only. The method is selected independently from source presence. Inventory remains read-only, no scoring, grants or response changes.
- **Open.** Run CI against disposable PostgreSQL; #497 has merged; its model-specific picker and store consumer are covered on this combined head. Do not merge during the owner-controlled freeze. No owner inventory run or live provider action.
- **Deploy.** Owner review and merge only. No configuration or migration change.
