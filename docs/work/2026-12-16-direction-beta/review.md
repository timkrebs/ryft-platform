# Review: Direction web step 6, the Beta page (9167672e)

code-reviewer, 2026-12-16, read-only. **No blockers.**

## Should fix
1. **The final CSS was not what the gate tested.** `overflow-wrap: break-word` + `hyphens: auto` in
   `web/src/styles/direction-beta.css` landed after the build and e2e run. `break-word` does not shrink min-content,
   so a long German compound could overflow at 390 without a hyphenation dictionary. → Rebuild and rerun e2e.
   **Lead:** rerun on the final commit (below).
2. **"on that day" lost its day.** `beta.preLaunch.joinBody` follows "opens in January 2027"; "that day" points
   nowhere (live `/beta`, `/de/beta`, both previews). → "when it opens" / "sobald sie startet".
   **Lead:** fixed in both message files.
3. **The open state never runs in a browser.** CI builds without `BETA_OPEN`, so the open-state branch of
   `e2e/direction-beta.spec.ts` skips. → Run an open-state build locally once and record it.
   **Lead:** see the status fragment for the result.

## Nits
4. "Just my iPhone" (a tracker name in `trackers.json`) shows in English on the German page; live `/de/beta` does
   the same. **Lead:** left; it is shared data with the live page, noted as open.
5. Metadata used `open`, the body `joinUrl`: with `open=true` and no URL (unreachable through `BETA_OPEN`) they would
   disagree. **Lead:** both now use the same derived value.

## Checked and sound
State switch; German strings from `de.json` (key parity typed and tested); `content/legal/**` untouched; noindex,
not in sitemap/robots, not linked from outside `/preview/`, no script, `hosting.mjs` and CSP unchanged; the `/de`
redirect does not catch `/preview/de/beta`; English shell defaults unchanged; motion inside both guards with a
fallback test; picker radios in a fieldset with a legend, all panels without `:has()`, 3 px Carbon focus; no
Volt/green/orange text; the built-site test is in ci.yml; wellness line present, no medical claims.
