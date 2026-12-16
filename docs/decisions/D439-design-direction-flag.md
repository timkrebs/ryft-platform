## D439 — The flag for RYFT · Direction, and the retired `app.design_ryft` (2026-12-16)

`app.design_direction` is the app's switch for RYFT · Direction and its kill switch. Migration 0115
seeds it dark: enabled, 0 %, an empty allow-list. No account IDs are in the repository. The owner's
Debug builds use a local override in the app. A TestFlight build shows the current design until the
flip, or until the owner puts his own account IDs on the allow-list with an admin PUT, which
`scripts/beta_flags.py` then preserves. The migration inserts with `ON CONFLICT DO NOTHING`, so
later operator changes survive a rerun.

No endpoint checks the flag and every route answers the same. The app shows Direction only while
the flag is `true` in its last config answer, and the current design when it is `false` or absent
(a server before 0115).

The script holds the key under `direction` ("on at the cutover, the owner's flip, plan G2"). Without
`--design-direction` the row is left as it is, absent or with its allow-list. With it, the row goes
to enabled, 100 %, keeping its allow-list. The owner flips it on for everyone on 2026-12-21 (gate
G2).

`app.design_ryft` is retired by the amendment of scope row 9 (2026-12-15). The script puts it off for
every account (an absent row stays absent) and no longer takes `--design-ryft`. A stale command
fails with a usage error before any request, instead of silently doing nothing.

The reversal is one admin PUT on one key: `{"enabled":false,"rollout_pct":0,"allow_user_ids":[]}`.
It turns Direction off for every account, touches no other flag and no data. Later runs of the
script without `--design-direction` leave it off, and a later run with it turns it on again.

There is no server cache: the api reads `feature_flags` on every `GET /v1/config`, and responses
carry `Cache-Control: no-store`. The app loads config at launch and again after `ttl_sec` (21600 s,
6 h), so a flip reaches each phone at its next start, and at the latest 6 h into a running session.
