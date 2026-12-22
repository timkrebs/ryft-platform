# RFT-238 · review of 35690541 (2026-12-22)

## code-reviewer: no blocker
| # | Finding | Severity | Action |
|---|---|---|---|
| C1 | `account_test.go:104` and `:73` treat every published version except 2026-12-17 as belonging to the general lists; the publication PR would be pushed to add 2026-12-23 to direct connections / coach brief / hydration / meal-photo AI to go green | should-fix | fixed in round 3: 2026-12-23 excluded beside 2026-12-17, with a comment |
| C2 | No DECISIONS entry for: Garmin no longer named by 2026-12-01/12-08; 2026-12-23 names no other provider; `garmin` special-cased | should-fix | decision number comes from the head architect only: asked in the PR body |
| C3 | `'garmin'` literal repeated in SQL (connections.go, direct.go, inbox.go) | nit | left; one place per query, tested |
| C4 | `ClaimRefreshes` claims rows `refreshOne` then skips (serving version not in the claim) | nit | left: wasted claim, no wrong write; noted for the adapter work |
| C5 | `lockInbox` Garmin cases untested: latest grant 2026-12-23 with admitting grant 2026-12-08; `consent_id IS NULL` fallback | nit | fixed in round 3 (Postgres tests, CI) |

## security-privacy-reviewer: no blocker on facts
| # | Finding | Severity | Action |
|---|---|---|---|
| P1 | Recipients not named in §4 itself (only §6) | blocker (reviewer) | not taken: §6 is where the policy names recipients and now lists Garmin; the brief says add none. Offered to the owner as an optional pointer sentence |
| P2 | No §13 change entry for 2026-12-23 | should-fix | fixed in round 3 (new sentence, listed) |
| P3 | Withdrawal of health consent: deliveries dropped, connection and tokens stay, receipts 30 days; text silent | should-fix | owner decision (new wording), listed in the PR body |
| P4 | "deleted after 14 days" reads as exact; 11-26 said "at the latest" | should-fix | fixed: restored "at the latest" (ported wording) |
| P5 | Garmin sleep feeds RYFT Age too | should-fix | fixed: new sentence 9 names RYFT Age |
| P6 | Heading "(not yet available)" vs §2 "or only to a small group of testers" | nit | left: both ported, consistent with 2026-11-26 |
| P7 | "in the same way" for ending at Garmin is approximate (listing 90 days, tokens until purge) | nit | left: §8 carries the 90 days; ported sentence |
| P8 | §6 Pub/Sub line does not name provider/kind on events | nit | owner decision |
| P9 | DE "entsprechend dessen Angaben" unclear | nit | fixed: "nach den Angaben von Garmin" |
| P10 | EN draft lacks the draft banner the DE draft has | nit | fixed if earlier EN drafts carried one |
| Owner | Art. 9 specificity of the general consent for a new source; Garmin and third-country transfer of tokens on the cancel call (Art. 49(1)(b)?), Garmin entity; recovery figures through APNs under Garmin's terms; "evaluate or improve" vs the nutrition calibration reading all sleep sources (closed for 2026-12-23 only by its list) | owner/lawyer | listed in the PR body |
