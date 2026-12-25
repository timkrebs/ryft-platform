## D465 — The Framer site gets its own privacy notice; the app's policy stays untouched (2026-12-23)

**What.** `https://www.ryftlab.de` (Framer, D463) is covered by a separate document, the website privacy
notice, served by this repository from the apex: `https://ryftlab.de/website-privacy` (English) and
`https://ryftlab.de/de/website-privacy` (German), both published and effective 2026-12-23. It is a single
document like `impressum` and `support` (`SINGLE` in `web/src/lib/legal.ts`): no versions, no version list.
It names Framer (hosting and its statistics), Google Analytics (only with consent), Loops (Astrodon
Corporation, US) and Amazon SES for the waitlist and the newsletter, and the transfers to the US.

**Why a separate notice.** The app's privacy policy in force (2026-12-17) describes the app and its
servers; every new version of it asks every user to consent again (`PRIVACY_POLICY_VERSION`). The Framer
site processes other data for other purposes and none of it touches the app. A notice of its own covers
`www` without a new policy version, without a consent prompt in the app and without touching the deploy
gate, which reads `/privacy`. The notice links to the app's policy, and the policy is unchanged.

**The owner's answers (23 Dec).** GA4 keeps event data for 14 months. The local-storage key is not
named. Unconfirmed sign-ups go during list maintenance. Loops is Astrodon Corporation, US. The footer
link is "Cookie settings" (the German text uses the same label in quotation marks; the site has no German
label). Joining a list rests on consent, Art. 6(1)(a) GDPR. The safeguards sentence covers Loops and
Amazon SES. Replies go to `support@ryftlab.de`. "RYFT does no direct marketing" stays out. Amazon SES's
legal entity stays unnamed. The German page is published now: `/de/website-privacy` serves it instead of
the 301 to English.

**What does not change.** The policy in force, every versioned legal file, `privacy-versions.json`,
`PRIVACY_POLICY_VERSION`, the consent code, `deploy.yml` and the marketing pages. The open point from
D463 (a policy version naming Framer before `www` serves Framer) is answered by this notice instead.

**Rollback.** Revert the PR: both pages go, `/de/website-privacy` falls back to the 301. The policy in force
was never touched, so nothing else moves.
