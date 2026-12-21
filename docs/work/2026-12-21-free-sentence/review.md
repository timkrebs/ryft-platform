# The site says what stays free (owner decision D12 B): review and checks

Branch `web/free-sentence`, 2026-12-21. The owner's sentence on price is the answer to every cost question on the site.

## Places changed
- `/faq` "Does ryft cost anything?": `web/messages/en.json` (`home.faq.items`), was "No. ryft is free during the beta,
  and there is no subscription."
- Home `/` "What does the beta cost?": `web/src/components/direction/landing-copy.ts` (en), was "The beta is free."
- Home `/de` "Was kostet die Beta?": the same file (de), was "Die Teilnahme an der Beta ist kostenlos."
- No German `/faq`: `/de/faq` is not served (it 301s to `/faq`, web D27).

## "No subscription" elsewhere
- `web/messages/en.json` `home.hero.facts` ("No subscription") and `home.redesign.facts` ("Free during beta") are
  not referenced by any page, and neither is `FAQ_QUESTIONS` in `copy.ts`. They are not live, so they are left as
  they are. The built site (`web/out`) has no page with "no subscription", "free during the beta" or "kein Abo".
- `web/tests/brand.test.ts:111` is a brand-rule fixture, not copy.
- Other live lines say only that the beta is free (`/beta`, `/de/beta`, the home beta cards, `/faq` "How do I
  join?"). They are consistent with the sentence and were not changed.

## AI and coach promises (none live; nothing changed)
- `web/messages/en.json:299-300` `home.principles` "Numbers first, AI last … If generated text ever arrives, it
  stays opt-in and below the numbers.": not rendered on any page (read only by tests). Not live.
- `web/messages/en.json:392` (`/faq`, withdrawing consent): "if you used the coach in an earlier test, coach
  decisions … are deleted". This describes deletion for past testers, not a promise.
- The privacy texts (`content/legal/*/privacy/*`) describe the coach and meal photos of earlier tests and their
  deletion. These are legal texts and outside this brief.
- `/licenses`: `github.com/ai/nanoid` is a library URL.

## code-reviewer (sonnet), on a9e647a6
- **Should fix:** CI's "Tests on the built site" step lists its files by name, so the built-site half of
  `price-copy.test.ts` would never run in CI, and there was no `REQUIRE_OUT` guard. **Fixed:** the file was added
  to the list in `.github/workflows/ci.yml`, and the test now throws without `out/` when `REQUIRE_OUT` is set.
- Nit: the terms in force (2026-11-26) say "free beta … free of charge". They are legal text, so this is a note
  for the owner and nothing was changed.
- Nit: the `STALE` pattern misses "Free during beta" (no "the"). That string is dead.
- The reviewer confirmed that the strings match the owner's sentence character for character, that the dead
  strings are not used, and that the test fails on `origin/main`.
