# Direction web, step 6: the Beta page, both states, English and German (RFT-236, package W)

Brief: head architect, 2026-12-16. Stacked on #415 (`web/direction-motion`, 2f707693, green, open). Branch
`web/direction-beta`, worktree `.claude/worktrees/direction-beta`. One PR: `web: the Direction Beta page, before and
after the launch, in English and German`.

## Ticket B1 (Codex writes, the lead verifies)

Build `/preview/beta` (English) and `/preview/de/beta` (German) in the Direction design from
`web/docs/work/2026-12-15-direction-web/reference/beta-{desktop,mobile}.png`, with the site's own Beta copy in full.

Acceptance:
1. Both states render from the same build-time switch as live `/beta` today (`isBetaOpen(BETA_OPEN, TESTFLIGHT_URL)`,
   web D27): **from** = repository variables `BETA_OPEN=1` AND `TESTFLIGHT_URL` set; otherwise **before**. No date in
   the code.
2. Before: no TestFlight button, no join steps, no link that leads nowhere; "When it opens" card with the site's
   text; pill and lead say "January 2027".
3. From: "Open in TestFlight" button = the `TESTFLIGHT_URL` value; four step cards; the Apple Health steps from
   `trackers.json` in full.
4. Every source of `src/content/trackers.json` with its table and limits, chosen with native radio inputs (no
   script, no form element); each source readable with CSS off and with the keyboard.
5. German page: `lang="de"`, every string from `messages/de.json`, key parity holds, the brand rule passes.
6. noindex, not in sitemap or robots.txt, linked from no page outside `/preview/`, no `<script>`, marketing CSP
   unchanged, no new request, cookie, form or storage.
7. Motion only inside both guards; with reduced motion and without scroll timelines everything is visible.
8. axe clean, no horizontal overflow at 390/768/1024/1440, visible focus, skip link, contrast ≥ 4.5:1.
9. `make web-test web-build` and `make web-e2e` pass.

## Decisions taken by the lead (owner's rule D9, 2026-12-15)

- **Switch unchanged.** The page switches the way `/beta` does: a build-time pair of repository variables, not the
  clock. "From" needs both `BETA_OPEN=1` and `TESTFLIGHT_URL`. The honest fallback for "from without a link" is the
  before state's text (no steps that end in a missing link, no dead button). Reason: web D27 / #312 r1 chose that
  pairing so nobody is told to "open the RYFT link" while no link exists; a date switch would need a rebuild on the
  day anyway (static export) and could not know whether the link exists.
- **Date.** "1 January 2027" → "January 2027" in the Beta strings (en, de) and the landing label. This also changes
  the live `/beta` and `/de/beta` text: after the owner's move to 12 January, "opens on 1 January" would be false.
  The privacy texts' sentence "planned for 1 January 2027" is legal text and is **not** touched (open point for
  the owner).
- **Before-state hero.** The block `199:2562` could not be read (Figma tools refused headless). Before the launch,
  the hero keeps only the "Support" button, and the "How to join" section becomes one card "When it opens" with the
  site's two sentences.
- **German shell.** A second root layout (`(direction-de)`, `lang="de"`) serves `/preview/de/beta`; the nav and
  footer take a locale. The few shell strings German lacks (join button, footer group titles, FAQ, copyright) are
  translations of existing English labels, not new copy.
- **No new decision number.** Recorded as a paragraph under web D33, as step 5 did.

## Risks

- Changing shared Beta strings touches the live pages (merge deploys the site). Mitigation: built-site tests for
  `/beta` and `/de/beta` in both states.
- A second root layout under `/preview/` must still be noindex and absent from sitemap and robots.

## Rollback

Revert the PR; the live `/beta` returns to "1 January 2027".

## Needs the owner

On 11 January 2027 set the repository variable `TESTFLIGHT_URL` (the public link). Alone it keeps the before state.
On 12 January set `BETA_OPEN=1`, run `ci.yml` and then `deploy.yml` on `main` (docs/OPERATIONS.md → The site).
Once both variables are set, any deploy opens the page. Nothing for this PR.
