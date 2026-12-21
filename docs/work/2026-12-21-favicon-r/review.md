# Review: web/favicon-r (the R tab icon)

Reviewer: code-reviewer (read-only), round 1, 2026-12-21, on the uncommitted change over origin/main 441ddcff.
Verdict: no blockers.

| # | Class | Finding | Outcome |
|---|---|---|---|
| 1 | should-fix | No decision entry; web D39 still says the browser icons come from `AppIcon-Light.png` and that the artwork hash versions icon URLs. | Not numbered here: decision numbers come from the head architect (review class 9) and the brief gave none. The draft entry is in `decision-draft.md`; open question in the PR. |
| 2 | should-fix | The PNG drift test compared straight RGBA with a tolerance of 8; at low alpha a one-step AA difference between macOS arm64 and Linux x64 can move RGB a lot. | Fixed: compares premultiplied colour and alpha. |
| 3 | nit | The Swift parser matched one-line calls only; a wrapped `path.` call would be skipped silently. | Fixed: every `path.` line other than `path.applying` must be a parsed call, else it throws; unit test added. |
| 4 | nit | `bounds()` uses control points; a future glyph could be off-centre unnoticed. | Fixed: the drift test pins the real R's box at the pin. |
| 5 | nit | At 16 px the stem's right edge falls at 5.77 px. | Accepted: cosmetic; owner looks at the tab. |
| 6 | nit | The version leaves out `site.webmanifest` (it holds the version). | Accepted: by construction; unchanged behaviour. |
| 7 | nit | Gate logs in `docs/work/…`. | Not committed. |

Checked and sound (reviewer): the R is the first subpath plus its leg, the Y's stem stops the glyph; nonzero fill keeps the
counter empty and the stem/bowl overlap filled; centring and heights (10/20/30 px); ICO header, entries and offsets
(Hosting serves `image/vnd.microsoft.icon`); touch, install and OG files byte-identical; CI's full app checkout and
the `CI` guard; the SVG link last with `type="image/svg+xml"`; CSP untouched (`img-src 'self'`).
