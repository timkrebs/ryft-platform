## D481 — Timer and GPS access apart: GPS keys allow-list-only, a build floor for `activities.recording` (2026-12-31, proposed)

**What.** Recording is split by flag: `activities.recording` grants the timer; GPS needs `activities.recording`
**and** `activities.gps.walking` or `activities.gps.running` for that sport. No other sport has a GPS key, so GPS
input for any other sport is refused. Manual entries need `activities.manual`. Every key is an open key in
`GET /v1/config` → `flags`, set only by operator rows; absent is off.

1. **The GPS keys are allow-list-only on the server, from this merge** (`flags.AllowListOnly`):
   `PUT /v1/admin/flags/activities.gps.*` with `rollout_pct > 0` answers `422`, and evaluation ignores any rollout.
   No percentage can widen GPS beyond the listed pilot accounts. D483 restricts manual and timer access to one
   listed account per key. A timer grant alone never enables GPS.
2. **Old builds read `activities.recording` as GPS** (every build before app #363, including TestFlight 1.1.0
   (20261230.083434)). P2 serves `activities.recording` as `false` to a request whose `X-RYFT-App-Build` is
   missing, malformed or below `ACTIVITIES_RECORDING_MIN_BUILD`. When the variable is unset, the flag is `false`
   for everyone (fail closed). The floor is the first TestFlight build with #363, chosen by the owner.
3. **Until P2 serves the floor**, `activities.recording` stays off (no row, or `enabled: false`) for every account.
4. **The pilot gets GPS back** after its update in three steps: the floor deployed, the account on
   `activities.recording`'s allow-list, the account on both GPS allow-lists.
5. **On the phone, a grant is valid** while the last config answer is younger than `ttl_sec`. A GPS start needs a
   valid answer; a timer or manual start may use the cache. Revocation reaches the phone at the next config fetch:
   location stops at once, timing goes on, and the distance up to that point is `gps_partial`. The server refuses
   the next GPS write. Nothing is deleted or sent on the user's behalf.

**Why.** The single-account pilot on the shared switch (app f59864c6) proves nothing about the split. A config
alone cannot stop an old build from reading the timer grant as GPS. Only the build the request names can.

**Not done here.** `scripts/beta_flags.py` is unchanged; the pilot-flag guard (pilot handoff, section 1) has no PR.
Whether `beta_flags.py` must refuse a GPS key or list it under `SCOPE` is the owner's call before any
`--apply`.

**Rollback.** Remove the two keys from `allowListOnlyKeys`. The guard changes nothing for a row that has
`rollout_pct` 0. Neither key is in `beta_flags.py`'s scope. Whether production holds a row for either key was
not checked; the owner can read it with `GET /v1/admin/flags`.
