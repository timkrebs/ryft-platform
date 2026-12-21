# Review: scroll moment tightened

## code-reviewer, round 1 (on Codex r1's diff, uncommitted)

No blockers.

Should fix:
1. Contrast test ignores the horizon glow (Pure 34 %, ~0.5 of peak at the flip); ring labels and caption inherit the
   ink and sit in the glow, ~3.9:1 for the Strain label at p ≈ 46 % on a phone. Fix: glow starts after the flip
   (`contain 48%`), and check `.dl-ring-text` and `small` too.
2. Body text < 4.5:1 around the flip (4.27:1 is the floor for two fixed inks). Fix: the sky jumps in the same step
   (opacity ≈ 0.558 → ≈ 0.525 at 45.8 %), so both inks stay ≥ 4.5:1.
3. `exit 90%` keeps the blur off while the finished stage slides under the bar after p = 1 (sharp ghost through the
   80 % tint). Fix: end at `exit 0%`.
4. Nothing checks the bar's blur; a broken `timeline-scope` would pass silently.

Nits:
- Two pinned rules win only by file order against the static ones (equal specificity). Use `.dl-runner > .dl-morning > …`.
- `expect(start.heading).toBe(1)` is vacuous now (no opacity animation on h2).
- The `color` flip runs on the main thread, the sky's opacity on the compositor: under jank the flip can lag a frame.

Checked and sound: grid placement, static state untouched, range semantics, `timeline-scope` resolution, contrast
maths (4.27:1, s = 0.542, 45.8 %, p = 47.5 %), focus exclusions, ring order at p = 0.5, the D33 paragraph.

## code-reviewer, round 2 (re-verify on 80deaeee)

All six fixes verified, no new blocker: joint 45.8 % step (4.59:1 Pure at s = 0.565, 4.64:1 Carbon at s = 0.515),
glow from 48 %, blur off only `contain 0–100%`, every pinned selector strictly more specific than its static rule,
rows 3–4 not stretched (§12.5 step 4), e2e loop not vacuous. Minor gaps, accepted: labels mid-fade are scored as if
opaque (a fading label is not read); no e2e size ≤ 640 px high for the short-phone rule (static padding restored
there, checked by arithmetic).

### Lead's disposition (round 1)
All four should-fix items and the first nit go back to Codex (round 2). The vacuous assertion becomes a visibility
check via the contrast loop (kept as is, the loop is the test). The main-thread flip: accepted, noted in the PR.
