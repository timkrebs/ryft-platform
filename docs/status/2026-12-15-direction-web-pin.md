## The site in the Direction design: the app pin (2026-12-15, web D33)

- **PR.** Branch `web/app-903cc9a`.
- **Done.** `web/.app-ref` moves from `ea52758` to `903cc9a` (app main at #245; 79 commits, with
  `Ryft/Direction/Design/`). `make web-tokens` adds the app's 16 new colour sets (`ryft-*`: paper, panel, ink,
  line, muted, forest and the score primaries and tints) to `tokens.{css,json}` and `swatches.css`; nothing is
  removed. `config/app-packages.json` follows the app's `Package.resolved`: posthog-ios 3.98.2 and sentry-cocoa
  9.36.1 are new, supabase-swift 2.55.8 and swift-asn1 1.7.6 moved, so `/licenses` lists them at this merge.
  `make web-build` passes; `make web-test` fails only on the icon test.
- **Open.** The app's icon changed in the same app PR that added the Direction folder (#234), so no app commit
  has the Direction design with the old icon. `tests/app-icon.test.ts` fails until `npm run icons` and
  `npm run og` run at this pin; the headless session that made the branch could not run them. Running them
  changes the live site's touch and manifest icons and its social card at this merge, before the switch: the
  owner decides (see the PR).
- **Deploy.** The merge ships it: `deploy.yml`'s `site` job deploys the site; no page uses the new colours yet.
