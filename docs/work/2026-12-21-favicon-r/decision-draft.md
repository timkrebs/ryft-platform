# Draft for web/docs/DECISIONS.md (number from the head architect; amends D39's tab icon)

## D?? — The tab icon is the R monogram (2026-12-21)

The tab icons are a Volt "R" on a Carbon rounded tile, the mark of the app's onboarding tile, at the owner's
choice: the RYFT wordmark tile scaled to 16 and 32 px blurred into one pixelated glyph. The touch, install and
maskable icons and the OG card keep the wordmark tile (D22, D34, D39).

- **Source.** The R is the first glyph of the app's generated `DirectionWordmark.swift` (the Figma export's vector):
  the first subpath and every following one that starts inside its box. The tile is
  `DirectionOnboardingMetrics.deviceTile` and `.deviceRadius` (60, 19), the colours carbon and volt from
  `DirectionColor.swift`. Nothing is typed in the site; `scripts/lib/monogram.mjs` reads them at `.app-ref`.
- **Size.** The R is 62.5 % of the side (10, 20 and 30 px high), larger than in the app's tile (a title style,
  about a third), so it reads at 16 px. Its box's left and top edges sit on whole pixels at each size.
- **Files.** `favicon.svg` is the vector (60 units). `favicon-16/32/48.png` are each rendered from it at their size,
  transparent outside the rounded tile. `favicon.ico` holds the three PNGs as PNG entries and is not linked:
  browsers ask for `/favicon.ico` on their own, and the 404 kept Safari on an old icon. The SVG is linked last with
  `type="image/svg+xml"`.
- **Version.** Every icon URL's `?v=` is the first 12 hex of a SHA-256 over the icon files' hashes (it was the app
  icon's hash, which the R doesn't move). `config/app-icon.json` records it with the R's source and hash, and
  `tests/app-icon.test.ts` checks both and redraws the files from the app.
- The CSP and the static export are unchanged (`img-src 'self'`).
