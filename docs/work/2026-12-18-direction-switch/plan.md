# The Direction switch (web D33 step 10), 2026-12-18

Owner's go: 18 Dec, about 19:20, "go, starte die Umschaltung". Branch `web/direction-switch` from origin/main
866267e2, worktree `.claude/worktrees/direction-switch`. PR title: `web: the Direction design becomes the site; old
paths redirect`. It deploys on merge (`SITE_DEPLOY` on).

## Tickets

**T1 (web-engineer): the routes move.** Direction pages go to their final paths; the old landing (`(atlas)`),
the old `(en)` and `(de)` pages that the Direction pages replace leave routing; `global-not-found.tsx` becomes
the Direction 404. Hosting (`scripts/lib/hosting.mjs`) gets the `/preview` 301s and serves `/de`. The promoted
pages lose `noindex`; `/` and `/de` join the sitemap with hreflang. `web/CLAUDE.md` Homepage section and the
paper-palette sentence are rewritten (D33 says the switch PR does it). Web D38 records the calls.

**T2 (lead): review, PR, CI, STATUS.**

## Path table (target)

| Old path | Before | After |
|---|---|---|
| `/` | Atlas home | 200 Direction home (was `/preview`) |
| `/beta` `/faq` `/science` `/open` `/sticker` `/support` `/impressum` `/licenses` | old page | 200 Direction page, same path |
| `/privacy` (in force, no-cache) `/privacy/<v>` all versions, `/terms` `/terms/<v>` | old page | 200 Direction page, same path, same cache |
| `/day…` `/sleep…` `/insights…` `/journal…` `/train…` `/auth…` `/invite…` | open.html | 200 open.html, now Direction Open, no-store |
| `/h/<id>` | sticker.html | 200 sticker.html, now Direction Sticker, no-store |
| `/.well-known/apple-app-site-association` | AASA | unchanged |
| `/de` | 301 → `/` | 200 German Direction home (was `/preview/de`) |
| `/de/beta`, `/de/<doc>/<version>` | old German page | 200 Direction German page |
| `/de/privacy` `/de/terms` `/de/impressum` `/de/support` (drafts) | 301 → English | unchanged (301 → English) |
| other `/de/<p>` | 301 → `/<p>` | unchanged |
| `/preview` | Direction home | 301 → `/` |
| `/preview/<p>` | Direction page | 301 → `/<p>` (de: `/preview/de/<p>` → `/de/<p>`) |
| `/admin` | admin | unchanged |
| `/styleguide` | old styleguide | kept or 301 (engineer's call, recorded) |

## Acceptance criteria
1. Every row above holds on the Hosting emulator, proven by e2e (`make web-e2e`), including the 301 table.
2. `git merge-tree --write-tree HEAD 7bf5d8f8` (#431 head) and `… HEAD 988c88d9` (#430 head) report no
   conflict. No file in `content/legal/` changes; `PRIVACY_POLICY_VERSION` doesn't change.
3. `make web-test web-build`, `make web-e2e`, `make lint` green; brand check green; EN/DE parity tests green;
   Lighthouse covers `/` and `/de`.
4. `scripts/check-hosting.mjs` and the `site` job's live check agree with the new table.
5. No change under `../app`.

## Risks and rollback
- A path the app links to breaks: covered by the e2e table and the live curl loop after deploy.
- Rollback: revert the merge commit on main; `deploy.yml` redeploys the old site (Hosting also keeps the
  previous release: `firebase hosting:rollback` is the owner's, per OPERATIONS → The site).
- `/de` was a 301 with `max-age=3600`: browsers that cached it reach `/` for up to an hour.

## Needs the owner
- Nothing before merge except the merge itself. After it: the curl loop in the PR body.
- Satoshi's removal (D33 asks the owner first): not in this PR.
