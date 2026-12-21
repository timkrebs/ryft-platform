# ryftlab.de: the "R" tab icon and a real /favicon.ico (2026-12-21)

Brief: head architect, 21 Dec. The owner sees a pixelated "R" in a Safari tab and chose (b): a single clear R like
the app's onboarding tile. Branch `web/favicon-r` from origin/main 441ddcff, worktree `.claude/worktrees/favicon-r`.

## Ticket (lead, one builder's worth; reviewer: code-reviewer)
- `web/scripts/lib/monogram.mjs` (new): parse the app's `Ryft/Direction/Design/Generated/DirectionWordmark.swift`
  at `web/.app-ref` (903cc9ad; the file is there), take its first glyph (the R and its leg), read the tile (60 pt,
  radius 19) from `DirectionOnboardingMetrics.swift` and carbon/volt through `direction-colors.mjs`; draw the SVG;
  write an ICO of PNG entries; version the icon URLs by the files' hashes.
- `scripts/icons.mjs`: tab icons from the monogram (SVG at the tile's 60 units; each PNG rendered from the vector at
  16, 32, 48 with the R's box on whole pixels; `favicon.ico` = those three PNGs); touch, 192, 512 and maskable
  unchanged (byte-identical); `config/app-icon.json` gains `monogram` and `version`.
- Links: the three PNGs plus `favicon.svg` (`type="image/svg+xml"`, `sizes="any"`); `favicon.ico` not linked
  (browsers ask for it on their own). Science guide (docs.ryftlab.de) copies the SVG and ICO too.

## Acceptance criteria (each a test)
- The PNGs are 16/32/48, transparent outside the rounded tile, carbon tile, volt R (`tests/app-icon.test.ts`).
- `favicon.svg` is a vector path and equals the drawing from the app at the pin; each PNG matches the vector
  drawn at its size (premultiplied, ±8) (drift tests; fail in CI without the app).
- `favicon.ico` holds the three PNGs byte for byte; the export has it at both roots (`tests/output.test.ts`);
  the Hosting emulator serves `/favicon.ico` and `/favicon.svg` 200, image types, a day's cache (`e2e/hosting.spec.ts`).
- `?v=` = hash of the committed icon files (`tests/app-icon.test.ts`); every page links it (`tests/output.test.ts`,
  `tests/public-brand.test.ts`).
- CSP, static export and the touch/manifest/OG icons unchanged.

## Choices to confirm (owner / head architect)
- The R is 62.5 % of the tile's side (10/20/30 px), larger than in the app's tile (about a third), so it reads at 16 px.
- The decision entry needs a web D number from the head architect (`decision-draft.md`).

## Rollback
Revert the PR; the next deploy serves the old files. `/favicon.ico` then 404s again.

## Needs the owner
Merge (it deploys the site via `deploy.yml`'s `site` job). Safari: see the PR body.
