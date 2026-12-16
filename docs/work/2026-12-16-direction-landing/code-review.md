# Code review of #411 (code-reviewer, read-only, 2026-12-16, head 454c496e)

Scope: `git diff origin/main...HEAD -- web/ .github/workflows/ci.yml Makefile`.

## Blocker
1. `Landing.tsx`: in the open-beta state the strings (`home.redesign.betaIntro` and others) were not passed through
   `brand()`, so the page would show "ryft" in lower case. The built test would fail on 1 January 2027, when CI first
   builds the open state, and that red CI would block every deploy. **Fixed:** `betaCopy(open)` brands all four
   values; a new unit test checks both states.

## Should fix
2. `ci.yml`: the built-site step did not run `tests/direction-shell.test.ts`, so the `/preview/parts` built suite
   never ran in CI. **Fixed:** added.
3. The hero's muted lead on the Volt glow: 55 % Volt over Cloud brings it below 4.5:1, and no test caught it.
   **Fixed:** the glow is 30 %, and the test reads the share from the CSS and checks muted and Carbon on the glow's
   centre.
4. `Picture.tsx`: the comment still said "committed". **Fixed.**
5. The `dev` script did not make the pictures. **Fixed:** it runs `direction-images.mjs --if-missing`.

## Nits (left for step 5 or later)
- The score region keeps `tabIndex=0` from 640 px up, where it no longer scrolls: an empty tab stop. Step 5 touches
  this region.
- `.dx-pill-dark` lives in `direction-landing.css`, but `Pill` is a shared part. It moves to `direction.css` when a
  second page uses it.
- `/direction/*` have stable names and a one-day cache, so a changed source can serve the old picture for up to a
  day. Acceptable on a preview page; settle it at the switch.
- The heading-order test counts headings but cannot spot a skipped level.

## Checked and sound
- Build-time images: a fresh checkout, a changed source or a crash all rebuild. `site-build` installs
  devDependencies and runs prebuild.
- Static-site rules: one CSP rule matches `/preview`, which is `noindex`, outside the sitemap and `robots.txt`, and
  linked from no live page.
- Copy: every sentence traces to `en.json`.
