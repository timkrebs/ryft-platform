# Review: privacy 2026-12-08 (D386)

## code-reviewer (2026-12-07, on the staged diff)

No blockers. Should fix:

1. **D386's rollback said "revert".** OPERATIONS (Withdrawing a privacy version) says a privacy version is
   withdrawn forward, never by a revert. A revert would drop 2026-12-08 from `ryftAgePolicyVersions`, and the api's
   sweep (`store/ryft_age.go`) would then delete the RYFT Age weeks and heart-zone keys of every account that
   consented to 2026-12-08. It would also close the profile-body gates and take down a page people consented to.
   → Fixed: the rollback is a forward PR (`PRIVACY_POLICY_VERSION` back to 2026-12-01, every list and the page
   kept), or the allow-list and then G1 for the calls alone.
2. **OPERATIONS → RYFT Age rollback SQL** still names `ARRAY['2026-12-01']` ("today"). Pasted after this merge, it
   would erase the weeks of accounts consented to 2026-12-08. → Fixed: `ARRAY['2026-12-01','2026-12-08']` in all
   three places.
3. **`web/lighthouserc.json`** pointed at `/de/privacy/2026-12-01`, which now 301s to the English page, so the German
   draft lost its Lighthouse coverage. → Fixed: `/de/privacy/2026-12-08`.

Nit: 4. explicit 2026-12-08 pins in `TestNamesProfileBody` and the two sex-list tests. → Done.

Checked sound: the other policy lists (athlete status, coach decisions, sex in Strain and in coaching) stay empty, as
2026-12-08 doesn't name those uses; the remaining 2026-12-01 hits are history or fixtures; `CONNECT_MIN_POLICY_VERSION`
may stay; check_policy_in_force, check_cloudrun and the key pin hold; the D2 tests use policy 2026-10-26 and still
refuse; the flag logic backs the "404 before any grant" claims.

## security-privacy-reviewer (2026-12-07)

No code blockers. The gate trace confirms that `on` alone sends nothing: `dispatchPhoto` is the only caller of
`aigateway.Prepare`, the flag is read from the DB without a cache, it is checked again at the claim under
`FOR SHARE`, and `recorded` is refused on Cloud Run. Caveat: the 0103 seed is `ON CONFLICT DO NOTHING`, so check the
production row before the merge.

**Blocker (the owner's check before the merge):** the Anthropic paragraph. The contracting entity may be Anthropic
Ireland, Limited (search excerpts). "Not retained by default" next to "deletes within 30 days" reads as a
contradiction. → Reworded as one statement; the entity stays "a company based in the USA" (true either way). The
owner confirms both against the DPA and the Commercial Terms (PR body).

Should fix:
1. The marker is deleted 7 days after the draft was **made** (`CleanUpRecognition`), not 7 days after it expired.
   → Fixed: "until 7 days after the photo was sent" (EN/DE, §4a and §8).
2. "At the latest 24 hours" for the request record's details is not guaranteed (a 15-minute tick that may fail).
   → Fixed: "about 24 hours after the request".
3. The monthly usage counters are not read by the budget check (only the global `model_spend_monthly` is), and they
   stay after a withdrawal. → Fixed: their purpose is to keep track of the cost per account, on legitimate interests
   (Art. 6(1)(f)), until the account is deleted, as the code does. A retention cap would be a code change: left to the
   owner.
4. A withdrawal deletes the drafts, their markers **and** the request records (`eraseRecognition`). → Fixed.
5. Plus is required (`nutrition.photo`) and the operator grants it to testers, but no privacy version names RYFT Plus.
   → **Not changed: the owner decides** (pre-existing; Plus B2 is already on main). Reported in the PR body.
6. DE: "solange … nicht … und … nicht" inverted the meaning. → Fixed: "bevor … und …".

**Re-verification:** fixes 1, 2, 3, 4 and 6 and the nits are confirmed, and EN and DE agree. A new problem:
"in any case deleted within 30 days" contradicted the exceptions that follow. → Fixed: "…; and that they are
otherwise deleted within 30 days at the latest" ("andernfalls spätestens nach 30 Tagen gelöscht"). Still the
owner's: the contracting entity and the SCC wording, and Plus.

Nits taken: the country in the request record and the failure reason in the draft; daily counts "2 days after the day
they count"; the operator export's contents (consent history, counts); "whether you took or chose the photo" on the
confirmed meal. Not taken: tying "20 per day" to the config (it is D370's number, and the text has to state a
number); the `ai_consents` row that `GET /v1/me` creates (a random revision only).
