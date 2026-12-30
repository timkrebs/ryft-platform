## D475 — Garmin re-delivery for the pilot account, and ranking by the applied record (2026-12-29, proposed)

**What.** An owner-run request asks Garmin to re-deliver one account's sleep or HRV for a date range. The deliveries
arrive through the normal push into the inbox. The D468 ranking now holds without the inbox row. PR #511; plan,
design, review and the synthetic ranking report are in `docs/work/2026-12-28-garmin-backfill/`. Migration 0132.

1. **The call runs in the api**, behind the key-only admin route `POST /v1/admin/users/{id}/garmin/backfill`
   (`ADMIN_API_KEY`, audited). The api is the only token holder and the only refresher (D451). A second holder
   would have to refresh, and a lost rotation is a dead grant. One provider call per request, no retry. A dry run is the
   default and calls nothing.
2. **No refresh, no connection write.** An expired access token is refused (`token_expired`) and waits for the
   scheduled refresh. The route never sets `needs_reauth`, never disconnects and never deregisters.
3. **Checks at call time**, in order: served and flag, cap exactly 1, configured, range, account not blocked,
   connections not paused (D469), link live, consent in force naming Garmin (read, then re-checked right before the
   call), permission, token, spacing and repeat. A per-account advisory lock and a `requested` claim row in
   `admin_audit` come before the call, so concurrent or repeated requests call once. `accepted`, `unknown_outcome`,
   `provider_duplicate` and an unanswered claim count as earlier requests; `repeat: true` overrides the repeat check.
   Spacing has no override.
4. **Secrets, not config.** Garmin's documents are confidential. The per-type URL templates
   (`connect-garmin-backfill-{sleep,hrv}-url`, the method and a template with `{start}`/`{end}` in Unix seconds,
   half-open) and the three limits (`connect-garmin-backfill-{max-days,max-age-days,spacing}`) live in Secret
   Manager. They are pinned by version number in `config.env`, api only, pilot only, all limits or none.
   Unpinned means the route answers `not_configured`. A missing or unusable value among the five (once any is set)
   turns the whole route off (`not_configured`) with one start-up warning naming the variable; it never stops the
   api. Git holds names only.
5. **The owner's client** `cmd/garmin-backfill` splits the range into chunks and prints the checks, chunks, calls and
   time. With `-request` it asks chunk by chunk, prints states and counts only, and stops on the first state other
   than `accepted`.
6. **Order: HRV before sleep.** HRV is stored as RMSSD and scores after #497. Sleep with breathing and oxygen comes
   only after D471/D472 and the #501 activation: a re-delivered night keeps those series only if the switch is on
   at arrival.
7. **No nights before the connection date** (`history: none` in `docs/API.md`). Going further back would need the
   contract, the privacy text and its version.
8. **Ranking by the applied record (amends D468).** `sleep_segments` and `samples` carry `record_version` and
   `record_received_at` (0132). A copy is stale when the stored night has a higher version, or the same version
   received later. A provisional copy never replaces a final one. This holds whether or not the inbox row still
   exists: before this, a purged row (30 days) let an older final replace a newer night. Rows applied before 0132
   take their version from the applied inbox revision where it still exists; the rest rank lowest with receipt
   `-infinity`, so they never block a newer copy. HRV without a change time ranks as version 0. Copies are never
   summed. On the pilot's synthetic history, the report lists the days whose outcome changes.

**Why.** The owner confirmed on 2026-12-28 that his agreement allows re-delivery of older nights; older nights are
exactly the ones whose inbox rows are purged.

**Rollback.** Empty the five version pins. 0132 only adds nullable columns that older images ignore. An older image's
upsert keeps a row's old version, which brings back the pre-0132 behaviour for that row only.
