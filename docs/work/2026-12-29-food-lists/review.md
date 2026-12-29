# Review, round 1 (2026-12-29)

## code-reviewer: no blockers
- **Should fix (CR1).** The cursor is base64 of (µs eating time, food ID) plus a non-secret tag. It travels in the URL query, and Google's request log keeps full URLs: diary data in GCP logs. Fix: seal it, update D476/API.md.
- Nit CR2: API.md says market "two capital letters … else 422", but the server is case-insensitive (and lower-cases language); `limit=+5` is accepted by Atoi.
- Nit CR3: "two pages never repeat or skip a food when nothing changes" is not strictly true: the 90-day window moves with time.
- Nit CR4: `FoodListQuery` registered in contractTypes without JSON tags: a PascalCase snapshot of a query string. Drop it.
- Nit CR5: the measured test's Seq Scan check errors 41 times on one bad plan; check once.
- Nit CR6: the API.md example cursor decodes to text `recent`; generate a real-looking one.
- Checked sound: SQL types/NULL keyset, µs round-trip, fixtures vs constraints, ordering assertions, RLS, plan choice, handler 422/404, numbers.

## security-privacy-reviewer: no blockers, no privacy-policy change
- **Should fix (SP1)** = CR1: the cursor holds a µs eating time readable by a base64 decode, against D476 §5/API.md "no eating times"; the URL reaches Google's request log with the IP. Fix: seal with `internal/sealed`, or document.
- **Should fix (SP2).** The tag is not secret: anyone knowing a user ID can build a valid cursor. Harmless (RLS scopes rows); sealing fixes it.
- Nit SP3: D476 §7 should say the lists follow D442 (erase after withdrawal) when it lands.
- Nit SP4: the window uses created_at, a re-saved meal restarts it (behaviour, not privacy).
- Nit SP5: 0133's 2 s SHARE lock is documented; fine.
- Verified sound: tenant isolation, input limits, gates, logging, `plain` launch control, no diary side channel.

## Lead's calls
- CR1/SP1/SP2: fixed differently: the cursor now holds only an offset (version, kind, offset, tag; 14 bytes), no
  time and no food ID, so there is nothing to seal and no key dependency (D476 §6).
- CR2, CR3, CR5, CR6, SP3: fixed (API.md wording, example cursor and error text, one Seq Scan check, D476 §7).
- CR4: declined: `TestContractTypesComplete` requires every model struct registered; the snapshot stays.
- SP4: kept: the window is the documented `last_used_portion` window; a re-saved meal is a new entry.
