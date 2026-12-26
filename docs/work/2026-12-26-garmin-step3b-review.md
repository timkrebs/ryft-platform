# D468 step 3b (PR B, garmin/delivery-state) reviews

## code-reviewer, 26 Dec (@ d6e8cea9)

No blocker. SQL, scoping, index, grants (columns only), revoked/unknown handling, Swift names: sound.

Should-fix
1. `held` row promises an apply within 14 days; only PR #488 (drain, switch on) makes it true. → **fix**: name
   the condition (the server's switch, platform PR #488), no promise before.
2. "Only the kinds the connection `provides`" is not enforced in code. → **fix**: filter by `m.Provides`.
3. `processing` covers retries waiting up to 7 days. → **fix**: reword ("tried at least once, tried again").
4. Account isolation and column grants are proven only by DB tests not yet run. → **CI** before ready.

Nits
5. Table header "Kept (from receipt)" contradicts the bullet. → fix.
6. A client hang-up logs WARN `canceled` and counts unknown; no read timeout. → skip on ctx.Err(); short timeout.
7. 0123 lands after 0124: a header line that the runner applies missing versions. → fix.
