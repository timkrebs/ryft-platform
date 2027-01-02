# Review: the meal-photo spike (D0)

code-reviewer, static (Python and `sips` could not run in the session; CI runs the self-test). No blockers.

| # | Finding | Fix |
|---|---|---|
| 1 | `result` printed and stored raw: in prompt mode or on an invalid answer it could be a dish name | only an enum value is kept, otherwise `invalid` |
| 2 | A malformed answer (`null` items, a number body, `IncompleteRead`) could crash the run and lose every row; CSV and summary written only at the end | nutrient check only on schema-valid answers, every call guarded, CSV and summary written in `finally` |
| 3 | `tempfile.gettempdir()` is `$TMPDIR` on macOS, so `rm -rf /tmp/ryft-meal-spike-*` missed it; the dry-run folder was 0755 | defaults under `/tmp`; folders the script creates are 0700 |
| 4 | Bytes after EOI (an appended MPF or gain-map image with its own EXIF) survived the strip | cut at the first EOI after SOS; self-test with a trailing blob |
| 5 | `chmod 0700` on any `--out` | an existing non-empty `--out` is refused unless the script made it (`ryft-meal-` prefix); chmod only on folders it creates |
| 6 | Double rotation if `sips` bakes in the orientation of a HEIC and keeps the tag | the dry run prepares and keeps every photo; spike.md asks for one portrait JPEG and one portrait HEIC to be checked upright. Mirrored orientations (2, 4, 5, 7) handled |
| re-check | clean after the fixes; two nits: the `--out` help still said "temp dir", and an existing empty `--out` was not 0700 | both fixed |
| nits (first review) | means over 200s without usage; hand-quoted CSV; `energy`/`Energie` missing from the nutrient check; `no_food` column counts every photo | all fixed (`csv` module, means over answers with usage, the column renamed and cross-checked with `photos.txt`) |

## Review: prompt v2, the post-checks and `--compare`

code-reviewer, static plus the test script. No blockers.

| # | Finding | Fix |
|---|---|---|
| 1 | `labels_match` matched any substring both ways: Wein ~ Schweinebraten, Eis ~ Reis hid lost foods; labels under 3 letters (Ei) never matched | equal words, or a word of 4+ letters as the head or tail of a compound; words of 2+ letters; self-tests for Wein/Schweinebraten, Eis/Reis, Ei/Ei |
| 2 | `DRINK_RE` false positives (milk chocolate, coffee cake, smoothie bowl, Rotwein-Soße) and misses (Kakao, Pils, Radler, Spezi, Champagner, Spritz, plurals) | English drink words only as a label's last word, plural allowed; German stems not before a hyphen; the missed drinks added; spike.md calls it a rough metric (an ingredient juice at 5 ml still counts) |
| 3 | `--compare` checked only `photos.txt` | warns (terminal and `compare.md`) when provider, model, mode, `max_tokens` or sizes differ |
| 4 | A reused `--out` kept old `responses/` that `--compare` read as the new run's | a run clears `responses/`, `work/` and `compare.md` first |
| nits | no-item A counted as "every label found"; missing and invalid answers printed alike; `content: null` crashed `load_run`; no_food answers lowered items per photo; spike.md wording; the old step 3 now runs v2; the test header; summary asserts did not pin the caps columns | all fixed |
