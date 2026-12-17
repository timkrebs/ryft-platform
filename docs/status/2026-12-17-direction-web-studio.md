## Direction studio preview in English and German (2026-12-17, RFT-236 W, web D37)

- **PR.** #433 uses branch `web/direction-studio` from `c6c354d1`.
- **Done.** The preview includes the bilingual landing, keyboard score selector, photographic derivatives and
  localized links to beta and published documents. The sticky bar keeps all links visible on mobile.
  The dawn photograph appears on the homes and social cards. Four time links take readers from
  morning scores through the journal and workout to sleep. CSS respects reduced motion.
  Both homes work without JavaScript and have visible MobileApplication text, localized social
  cards, self canonicals and reciprocal language links. The preview Science page keeps model
  2026.12.4 and omits the former Today placement claim. Public routes, legal sources, robots,
  sitemap and CSP stay unchanged.
- **Review** the static export with `cd web && npm run preview` at `/preview` and `/preview/de`.
  Run `make web-test web-build web-e2e` from the platform root for the export and Hosting checks.
  The hero uses the original Figma Today screen and Apple’s black iPhone 18 Pro portrait frame.
  Only the finished responsive composites belong in the site. See the artwork handoff in `web/README.md`.
  Local `make smoke` needs the container stack. Neither Docker nor Podman was available.
- **Open.** A public switch still needs separate approval. Follow the checklist
  in `web/README.md`, including the bare `/de` redirect and cache rule. Verify the illustrative Strain
  percentage and Fuel label against the shipping app before publication. The preview stays noindex.
- **Deploy.** No manual step is needed. No release or flag change is requested. After a separately approved
  merge, verify the existing workflow with `gh run list --workflow deploy.yml --branch main --limit 1`.
