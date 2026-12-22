## D455 — The Garmin connection needs a privacy version that names it (2026-12-22)

A direct connection to Garmin is admitted only when both the serving privacy version and the account's latest
unrevoked health-data consent are on `garminConnectionPolicyVersions` (2026-12-23 first, RFT-238). Garmin's Connect
Developer Program requires the policy to state how Garmin data is used, who receives it, that it is not sold, how AI
is handled and the user's rights. 2026-12-01 and 2026-12-08 named direct connections to Garmin and Suunto but state
none of these, so they no longer cover Garmin, and a Garmin connection is refused for an account whose consent is to
a version before 2026-12-23. 2026-12-23 names Garmin only: every other provider stays on
`directConnectionPolicyVersions`, so the Garmin text never admits another provider. `model.NamesConnection` is the
one gate in Go; the SQL of refresh claims, the inbox and the apply lock applies the same split by the row's provider.

Nothing changes while 2026-12-17 is served: it is on neither list. Withdrawal, disconnect, deregistration, account
deletion and the purge are not gated by these lists. Each later version that names the Garmin connection joins the
Garmin list in the same PR as its text.
