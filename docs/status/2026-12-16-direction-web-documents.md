## The site in the Direction design: Documents and Support (2026-12-16, web D33 step 8)

- **PR.** Branch `web/direction-documents`, base `main` at d4f02440 (#413). #420 (Science) was still open, so this
  branch does not stand on it (different pages). It leaves #420's files alone; its edits to `lighthouserc.json`
  and `web/docs/DECISIONS.md` sit apart from #420's, so the two should merge without a text conflict. The plan
  and the review are in `docs/work/2026-12-16-direction-documents/`.
- **Done.** In the Direction design, noindex, not in the sitemap or robots.txt, linked from no live page, no
  script, the marketing CSP unchanged:
  - `/preview/privacy` and `/preview/terms` with every English version permalink, `/preview/impressum`,
    `/preview/support` and `/preview/licenses` (each component with its version and licence);
  - in German, `/preview/de/privacy/2026-12-17` and `…/2026-12-08`, `/preview/de/terms/2026-11-26`,
    `/preview/de/impressum/2026-12-11` and `/preview/de/support/2026-11-26`, all drafts with their banner.
  - The legal text is compiled from the live MDX files with no text transform. Version, effective date, status,
    version note, draft note, earlier versions, the archived note and the TODO(user) markers follow `Legal.tsx`.
    The titles are the front matter's, unchanged.
- **Decided under D9** (web D33, "Settled in step 8").
  - German is served only at the version permalinks, as the live publication rule (web D27) does for drafts.
  - Licences are English only (web D27). The page keeps the Satoshi and photograph lines until the switch.
  - The meta card uses the live strings, so the drawn "Status" label is not added.
  - Every document gets "On this page" (drawn only on Support).
  - Links inside the text point into the preview where a preview page exists.
  - The shared footer still links to the live documents. Changing it now would collide with #420, which edits
    the shell and its tests.
- **Differences from the references** (1440 and 390):
  - Full texts, as the handover asks: Support has all ten topics, the whole intro as the lead, and every step.
  - The meta card reads "Version 2026-12-17 (the app asks for your consent to this version)" and "In force since
    16 December 2026" (live wording). The reference draws "Version / Status / Not yet in force", from when the
    English text was a draft.
  - The previous-version links list every published version (six), not two.
  - Support's step cards carry an icon tile. Its draft banner (German) sits under the lead.
  - The "Email support" buttons appear only when `SUPPORT_EMAIL` is set, as live. `deploy.yml` requires it, so
    production shows them; a local build without it does not.
- **Tests.** `web/tests/direction-documents.test.ts` (built site; added to CI's built-site step): 18
  preview/live pairs with equal body text, headings, TODO markers, link texts, titles, version and status lines,
  draft and archived notes. It also covers every licence row, isolation, the CSP rule, and contents equal to the
  `h2`s. `web/e2e/direction-documents.spec.ts`: seven pages at 390, 768, 1024 and 1440 (axe, overflow, skip link,
  CSP, no storage, cookie or foreign request, still with reduced motion and without scroll timelines, every
  same-origin link answers 200). Lighthouse covers `/preview/privacy` and `/preview/support`.
- **Open.**
  - Point the shared footer at the document previews once #420 is merged (one PATHS change plus the shell, beta
    and landing link tests).
  - The motion values in `direction-documents.css` repeat `direction-motion.css`: consolidate at the switch.
  - `make smoke` can't run on this Mac (no container runtime). CI's smoke job is the proof.
- **Next.** Step 9 (FAQ, Open in RYFT, Sticker, Page not found) after the owner merges this PR.
- **Deploy.** A merge deploys the site through `deploy.yml`'s `site` job (when `SITE_DEPLOY` is on). Only new
  preview pages are added; no live page and no service changes.
