## D438 — Count what the first import brought on /v1/me/sync (2026-12-16)

`GET /v1/me/sync` adds `import_coverage` for the Connected step. The field is `null` until a device has a
`last_sync_at`. The object then describes all of the account's data within the 400 local calendar days ending
today, the import and privacy window. Later uploads can grow the counts as the window rolls forward.

Count wake days with positive stored `daily_scores.sleep_actual_min`. The scored night keeps naps out of the
count. Count workouts by their local start day and keep only rows with no `duplicate_of`. Folded copies and
explicit deletions are already removed. Count local start days with a `heart_rate` sample between 25 and 250 bpm,
inclusive. `from` and `to` span the earliest and latest days contributing to any count. Both are `null` when the
counts are zero.

`complete` requires an empty scoring queue and no listed source waiting on a delivery. It stays `false` when
the consent gate is `on` and the account has no consent at all, even after scoring closes its queue. A grant to
an older policy version still lets scoring run (D301), so it does not hold `complete` back. The cache checks
scoring admission and enforced upload consent separately since the upload gate requires the current version.

`complete` describes only what the server stored and scored. The app tracks uploads in flight and failed uploads
on the phone, as in sync-button rules 1 and 2. A failed upload may leave some records stored until the app sends
it again.

Like `freshness`, `complete` can show `true` for one cache period before a queued day appears in the rare case that
a provider delivery is applied between the route's reads. Direct connections are dark in the beta.

One statement reads up to 400 score rows by primary key, workouts in the indexed time range, and probes the
samples index once per day for the first usable heart-rate sample. Go computes the bounds with `localday.DayStartIn`
so the workout range and daily probes start at the first instant of each local day, including dates with skipped
or repeated midnights. The statement returns counts and the first and last sleep dates, workout instants and
heart-rate probe positions. Go labels the workout instants and probe positions on the same calendar as the bounds,
so differing Postgres timezone rules cannot change the response. Stored sleep dates are used directly.
The target is a read of about 10 ms or less, with the existing 10-second route cache.
That cost fits a live read without a cache table. The existing API grants cover the read. No migration or
scoring model bump is required.
