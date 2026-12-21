# Codex task r1: the home's scroll moment, tighter and smoother (branch web/scroll-moment-tighten)

## Traps (read first)

1. **`make smoke` before the push.** A route that answers 500 is found there, not in CI. This Mac has no container
   runtime: the lead runs the gate and CI's `smoke`/`test` jobs are the proof. You don't push.
2. **A migration number, a decision number and a model version come from the head architect**, never from the next
   free one. This task needs none: don't add a `D<n>` anywhere, don't touch DECISIONS.md.

Also: CSS only plus its tests. No script on any public page (`script-src 'none'`), no new copy, no new media, no new
dependency. Tokens only (`var(--direction-*)`), never a hard-coded colour. Don't touch `Landing.tsx` markup, the
static stage in `direction-landing.css`, or anything outside the four files below. Don't run `npx prettier` (refused):
keep printWidth 110, single quotes, the files' existing style. Don't commit; the lead commits.

## Files you may change

- `web/src/styles/direction-motion.css` (the stage block, lines ~264–474, and one new nav rule)
- `web/tests/direction-motion.test.ts`
- `web/e2e/direction-landing.spec.ts` (only the "morning stage with scroll-driven motion" describe and its helpers)
- nothing else

Read first: `web/CLAUDE.md`, the stage block in `direction-motion.css`, the static stage in
`direction-landing.css` (lines 406–465 and 788–799), `Landing.tsx` lines 160–235, `direction.css` lines 136–210
(the glass bar), the two test files.

## 1. Tighter (in the `@media (min-height: 520px)` stage block)

- `--dl-run`: `140svh` below 760px wide, `170svh` from 760px (was 200 / 260). `scroll-margin-top` formula unchanged.
- **Ink.** Heading, body, ring labels, caption and the time row are inherited text. Give `.dl-morning` a scroll-linked
  `color` that is Pure over the night and Carbon over the morning, switching in ONE step (no interpolation) at the
  point where both inks have equal contrast against the fading sky:
  ```css
  @keyframes dl-ink {
    from { color: var(--direction-pure); }
    45.8% { color: var(--direction-pure); animation-timing-function: step-start; }
    to { color: var(--direction-carbon); }
  }
  .dl-runner > .dl-morning:not(:focus-within) {
    animation: dl-ink 1s linear both;
    animation-timeline: --dl-stage;
    animation-range: contain 20% contain 80%;   /* the sky's own range, so 45.8 % of it is p = 47.5 % */
  }
  ```
  (Why 45.8 %: the sky layer is Carbon #151515 at opacity s over Cloud #f2f2f4; white and Carbon have equal
  contrast, 4.27:1, where the composite's luminance is 0.196, i.e. s = 0.542. With the sky linear over 20–80 %,
  that is 45.8 % into the range. Put this reasoning in a short comment.) Note `.dl-morning` already has
  `isolation`, `display: grid` etc. in the pinned rule; add the animation in its own rule with the focus exclusion.
- In the pinned stage only, the ring track follows the ink: `.dl-morning .dl-ring-track { stroke:
  color-mix(in srgb, currentColor 14%, transparent); }` (static stage keeps its Carbon 14 %).
- **Heading and body are present from the first frame**: remove `h2` and `p` from the `dl-copy` fade rule.
- Windows (all `animation-range: contain A contain B`, timing **linear**, `both`):
  | what | range | keyframes |
  |---|---|---|
  | `.dl-sky` | 20% – 80% | opacity 1 → 0 (`dl-sky`, now `linear`, not ease-in-out) |
  | `.dl-glow` | 30% – 100% | `dl-glow` unchanged (0, 1 at 45 %, 0) |
  | 23:38 (`.dl-hours > span:first-child`) | 0% – 30% | `dl-hour-night`: 1 until 50 %, 0 at 100 % |
  | 03:00 (`.dl-hours > span:last-child`) | 14% – 44% | `dl-hour-small`: 0, 1 from 25 % to 65 %, 0 at 100 % |
  | 07:10 (`.dl-time > time`) and the chapter word (`.dl-time > span:not(.dl-hours)`) | 48% – 78% | `dl-hour-morning` (0, 1 from 35 %) |
  | Recovery arc | 10% – 50% | `dl-ring` |
  | Sleep arc | 25% – 65% | `dl-ring` |
  | Strain arc | 40% – 80% | `dl-ring` |
  | each ring's `.dl-ring-text` | its ring's `--dl-from` to `calc(var(--dl-from) + 15%)` | `dl-copy` |
  | `.dl-rings > small` (sample caption) | 10% – 25% | `dl-copy` |
  The chapter word now uses `dl-hour-morning` (opacity only), not `dl-copy`. Keep `dl-copy` (opacity + translateY)
  for the ring labels and caption. Remove keyframe percentages/rules that become unused. p 80–100 % is the rest:
  the finished morning holds.
