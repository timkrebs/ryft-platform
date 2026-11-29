# Review: privacy 2026-11-28 (D315, draft #274)

security-privacy-reviewer, 2026-11-28, on `web/content/legal/en/privacy/2026-11-28.mdx` against 2026-11-26.
§7 sync bullet and Quick log bullet verbatim. No new processor, so no DPA change.

| # | Severity | Finding | Resolution |
| --- | --- | --- | --- |
| 1 | blocker | §8 "You can still remove your sex and a weight you entered" after a withdrawal: `PATCH` with `null` still needs a naming consent (API.md), so it is `403`. | **Removed** from the text; "at any time" dropped in §3. The `null`-without-consent fix in #266 stays recommended (Art. 7(3), 17), not a precondition. |
| 2 | should-fix | An Apple Health weight deletion never reaches RYFT while consent is withdrawn or `sync.fitness_types` is off. | **Fixed:** §8 says the weight stays until consent is given again and the app syncs, or the account is deleted. |
| 3 | should-fix | Training load and net energy are computed on read (API.md), so after a withdrawal something is still computed from stored data. | **Fixed in text:** §8 says values worked out when a day is opened use only stored data. Server option (return `null` after a withdrawal) listed for #268/#270 in D315. |
| 4 | should-fix | "an age estimate" has no contract; naming it ahead goes against the conservative rule. | **Removed.** RYFT Age needs its own text when it has a contract. |
| 5 | nit | §2 "(Section 3)" twice. | **Fixed.** |
| 6 | nit | List Quick log's actions. | **Not taken:** the wording is the brief's; the actions are the app's and unverified here. |
| 7 | nit | §9 export: name goal, sex and weight. | **Not taken:** #266's export coverage is unverified; "your account" stays. |

Codex adversarial review at 881d2cd (2026-11-29): verified and triaged in `codex-triage.md` (D322, was D318).
