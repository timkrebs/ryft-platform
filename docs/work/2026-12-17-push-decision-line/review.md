# Review: PR #428, a decision line per push (2026-12-17)

## Codex adversarial review r1 (classes 7, 8), base `origin/notify/morning-hardening`, head 04f4b045

Verdict: needs-attention. Four medium findings.

| # | Finding | Decision |
| --- | --- | --- |
| R1 | `decisionAPNsReason` accepts any alphabetic text, so a malformed APNs reason could put a word into both new lines (class 8). | Fix: an allowlist of Apple's reason codes, anything else `unrecognised`, and the logcheck schema tightened to match. |
| R2 | The first gate reason wins. Device 1 `binding_changed` + device 2 accepted logs `skipped`, and a later `push_disabled`/`flag_unreadable` is hidden (class 7). | Fix: acceptance wins, then ranked gates (`push_disabled` > `flag_unreadable` > `no_consent` > `binding_busy` > `binding_changed`). Tests cover both orders. |
| R3 | A resend refused by its guard after a 403 records `env:held` and drops the 403. | Fix: keep the sanitized status entry next to the gate reason. |
| R4 | `CheckStale`/`CheckMorning` exit without a line when APNs is unconfigured or the candidate query fails. | Declined. Neither case has a candidate. An unconfigured APNs logs a WARN at startup, and every scored event logs `apns_unconfigured`. A failed candidate query is the tick's own error result. A line per tick would add 192 lines a day and say nothing more. |

R1–R3 fixed in fc36481c (Codex r2). Re-verify (Codex adversarial review, base 04f4b045): **approve, no material
findings**.

Codex also noted that D416 lets the server send while the `push.enabled` row is absent, which runs against class 7's "an
absent flag is off". That behaviour predates this PR, and the brief says not to touch flags. The PR changes no flag
semantics. It is the owner's call (D416).
