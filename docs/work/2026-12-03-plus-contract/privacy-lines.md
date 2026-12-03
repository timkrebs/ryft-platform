# RYFT Plus · the lines the privacy version needs for purchase data (D362)

Input for the owner's privacy PR and for the lawyer (plan 15.8, question 3). Not the privacy text itself: the text and
`PRIVACY_POLICY_VERSION` change only in the owner's PR. Nothing is collected before B2 is served. **From B2's
deployment on, Apple's server notifications are received whatever the flag `plus.enabled` says** (the route is not
behind it, so that a refund always arrives): once the owner has set the notification URL in App Store Connect, the
purchase facts below are stored for any RYFT Plus purchase Apple reports, also while the purchase surface is dark (a
TestFlight tester, an offer code, App Review). The privacy version must therefore be in force before the URL is set
(Codex r1 on #317).

## What RYFT processes

| Data | From | Why |
| --- | --- | --- |
| Apple's original transaction ID and transaction IDs of the account's Plus purchases | the app (the signed transaction) and Apple (server notifications) | to know which purchase belongs to which account, and to keep it current |
| The product ID (which Plus plan), purchase, expiry and revocation dates, the renewal state (renews or not, billing grace period), the environment (test purchase or not), the ownership type (bought, shared through Family Sharing, assigned) | the same | to decide whether Plus is on and until when |
| The account's app account token (a random identifier RYFT creates; not the account ID) | RYFT, passed by the app to Apple with each purchase, and set by RYFT on a purchase support links | so that Apple's notifications name the account |
| Apple's notification ID, type, subtype, times and outcome for those purchases | Apple | the same, the duplicate check and support; kept 30 days. The notification itself is never stored: it is checked in memory and only the facts in this table are kept |
| A purchase no RYFT account holds yet (bought without the identifier, or its account was deleted): the same purchase facts, without an account | Apple | so that a refund or expiry is not lost when the purchase is later linked to an account; deleted 60 days after it became unbound, however many messages follow |
| The order ID from Apple's receipt e-mail, when the buyer gives it to support to link a purchase | the buyer | to prove the purchase is theirs; used for one lookup with Apple and not stored (the audit keeps Apple's transaction IDs only) |
| An operator's grant of Plus (end date, reason, who granted it, an internal note) | RYFT's operator | support, founders, testers |

**Sent to Apple:** when the in-app purchase key is configured, RYFT asks Apple's App Store Server API for the state of
the account's subscriptions (a daily check that catches missed messages, and before a purchase RYFT has no record of
counts), sending Apple's transaction IDs; when support links a purchase, it sends the buyer's order ID (to look the
purchase up) and the account's purchase identifier (so that Apple's later messages name the account).

**Received but not kept:** Apple's messages and the app's signed transactions contain the price, the currency and the
storefront (country) of the purchase. RYFT drops them on receipt, in memory: they are never stored or logged.
**Not processed at all:** payment details, the Apple ID, the name or e-mail address Apple holds. Apple is the seller
and processes the payment as its own controller under its terms.

## Lines for the privacy text (suggested wording, for the lawyer)

- **RYFT Plus purchases.** If you buy RYFT Plus in the App Store, Apple sells it and processes the payment. Apple tells
  RYFT, and the app sends RYFT, the details of the purchase: Apple's transaction numbers, which plan, when it was bought,
  when it renews or ends, whether it was refunded, and whether it was a test purchase. RYFT uses them only to switch Plus
  on and off for your account. Apple's messages also contain the price, the currency and the country of the purchase;
  RYFT discards them on receipt without storing them. RYFT receives no payment details and no Apple ID.
- **A purchase identifier.** RYFT creates a random identifier for your account and the app gives it to Apple with your
  purchase, so that Apple's messages about the purchase reach your account. It is not your account number.
- **Linking a purchase.** If a purchase is not linked to your account (for example an offer code you redeemed in the
  App Store), support can link it when you give us the order ID from Apple's receipt e-mail; RYFT uses it once to look
  the purchase up with Apple and does not keep it.
- **Legal basis.** Art. 6(1)(b) GDPR, to provide the subscription you bought (to be confirmed by the lawyer).
- **Recipients.** Apple (as the seller, its own controller). Google Cloud (EU) as RYFT's processor, as for all data.
- **Checks with Apple.** RYFT may ask Apple for the current state of your subscription, using Apple's transaction
  numbers, so that a missed message from Apple does not leave Plus on or off by mistake.
- **Retention.** For as long as your account exists. Deleting your account deletes the purchase records; it does not
  cancel the subscription with Apple, which you do in the App Store. Apple's messages are never stored as such; a short
  record of each (which kind, when) is kept for 30 days. A purchase no account holds is kept for 60 days.
- **Your rights.** The purchase records, and an operator's note on a grant of Plus, are part of an access request and
  of the account deletion.

## Questions for the lawyer

1. The legal basis above (Art. 6(1)(b)).
2. Whether the purchase records fall under the right to data portability (Art. 20), and so belong in the app's export
   beyond the Plus state it shows today.
3. Whether the 60-day record of a purchase no account holds (no account, but Apple's transaction numbers) needs its own
   line or legal basis (legitimate interest in not losing a refund).
4. Whether receiving Apple's notifications for purchases made while the purchase surface is dark (testers, offer
   codes) needs the privacy version in force before the owner sets the notification URL (the plan assumes yes).

## Also for the owner

- **App Store Connect → App Privacy:** add *Purchases* (purchase history), linked to the user, not used for tracking
  (plan 15.7 step 5).
- **Order of steps:** the privacy version that names purchase data is in force before the App Store Server
  Notifications URL is set.
- The terms for the subscription (plan 15.8 question 1) are a separate text; this file covers the privacy lines only.
