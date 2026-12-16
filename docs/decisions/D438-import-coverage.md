## D438 — Count what the first import brought on /v1/me/sync (2026-12-16)

`GET /v1/me/sync` adds `import_coverage` for the Connected step. The field is `null` until a device has a
`last_sync_at`. The object then describes all of the account's data within the 400 local calendar days ending
today, the import and privacy window. Later uploads can grow the counts as the window rolls forward.

Count wake days with positive stored `daily_scores.sleep_actual_min`. The scored night keeps naps out of the
count. Count workouts by their local start day and keep only rows with no `duplicate_of`. Folded copies and
explicit deletions are already removed. Count local start days with a `heart_rate` sample between 25 and 250 bpm,
inclusive. `from` and `to` span the earliest and latest days contributing to any count. Both are `null` when the
counts are zero.

`complete` requires an empty scoring queue, no listed source waiting on a delivery, and current consent when
the consent gate is enforced. D301 closes unscored work when consent is missing, so closing the queue alone
cannot complete coverage. A consent change invalidates a cached answer when it changes whether scoring can
proceed. The app tracks uploads still in flight on the phone.

One statement reads up to 400 score rows by primary key, workouts in the indexed time range, and probes the
samples index once per day for the first usable heart-rate sample. The probes use local midnights to handle
23- and 25-hour days. The target is a read of about 10 ms or less, with the existing 10-second route cache.
That cost fits a live read without a cache table. The existing API grants cover the read. No migration or
scoring model bump is required.
