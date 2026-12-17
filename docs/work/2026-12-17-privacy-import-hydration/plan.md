# Training import and hydration sticker in the beta: API check and privacy draft

Brief of 2026-12-17. The owner wants `train.import` and `hydration.enabled` on before G3 (Sun 3 Jan 2027); both are
part of the public beta on 12 Jan. This work checks the API and drafts the privacy text. It changes no flag, no
route and no version in force.

| Ticket | Owner | Acceptance |
| --- | --- | --- |
| A. API check per route, consent finding, gap list | platform-lead | `api-check.md` |
| B. Privacy draft `2027-01-02`, EN and DE, `status: draft` | platform-lead | every sentence has a source in the PR body; open points are `[OWNER: …]`; `/privacy` and `/de/privacy` unchanged |
| C. Independent review | code-reviewer, security-privacy-reviewer | `review.md`, no open blocker |

**Version.** `2027-01-02` is a placeholder: a real date before 3 Jan. `2027-01-01` is taken by a test that needs an
unlisted version. The owner sets the final ID and the effective day when he approves the text; the file name
follows.

**Not in this PR.** The naming lists in `backend/internal/model` do not get the draft version:
`TestBetaScopeNamingListsMatchPublishedVersions` ties them to published texts. The publish PR does that.

**Risk.** The site serves a draft at its permalink only (banner, `noindex`). **Rollback.** Revert the PR.
