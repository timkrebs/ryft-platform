# Training import and hydration sticker in the beta: API check and privacy draft

Brief of 2026-12-17. The owner wants `train.import` and `hydration.enabled` on before G3 (Sun 3 Jan 2027); both are
part of the public beta on 12 Jan. This work checks the API and drafts the privacy text. It changes no flag, no
route and no version in force.

| Ticket | Owner | Acceptance |
| --- | --- | --- |
| A. API check per route, consent finding, gap list | platform-lead | `api-check.md` |
| B. Privacy draft `2026-12-22`, EN and DE, `status: draft` | platform-lead | every sentence has a source in the PR body; open points are `[OWNER: …]`; `/privacy` and `/de/privacy` unchanged |
| C. Independent review | code-reviewer, security-privacy-reviewer | `review.md`, no open blocker |
| D. Erasure of health data on request, with the runbook | backend-engineer | its own PR from `main`; the draft describes the behaviour after it |
| E. Publishing PR, built on this one | platform-lead | draft, not merged: the lists, the flag script, the sticker page, and the version itself |

**Version.** `2026-12-22` for the ID and the effective day (the owner, 17 Dec). The page keeps `effective: null` while it
is a draft, because the site would otherwise show it as in force. The publishing PR sets the date.

## The owner's answers (17 Dec)

| Question | Answer | In the text |
| --- | --- | --- |
| Version and date | `2026-12-22` for both; a lawyer reviews the full text before the beta | draft note; `TODO(user)` on the binding language stays in German |
| Name the source app | no | "another training app", "the app the file came from" |
| Legal basis of the import | explicit consent, Art. 9(2)(a) with Art. 6(1)(a) | §5; the contract basis now says "training you log in RYFT", so the two don't overlap |
| Analytics for drinks | keep | §7 |
| The app's list of Apple Health entries | the app deletes it at sign-out and account deletion | §8; needs the app change first |
| Erasure after a withdrawal | covers imported training and its body weight | §8; needs ticket D first |
| Copies of drinks and tags | in the app's export, which will call `GET /v1/me/hydration-export` (app fleet, U3) | §9 says so; the app release has to ship before the text is in force |
| How the erasure starts | by itself at the withdrawal, without a request (later on 17 Dec) | §8, §9 and the change note, in the sentences the owner approved on 17 Dec, 22:45 (`erasure-copy-for-approval.md`) |

**NFC tag.** The full phrase "a sticker or, later, a bottle with a tag" stands at the first mention in each section, then
"tag". German always says "NFC-Tag", because "Tag" alone means "day".

**Not in this PR.** The naming lists in `backend/internal/model` do not get the draft version:
`TestBetaScopeNamingListsMatchPublishedVersions` ties them to published texts. The publishing PR does that.

**Risk.** The site serves a draft at its permalink only (banner, `noindex`). **Rollback.** Revert the PR.
