The owner's go of 18 Dec ("go, starte die Umschaltung"): web D33 step 10. The Direction pages leave `/preview/…`
and become ryftlab.de at their final paths; the old landing (Signal Atlas, D30) and the old pages (D31) leave
routing; `/preview/*` redirects. Decision: web D38. Plan and review: `docs/work/2026-12-18-direction-switch/`.

## Old path → what it answers after the merge

| Old path | Before | After |
|---|---|---|
| `/` | Signal Atlas home | **200** Direction home (photo-led, #433's photographs and provenance kept) |
| `/beta` `/faq` `/science` `/support` `/impressum` `/licenses` | old page | **200** Direction page, same path |
| `/privacy` | text in force, `no-cache` | **200** Direction page, same text, `no-cache` |
| `/privacy/<v>` (all 7), `/terms`, `/terms/<v>` | old page | **200** Direction page, same text |
| `/open`, `/day…` `/sleep…` `/insights…` `/journal…` `/train…` `/auth…` `/invite…` | Open in RYFT, `no-store` for the app links | **200** Direction Open page, same caching |
| `/sticker`, `/h/<id>` | sticker fallback, `no-store` | **200** Direction Sticker page, `no-store` |
| `/.well-known/apple-app-site-association` | AASA | **unchanged** |
| `/de` | 301 → `/` | **200** German Direction home |
| `/de/beta`, `/de/<doc>/<version>` | old German page | **200** Direction German page (drafts stay `noindex`) |
| `/de/privacy` `/de/terms` `/de/impressum` `/de/support` | 301 → English (drafts) | **unchanged**: 301 → English until published |
| other `/de/<p>` | 301 → `/<p>` | **unchanged** |
| `/preview` | Direction home | **301 → `/`** |
| `/preview/<p>`, `/preview/de/<p>` | Direction page | **301 → `/<p>`, `/de/<p>`** (one hop) |
| `/preview/parts` | parts page | 301 → `/parts` (`noindex`, linked from nowhere) |
| `/admin`, `/styleguide` | | unchanged |
| unknown path | old 404 | 404 with the Direction 404 page |

Hosting's rules come from `web/scripts/lib/hosting.mjs` (no hand-edited `firebase.json`). `e2e/switch.spec.ts`
walks this table on the Hosting emulator; `scripts/check-hosting.mjs` (also the `site` job's live check) asserts it.

## What doesn't change
- No file in `web/content/legal/`, no `privacy-versions.json`, no `PRIVACY_POLICY_VERSION`.
- Satoshi stays (D33 asks the owner before removing it); the old views stay in the tree, unrouted (a clean-up PR).
- Nothing under `app/`.

## Open PRs this meets
- #430: merges cleanly (`git merge-tree`).
- #431 (draft, privacy 2026-12-22): no conflict in any legal text, but two **test** files conflict, because both
  PRs change the same assertions: `web/e2e/routes.spec.ts` (the sticker test: this PR writes "RYFT", #431 renames
  the sticker) and `web/tests/output.test.ts` (the privacy-alias block: this PR drops `index` from the
  no-hreflang list and matches the meta card's link `…">2026-12-17<`). Resolution when #431 rebases: keep #431's
  lines and apply the same two edits ("RYFT" in the sticker assertions; no `index`, `<` instead of `</a>`).

## On merge (`deploy.yml`, as on every push to main)
- `migrate`: no new migration. The services re-roll at this commit with no code change (skipped while
  `DEPLOY_HOLD_SERVICES` is set).
- `site` (`SITE_DEPLOY` on): builds, deploys to Firebase Hosting, runs `check-hosting.mjs` against ryftlab.de and www.

## What the owner should see on ryftlab.de
- `/` and `/de`: the photo-led Direction home (runner photograph, the Today screen in the iPhone frame), the
  sticky navigation with the language link; no "preview"/"noindex" marking.
- Science, Beta, FAQ, Support, the legal pages: the Direction shell; the legal texts word for word as before.
- `ryftlab.de/preview` lands on `/`. Browsers that cached the old `/de` → `/` redirect can see `/` for up to an hour.

## Live check after the deploy
```bash
for p in / /de /beta /de/beta /faq /science /support /impressum /licenses /privacy /terms /privacy/2026-12-17 \
  /de/privacy/2026-12-17 /open /sticker /day/x /h/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33 \
  /.well-known/apple-app-site-association /de/privacy /preview /preview/privacy /preview/de /preview/de/beta; do
  printf '%-44s %s\n' "$p" "$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' "https://ryftlab.de$p")"
done
```
Expected: `200` for everything down to the AASA; `/de/privacy` → `301 https://ryftlab.de/privacy`; `/preview` →
`301 https://ryftlab.de/`; `/preview/privacy` → `301 …/privacy`; `/preview/de` → `301 …/de`; `/preview/de/beta` →
`301 …/de/beta`.

Rollback: revert the merge commit (the next deploy ships the old site), or Firebase Hosting's previous release
(OPERATIONS → GCP → Deploy, roll back, rotate → The site).
