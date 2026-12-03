# RYFT Plus · the lines the privacy version needs for purchase data (D362)

Input for the owner's privacy PR and for the lawyer (plan 15.8, question 3). Not the privacy text itself: the text and
`PRIVACY_POLICY_VERSION` change only in the owner's PR. Nothing is collected before B2 is served and `plus.enabled` is
on for an account.

## What RYFT processes

| Data | From | Why |
| --- | --- | --- |
| Apple's original transaction ID and transaction IDs of the account's Plus purchases | the app (the signed transaction) and Apple (server notifications) | to know which purchase belongs to which account, and to keep it current |
| The product ID (which Plus plan), purchase, expiry and revocation dates, the renewal state (renews or not, billing grace period), the environment (test purchase or not), the ownership type (bought, shared through Family Sharing, assigned) | the same | to decide whether Plus is on and until when |
| The account's app account token (a random identifier RYFT creates; not the account ID) | RYFT, passed by the app to Apple with each purchase | so that Apple's notifications name the account |
| The type and time of Apple's notifications about those purchases | Apple | the same; the full notification is deleted once processed |
| An operator's grant of Plus (end date, reason, who granted it, an internal note) | RYFT's operator | support, founders, testers |

**Not processed:** price, currency, country or storefront (Apple's transaction carries them; RYFT does not store them),
payment details, the Apple ID, the name or e-mail address Apple holds. Apple is the seller and processes the payment as
its own controller under its terms.

## Lines for the privacy text (suggested wording, for the lawyer)

- **RYFT Plus purchases.** If you buy RYFT Plus in the App Store, Apple sells it and processes the payment. Apple tells
  RYFT, and the app sends RYFT, the details of the purchase: Apple's transaction numbers, which plan, when it was bought,
  when it renews or ends, whether it was refunded, and whether it was a test purchase. RYFT uses them only to switch Plus
  on and off for your account. RYFT receives no payment details, no price and no Apple ID.
- **A purchase identifier.** RYFT creates a random identifier for your account and the app gives it to Apple with your
  purchase, so that Apple's messages about the purchase reach your account. It is not your account number.
- **Legal basis.** Art. 6(1)(b) GDPR, to provide the subscription you bought (to be confirmed by the lawyer).
- **Recipients.** Apple (as the seller, its own controller). Google Cloud (EU) as RYFT's processor, as for all data.
- **Retention.** For as long as your account exists. Deleting your account deletes the purchase records; it does not
  cancel the subscription with Apple, which you do in the App Store. Apple's messages are deleted once processed.
- **Your rights.** The purchase records are part of an access request and of the account deletion.

## Also for the owner

- **App Store Connect → App Privacy:** add *Purchases* (purchase history), linked to the user, not used for tracking
  (plan 15.7 step 5).
- The terms for the subscription (plan 15.8 question 1) are a separate text; this file covers the privacy lines only.
