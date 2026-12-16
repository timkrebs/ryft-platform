## The site in the Direction design: decision and package (2026-12-15, web D33)

- **PR.** Branch `web/direction-d33`.
- **Done.** Web D33 records the owner's request of 2026-12-15: the Direction design replaces Signal Atlas (web D30)
  and the document layout (web D31) at the switch; the owner's four decisions (the name "RYFT", app pictures as
  images, the whole site moves together, the motion of the scroll films); the preview path `/preview/…`; the web
  type scale in one hand-written web file. The package is committed unchanged in
  `web/docs/work/2026-12-15-direction-web/` (handover, landing copy, owner's text, icons, wordmark, app images,
  reference pages).
- **Open.** Step 2: move `web/.app-ref` to the app's main (own PR), then generate the Direction tokens. The motion
  tokens question in D33 needs the owner before the motion step. Steps 3 to 9 follow, one PR each.
- **Deploy.** Nothing changes on the site: the merge adds documents under `web/docs/`, which the build does not
  read. `deploy.yml`'s `site` job runs for a change in `web/` and redeploys the same pages.
