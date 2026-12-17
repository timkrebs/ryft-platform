# Review: Direction documents and support (step 8)

## code-reviewer (read-only), 2026-12-16, on the uncommitted change

No legal text changes today. Findings, most severe first:

1. **Should fix.** `brand()` ran on the front-matter title (`Documents.tsx`, the `h1` and `<title>`), and the test
   branded the live side too, so a title with a lowercase "ryft" would change and still pass.
   **Lead:** fixed. The title is the front matter's, unchanged, in the `h1` and `<title>`; the test compares it
   with the live `h1` exactly.
2. **Should fix.** No proof that the built-site test ran on a fresh build, or that Lighthouse passed on the new URLs.
   **Lead:** not a code defect. After `make web-build` the lead ran `npx vitest run tests/direction-documents.test.ts`
   (41 passed, none skipped). The first `make web-e2e` run passed Lighthouse's assertions on 13 URLs, including
   `/preview/privacy` and `/preview/support`. The final run is recorded in the status fragment.
3. **Nit.** The body comparison is text only (whitespace collapsed; emphasis and list structure not compared). Both
   sides compile the same MDX with GFM. **Lead:** accepted as is; wording is what the rule protects.
4. **Nit.** The licence credits (BLS citation, CC BY line) are not compared with the live page.
   **Lead:** accepted; same strings as `Licenses.tsx`, rendered with `brand()` on non-legal UI copy.
5. **Nit.** `direction-documents.ts` doesn't check a single document's front-matter version as `legal.ts` does.
   **Lead:** accepted; the static params come from that version.
6. **Nit.** `direction-documents.css` repeats the motion curve and entry values of `direction-motion.css`.
   **Lead:** left for the switch, when the motion files are consolidated; #420 edits `direction-motion.css`.

Checks reported clean: front-matter facts and notices match `Legal.tsx`; the support intro/topics split drops
nothing; drafts only at permalinks, noindex, no discovery entry, no link in from live pages; link rewriting never
targets a German draft or a missing page; motion guards, focus, transform/opacity only, token colours; CI list.
