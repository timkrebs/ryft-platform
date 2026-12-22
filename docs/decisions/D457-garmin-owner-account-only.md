## D457 — Serve Garmin for the owner's account only (2026-12-22)

RFT-111's activation PR serves `garmin` (`CONNECT_PROVIDERS=garmin` in `deploy/run/config.env`, one
line for api and ingest) with a cap of one account (`CONNECT_GARMIN_USER_CAP=1`). The flag
`connect.garmin` stays the per-account gate: enabled, rollout 0 %, an allow-list of exactly one
account, the owner's, set and taken back with `scripts/garmin_flag.py` (the owner's step, not the
PR's). `scripts/beta_flags.py` no longer turns the flag off: it holds the rollout at 0 % and keeps the
allow-list, so a routine beta run cannot undo this nor open Garmin to everyone. Nobody else is
served until a later PR raises the cap and a later decision widens the flag.

**The policy in force still gates every connection.** `served()` in api, the refresh step, ingest's
data routes and the consumer require a policy in force that names direct connections
(`internal/model/account.go`). On `main` today that is 2026-12-17, which is on no connection list,
so after this merge even the allow-listed account gets no Garmin entry, start answers as if the
provider were not served, and every data delivery is refused. The owner's first connection is
possible only once a privacy version on Garmin's list (2026-12-23, #462 and D455, then its
publication) is in force and his account has consented to it. This PR does not add an exception to
that gate: processing Garmin data under a text that does not name the connection is a privacy call,
not a deploy one.

**Pinned.** In `deploy/run/api.yaml`, by version number (D456): `connect-garmin-client-id` 1,
`connect-garmin-client-secret` 1, and version 1 of the authorize, token, user id, permissions and
registration URL secrets. Token authentication stays at its default, HTTP Basic; a refused exchange
is a one-line config PR adding `CONNECT_GARMIN_TOKEN_AUTH=form` to api only. In
`deploy/run/ingest.yaml` (D453): `connect-garmin-push-segment` 1 and `connect-garmin-push-cidrs` 2
(the owner entered the networks twice; version 2 is to be confirmed by him before the merge).
`CONNECT_GARMIN_PUSH_TYPES` stays `sleeps,hrv,deregistrations,permissions`; dailies and activities stay
off. Scoring reads no Garmin record (D452, RFT-110 on hold): deliveries are held in the inbox.

**Rolled back** by a config PR that empties `CONNECT_PROVIDERS`, sets the cap back to 0 and removes
the nine pins (`scripts/check_cloudrun.py` requires all three together), plus
`scripts/garmin_flag.py --apply off`. The flag off never deletes anything and never gates a
disconnect. What a connection brought is deleted only by the disconnect in the app (D257, design
§8): the direct rows, the inbox rows (held ones included), the source and the connection; its tokens
go to the deregistration queue. Put the summary types on hold at Garmin before a rollback deploy, as
before any deploy that takes ingest down.
