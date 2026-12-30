## Current iPhone mark on the apex site (2026-12-30)

- **PR.** `web/current-app-favicon` uses the icon from app #294. The default icon and vector still match the app's main branch.
- **Done.** Generated the tab, touch, install and share images from the same app version. Updated the cache key and compared the R with the default iOS artwork. The app pin also adds the launch-cloud swatch.
- **Open.** Confirm the versioned icons and the ICO on the public host after deployment.
- **Deploy.** Merge after green checks. The site job publishes through `deploy.yml`. Run `gh run list --workflow deploy.yml --branch main --limit 1` and `gh run watch RUN_ID --exit-status`. Check the live fallback with `curl -fsS https://ryftlab.de/favicon.ico | cmp - web/public/favicon.ico`.