- Spacing: `.dl-morning .dl-time` margin-bottom `clamp(12px, 2.5svh, 28px)`; below 760px `.dl-morning .dl-rings`
  margin-top `clamp(16px, 3svh, 32px)`; `.dl-morning h2 + p` margin-top `0.8em` in the stage.
- **Desktop layout (≥ 760px, pinned stage only, i.e. inside this block):** one block. Grid columns stay `48% 44%`
  with the 8 % gap; `.dl-time` spans both columns (row 1); `h2` column 1 row 2; `p` column 1 row 3 (align-self
  start); `.dl-rings` column 2, rows 2–3 (`grid-row: 2 / span 2`), `align-self: center`, `margin-top: 0`. Set
  `align-items: start` on the pinned `.dl-morning` (the static rule says center). The rings keep three across.
  Override the static rule `.dl-morning > .dl-rings { grid-column: 1/-1 }` with a selector at least as specific.
- Update the long comment above the stage keyframes: the new windows table, the runner heights, the ink step, the
  linear timing and why (a scroll-linked ease with a steep start turns one wheel notch into most of a beat).

## 2. Smoother: the glass bar over the stage

Inside the same `@media (prefers-reduced-motion: no-preference) { @supports (animation-timeline: view()) { … } }`,
next to the stage rules (inside `@media (min-height: 520px)` too, since the runner only exists there):
```css
.dl-page { timeline-scope: --dl-stage; }
@keyframes dl-glass { from, to { -webkit-backdrop-filter: none; backdrop-filter: none; } }
.dl-page .dx-nav:not(:focus-within),
.dl-page .dx-nav:not(:focus-within)::before { animation: dl-glass 1s linear; animation-timeline: --dl-stage; animation-range: entry 90% exit 90%; }
```
(The blur sits on the bar from 960px and on its `::before` below; both lose it.) No fill mode: outside the range the
bar is the usual glass. The tint's opacity stays as it is (Carbon 80 %, 95 % on phones), so the bar's colour does
not change at the edges; over the flat sky a blurred and an unblurred backdrop look the same. Comment: while the
runner is under the bar, no live blur of a full-screen layer that changes every frame; the range is the runner's top
edge at 10 % of the screen to its bottom edge at 10 %.

## 3. Tests

`web/tests/direction-motion.test.ts`, "only animates the properties allowed by the films": additionally allow
`color` only in `@keyframes dl-ink`, and `backdrop-filter`/`-webkit-backdrop-filter` only in `dl-glass`. Nothing else widens. Add one assertion that `dl-ink` exists and its step is `step-start`. Check the
other tests in the file still hold with the new rules (focus exclusion on every `.dl-` selector that animates, guards
around `timeline-scope`).

`web/e2e/direction-landing.spec.ts`, describe "the morning stage with scroll-driven motion":
- `stageState` also returns `ink`: the computed `color` of `.dl-morning h2` and `.dl-morning > p` as `[r,g,b]`.
- "draws the rings in order and lifts the night": at p = 0 the heading's opacity is 1 (it no longer fades in); at
  p = 0.5 Recovery is at its final offset, Sleep and Strain are part-way (strictly between final and 100), and Sleep
  is further along than Strain (drawn share `(100 - offset) / (100 - final)`); at p = 1 unchanged.
- Replace "shows dark text only over a light sky …" with: at each step of 40, composite the sky over Cloud in sRGB
  (`bg = s * carbon + (1 - s) * cloud`, carbon `#151515`, cloud `#f2f2f4`, channels /255), WCAG relative luminance,
  and expect the contrast of both h2 and p against it ≥ 4.2 (message with `p`). Keep the hours check (`hours > 0.5`
  → `sky > 0.6`).
- "pins …": unchanged (the runner is still > 1 screen and ≤ 3 screens).
- The static-state describe stays as it is.

## 4. Before you finish

- Run `make web-test web-build` from the repo root (typecheck, ESLint, Prettier check, brand, Vitest, build). Fix
  what fails. Your sandbox can't bind ports, so don't run `make web-e2e`; the lead runs it.
- Then read your own diff against these review classes and say for each: flags/rollouts/config (7): the static state
  for reduced motion / no support is unchanged; what the user reads (10): no copy changed, contrast as tested; the
  others (consent, stale state, account switch, once only, offline queue, failure paths, secrets/logs, numbers) are
  not applicable to a CSS change — confirm nothing in your diff touches them.
- Report: the diff summary, the `make web-test web-build` last lines, anything you could not do.
