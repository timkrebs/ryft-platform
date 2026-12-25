## D466 — Garmin for every tester account with privacy 2026-12-23; the owner approves the English text (2026-12-25)

**What.** The owner decided on 25 December:

1. **The English 2026-12-23 text is approved as it is** ("Text vom 23.12. habe ich gelesen und gebe ich so
   frei"), as with D440: no word changes. The lawyer no longer blocks publication. German stays a draft with its
   banner, and `/de/privacy` keeps its 301 to English. Mechanics only: `effective` in
   `web/content/legal/en/privacy/2026-12-23.mdx` becomes the actual publication day, set in the last commit before
   the merge (with the two web tests that pin it); the version ID stays `2026-12-23`.
2. **Garmin opens for every account whose current health consent is to 2026-12-23**, in the same merge that puts
   the text in force (#431): `CONNECT_GARMIN_PREVIEW=off`, `CONNECT_GARMIN_PUSH_TYPES` with dailies and activities,
   `CONNECT_GARMIN_USER_CAP=100`. No connection opens under a policy that doesn't name Garmin (D455).
3. **Two sources** (same night or workout from Garmin and from Apple Health): completed or filtered, never counted
   twice. Built in the other lead's brief (D468), not here.

**How the gate reads it.** `model.ConnectGate` names each provider by its own list (D455 merged into main's
D459 gate): Garmin only by `2026-12-23`. With the preview off, `connect.garmin` decides nothing; the accepted
consent versions are the Garmin list. The Garmin routes keep their floors (sleep and HRV 2026-12-08, dailies and
activities 2026-12-23) and open when Garmin is named by the policy in force; a route without a floor stays
closed. The refresh claim checks each provider's own list. `scripts/check_cloudrun.py` refuses Garmin served with
the preview off under a policy that doesn't name Garmin, and (as before) the preview on under one that does.

**The owner's preview connection at the switch.** His link stays, but his grant is to 2026-12-17. Until he
consents to 2026-12-23 in the app (every account is asked again), his deliveries are refused as `no_consent`, no
token refresh runs for his link, and what the preview held in the inbox stays held until the inbox sweep removes
it (14 days). After his consent, new deliveries are accepted; nothing refused is replayed.

**Rollback.** Garmin off for everyone: `CONNECT_GARMIN_USER_CAP=0` and `CONNECT_PROVIDERS=` by PR. The preview
cannot come back under 2026-12-23 (`check_cloudrun.py`). The policy version cannot be taken back.

**Wording for later (not changed):** the heading "Direct connection to Garmin (not yet available)" and §2's "not
yet available … only to a small group of testers" describe the state before the opening.
