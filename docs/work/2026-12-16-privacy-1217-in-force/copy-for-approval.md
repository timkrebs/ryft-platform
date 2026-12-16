# Privacy 2026-12-17 (D440): site copy for the owner's approval

The 13 tests in `web/tests/privacy-copy.test.ts` compare the site copy with §8/§9 of the newest privacy version. They
quote 2026-12-08's sentences, so they fail against text A. Only one answer is incomplete under text A: the withdrawal
FAQ. In the other 12 places the copy agrees with text A in substance, and only the test patterns change. Nothing is
applied yet. `copy-and-tests.patch` (beside this file) holds the trial: with it, `make web-test` passed
(36 files, 633 tests).

## The one copy change: `web/messages/en.json`, `home.faq` "What happens if I withdraw my consent?" (`a`)

| # | Current text | Proposed text | Follows text A §8 |
| --- | --- | --- | --- |
| 1 | "What is stored stays until you delete the account, except ryft Age's weekly values and the heart-zone minutes per day, which are deleted at once." | "What is stored stays until you delete the account, except what the privacy policy deletes earlier: ryft Age's weekly values and the heart-zone minutes per day are deleted at once." | "stored data stays until you delete the account, subject to the earlier deletions listed above" |
| 2 | (none) — inserted after "…also deletes the drafts, markers and request records at once." | "Withdrawing your health-data consent also deletes at once the meal-photo correction memory and your contributions to weekly correction counts for weeks still open and, if you used the coach in an earlier test, coach decisions, pending decisions, guardrail periods and records of guardrail notifications." | "Withdrawing health-data consent deletes coach decisions, pending decisions, guardrail periods and records of guardrail notifications at once. It also deletes meal-photo drafts, markers, request records, correction memory and your contributions to weekly correction counts for weeks still open." |

The rest of the answer stays word for word. The existing "a withdrawal of either consent (to health data or to logging
meals from photos)" sentence stays, because another passing test requires it.

## No copy change; only the test patterns follow text A

| Tests | Copy (file, key) | Why it can stay | Text A sentence the test checks instead |
| --- | --- | --- | --- |
| deletion periods: FAQ, principles, privacy summary, support steps (4) | `en.json` `home.faq` "How do I delete my data?", `home.principles` "Your data is yours", `home.privacy` "Export and delete", `legal.steps.delete` 3: "…the providers' encrypted tokens until they confirm, for at most 30 days." | same 30 days, same Apple-token rule | "the encrypted Apple token is kept until Apple confirms the revocation" / "…the encrypted tokens in a queue only to end the connection at the provider. Failed attempts are retried for up to 30 days." |
| German deletion periods (1) | `de.json` `legal.steps.delete` 3: "…die verschlüsselten Token der Anbieter, bis sie ihn bestätigen, höchstens 30 Tage." | same 30 days | "Das verschlüsselte Apple-Token bleibt gespeichert, bis Apple den Widerruf bestätigt" / "…Schlägt das fehl, versucht RYFT es bis zu 30 Tage lang erneut." |
| export on request: deletion FAQ, withdrawal FAQ, principles, summary, support steps (5) | the five EN texts above, and `legal.steps.export` 4: "Anything else, such as the journal, morning check-ins, the food diary or a connection's data, is available on request" | names text A's two examples; food diary and connection data from earlier tests can still be requested | §9: "anything else, such as the journal or morning check-ins, on request" |
| German export on request (1) | `de.json` `legal.steps.export` 4: "Alles Weitere, etwa das Tagebuch, Morgen-Check-ins, das Ernährungstagebuch oder Daten aus einer Verbindung, erhältst du auf Anfrage" | the same | §9: "alles Weitere, etwa das Tagebuch oder Morgen-Check-ins, auf Anfrage" |
| withdrawal: immediate losses, withdrawal details (2) | the withdrawal FAQ | changes as in the first table | the §8 sentences in the first table |

German needs no new string: no German withdrawal answer exists, and the German support steps agree with the German §8/§9.

**The owner's answer:** "copy approved" → I apply the patch, run the gate (including `make web-e2e`), push and open the
PR. Or name the row to change.
