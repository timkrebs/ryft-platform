# Coach D0: the meal-photo spike on Vertex AI `eu`

Package D0 of the coach build brief (2026-12-03, sections 4.3, 5.1 and 5.2). One question before the contract:
does Claude on Vertex AI's **`eu` multi-region** take a JPEG inline, with a structured answer, fast and cheaply
enough to design meal capture from a photo around it? The owner runs it with his own identity on his own photos.
Nothing here touches product code, data, Terraform or a flag. No photo enters the repository.

**Stop rule.** If image input fails on `eu`, stop. Do not fall back to the global endpoint or to another
provider. The result goes on the "Needs you" list.

**Changed by the owner on 2026-12-04.** Vertex refuses every call: the project's quota for Claude on `eu` is 0
and Google denies increases automatically. Meal recognition is tested and tuned on the **direct Anthropic API**
now and moves to Vertex `eu` later. The boundary is in "The direct Anthropic API" below. The stop rule still holds
for user data: nothing but the owner's own photos goes anywhere but Vertex `eu`.

Script: `scripts/spike/meal-photo.py` (standard library; `sips` on macOS). Its pure parts are checked in CI by
`scripts/tests/meal_photo_spike_test.sh` (`--self-test` and both providers' dry runs: no network, no `sips`; a
fake key must not appear in the dry run's output; prompt v1 pinned, the post-checks and `--compare` on fake
runs). The real run's key handling is checked by reading the code:
the key goes into the request headers only, errors record their type and never their text, redirects are not
followed.

## What the documentation says (read 2026-12-03)

Sources, all read on 2026-12-03:

- [A-V] Claude on Vertex AI: https://platform.claude.com/docs/en/build-with-claude/claude-on-vertex-ai
- [A-SO] Structured outputs: https://platform.claude.com/docs/en/build-with-claude/structured-outputs
- [A-VI] Vision: https://platform.claude.com/docs/en/build-with-claude/vision
- [A-P] Pricing: https://platform.claude.com/docs/en/about-claude/pricing
- [G-UC] Use Claude: https://docs.cloud.google.com/vertex-ai/generative-ai/docs/partner-models/claude/use-claude
- [G-H] Claude Haiku 5.5: https://docs.cloud.google.com/vertex-ai/generative-ai/docs/partner-models/claude/haiku-5-5
- [G-PM] Partner models, endpoints: https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/use-partner-models.md.txt
- [G-L] Locations: https://docs.cloud.google.com/vertex-ai/generative-ai/docs/learn/locations
- [G-PR] Price list: https://cloud.google.com/vertex-ai/generative-ai/pricing (could not be read: rendered by script)

### The route

| Fact | Value | Source |
|---|---|---|
| Model ID | `claude-haiku-5-5` | [G-H], [A-V] |
| Haiku 5.5 availability | `us` and `eu` multi-region, global | [G-H] |
| Input types | "Text, Image, PDF" | [G-H] |
| Regional endpoints | serve Sonnet 4.6 and older only | [A-V] |
| `eu` host | `aiplatform.eu.rep.googleapis.com`, `locations/eu` in the path | [G-L], [G-PM], [A-V] |
| Method | `POST https://aiplatform.eu.rep.googleapis.com/v1/projects/PROJECT/locations/eu/publishers/anthropic/models/claude-haiku-5-5:rawPredict` (`:streamRawPredict` to stream) | [G-UC], [G-PM], [A-V] |
| Model in the body | no: the URL names the model | [A-V] |
| `anthropic_version` | in the body, not a header: `vertex-2023-10-16` ([G-PM], [A-V]) or `2026-10-21` ([A-V], its examples) | [A-V], [G-PM] |
| Supported | Messages API, prompt caching, thinking, tool use, citations, **structured outputs**, fast mode | [A-V] |
| Not supported | Files API and URL image sources, Message Batches | [A-V] |
| Images on this route | base64 only | [A-VI] |
| Enable first | the Model Garden card, **Enable**; needs the Consumer Procurement Entitlement Manager role | [G-UC], [G-PM] |
| EU quota | dedicated multi-region quotas (`EuOnlinePredictionInputTokensPerMinutePerBaseModel` and others); defaults not stated | [G-PM] |

The script defaults to `anthropic_version: vertex-2023-10-16`, the one value both vendors document. Neither page
says which value structured outputs need on this route; the ladder below tries the other value before the
fallback.

### Structured outputs

- The request carries `"output_config": {"format": {"type": "json_schema", "schema": {...}}}`. No beta header for
  this parameter; the deprecated `output_format` needed `structured-outputs-2025-11-13`. [A-SO]
- [A-SO] lists Google managed (Vertex AI) as stable, and `claude-haiku-5-5` among the models. [A-V] lists
  structured outputs as supported on Vertex. **Neither page states it per endpoint**, so `eu` is unconfirmed
  until the spike runs. Google's pages do not mention structured outputs at all.
- Schema limits: every object `additionalProperties: false` and its properties `required`; no `minimum`,
  `maximum`, `minLength`, `maxLength`; `minItems` only 0 or 1; no `oneOf` (use `anyOf`); at most 24 optional
  parameters across the request. Our schema uses none of the refused features. [A-SO]
- Answers that may break the schema anyway: `stop_reason: "refusal"` and `stop_reason: "max_tokens"`. [A-SO]
  The script records `stop_reason` and checks the schema locally on every answer.
- Strict tool use: not stated for this route on [A-V]. Not used. The call has no tools (invariant 6).

**Fallback, if `eu` refuses `output_config`** (HTTP 400 naming it): first the same run with
`--anthropic-version 2026-10-21`; if that fails too, `--mode prompt`: the schema goes into the system prompt as
"one JSON object and nothing else", and the script validates every answer locally against the same schema
(`additionalProperties: false`, so a nutrient key fails). Record which rung worked below.

### Image limits

| Limit | Value | Source |
|---|---|---|
| File size per image | 5 MB base64-encoded on Google's page; Anthropic's vision page says 10 MB in its text and 5 MB in its note for Google managed. **We use 5 MB** (`--max-image-mb 5`) | [G-UC], [A-VI] |
| Request payload | 30 MB | [A-V] |
| Images per request | up to 100 [G-UC]; we send 1 | [G-UC], [A-VI] |
| Dimensions | at most 8000 x 8000 px (stricter above 20 images per request) | [A-VI] |
| Server-side downscale | above 1,568 px long edge or 1,568 visual tokens (standard tier); 2,576 px and 4,784 visual tokens for the high-resolution tier (Claude 4.7 and later). From a summary of the page, not verbatim: the spike's input tokens settle which tier Haiku 5.5 is on | [A-VI] |
| Visual tokens | `ceil(width / 28) x ceil(height / 28)` | [A-VI] |
| Media types | `image/jpeg`, `image/png`, `image/gif`, `image/webp` | [A-VI] |

The two sizes (`--sizes 1568,768`, long edge): 1568 px is the standard tier's long-edge limit; 768 px is the
cheap one. A 4:3 photo is then 1568 x 1176 px, about 2,352 visual tokens by the formula, and 768 x 576 px,
about 588. 2,352 is above the standard tier's 1,568 visual tokens: if Haiku 5.5 is on that tier, the server
downscales the large size further, and the measured input tokens show it. Both are far below 5 MB as JPEG at quality 85. The script prints its estimate next to the measured
input tokens, so the difference shows the text and schema overhead (and any server-side downscale).

How the script prepares a photo: `sips` converts it to JPEG (HEIC and PNG too) and downsizes the long edge, the
EXIF orientation is applied with `sips --rotate` and `--flip`, and then every APPn segment (EXIF, GPS, XMP, ICC,
maker notes), every comment and anything appended after the image's end (an MPF or gain-map image with its own
EXIF) is cut from the file. Unverified: whether `sips` already turns a HEIC upright while keeping the tag, which
would turn it twice; step 5 below checks one portrait JPEG and one portrait HEIC by eye. Colour profiles go with them, so a Display P3 photo is read as
sRGB: a slight colour shift, irrelevant to naming food.

## The cost formula

    cost per photo (USD) = input_tokens x P_in / 1,000,000 + output_tokens x P_out / 1,000,000

- Anthropic's list price for Claude Haiku 5.5, prompts up to 100,000 tokens: **$0.10** per million input tokens,
  **$0.50** per million output. [A-P]
- "Multi-region and regional endpoints cost 10 percent more than global endpoints", for Claude 4.5 and later.
  [A-V], [A-P]
- So on `eu`: **P_in = $0.11, P_out = $0.55** per million tokens, the script's defaults (`--price-in`,
  `--price-out`).
- **Not confirmed on Google's price list.** [G-PR] is rendered by script and could not be read. Third-party
  listings show the same $0.11 / $0.55 for Vertex `eu`; they are not a source. The owner checks the row for
  Claude Haiku 5.5, multi-region, in the console's pricing page before the numbers below count.
- Estimate before the run, 1568 px: about 2,352 visual tokens plus about 700 for the instructions and schema,
  so about 3,000 input and 300 output tokens: 3,000 x 0.11 / 1e6 + 300 x 0.55 / 1e6 = about **$0.0005 per photo**,
  $0.50 per thousand. The spike replaces this with measurements.

## What to measure (brief 5.2)

Ten of the owner's own meal photos, plus one or two of his own photos without food (a desk, a street, no
people), each at both sizes. Per call the script records: HTTP status, latency, input and output tokens,
`stop_reason`, whether the answer is JSON and whether it passes the schema, the result kind (`food`,
`no_food`, `unclear`), the number of items and clarification prompts, and strings that mention a nutrient
(a check of invariant 1: the schema has no nutrient field, but a string could still carry one).

1. Does image input work on `eu`? (HTTP 200 with a usable answer.)
2. Are structured outputs accepted on `eu`, and with which `anthropic_version`? Or did it need `--mode prompt`?
3. Latency p50 and p95, per size.
4. Input and output tokens per photo, and the cost that follows, per size.
5. Schema validity: valid answers out of the HTTP 200 responses.
6. What the model does with a photo that shows no food: `no_food`, `unclear`, or invented items.
7. In the owner's own words: are the labels and amounts usable at 768 px, or only at 1568 px? (No verbatim
   answers or photos here.)

Privacy: the image and the model's labels stay in the output folder (default `/tmp/ryft-meal-spike-<time>`,
mode 0700; an existing non-empty `--out` is refused unless the script made it). The terminal shows metrics
only, and `result` only as one of its enum values (`invalid` otherwise). A failed or interrupted run still
writes the metrics of the calls it made. The request carries the image and a language and market hint,
nothing else (invariant 5). Delete the folder once the summary is copied.

## The owner's commands, in order

From a checkout of this PR's branch (`gh pr checkout <PR>` in `plattform/`), or `main` after the merge.

```bash
# 1. Your identity and the project (the spike runs as you, not as a service account)
gcloud auth login
gcloud config set project ryftlab-prod

# 2. The Vertex AI API, if it is not on yet. Not in Terraform's keep list (infra/gcp/project.tf): the coach
#    package adds it there; a manual enable now does not conflict (Terraform does not manage it yet).
gcloud services list --enabled --filter=aiplatform.googleapis.com --project ryftlab-prod
gcloud services enable aiplatform.googleapis.com --project ryftlab-prod   # only if the line above printed nothing

# 3. Enable Claude Haiku 5.5 in Model Garden (once per project; accept the terms):
#    https://console.cloud.google.com/agent-platform/publishers/anthropic/model-garden/claude-haiku-5-5?project=ryftlab-prod
#    -> Enable. Then look up the Haiku 5.5 multi-region price in the console's pricing page (see "The cost formula").

# 4. Ten of your own meal photos and one or two without food (no people) in a folder outside the repository.
#    Include at least one portrait photo as JPEG and one as HEIC (straight from the iPhone): step 5 checks them.
mkdir -p ~/meal-spike   # copy the photos in: .jpg, .jpeg, .heic or .png

# 5. The dry run: prepares every photo at both sizes, prints the request for the first one without the
#    image bytes, sends nothing. --keep-images keeps the prepared JPEGs to look at.
python3 scripts/spike/meal-photo.py --dry-run --keep-images --out /tmp/ryft-meal-dry ~/meal-spike
open /tmp/ryft-meal-dry                          # every image upright? (portrait JPEG and HEIC above all)
sips -g all /tmp/ryft-meal-dry/01-1568.jpg       # no GPS, no camera fields
#    If a portrait image lies on its side or upside down, stop and report it: the orientation handling
#    needs a fix before the run.

# 6. The run: every photo at 1568 and 768 px
python3 scripts/spike/meal-photo.py --project ryftlab-prod ~/meal-spike

# 6a. Only if step 6 answered HTTP 400 naming output_config: the other anthropic_version, then the fallback
python3 scripts/spike/meal-photo.py --project ryftlab-prod --anthropic-version 2026-10-21 ~/meal-spike
python3 scripts/spike/meal-photo.py --project ryftlab-prod --mode prompt ~/meal-spike

# 7. Copy the summary table into "Results, Vertex `eu`" below (the no_food column counts every photo: check which
#    photos they were in the output folder's photos.txt), then delete the local output
rm -rf /tmp/ryft-meal-spike-* /tmp/ryft-meal-dry
```

If step 6 answers 403 or 404, check step 3 (the model is not enabled in the project) and the
`eu` quota before calling it a failure. If image input fails on `eu` with the model enabled, stop: see the stop
rule.

## The direct Anthropic API (owner decision, 2026-12-04)

### The boundary

- The direct API sees **only the owner's own photos and synthetic data**. Never a user's photo, never a tester's,
  never anything from production or the alpha. No people in the photos.
- Production and alpha user data stay on **Vertex AI `eu`**, unless the owner decides otherwise with the lawyer.
  The direct API is not an EU route: it is global by default [A-P], and the script does not set `inference_geo`.
- The script is the same file with `--provider anthropic`; no product code, flag, secret or Terraform calls it.
  The key lives in one shell's environment, never in a file, an argument, the repository or the output folder.

### What the documentation says (read 2026-12-03)

Extra sources: [A-M] Models overview: https://platform.claude.com/docs/en/about-claude/models/overview ·
[A-VER] Versioning: https://platform.claude.com/docs/en/api/versioning · [A-P], [A-SO], [A-VI] as above.

| Fact | Value | Source |
|---|---|---|
| Endpoint | `POST https://api.anthropic.com/v1/messages` | [A-VI], [A-SO] (their examples) |
| Headers | `x-api-key` (from `$ANTHROPIC_API_KEY`), `anthropic-version: 2026-10-21` (the current version), `content-type: application/json` | [A-VER], [A-SO] |
| Model ID | `claude-haiku-5-5`, the Claude API ID and alias; a pinned snapshot ("every Claude model ID is a pinned snapshot, including the dateless IDs used from the 4.6 generation on"). The same ID as on Vertex | [A-M] |
| Model in the body | yes (`"model"`); `anthropic_version` is a header, not a body field | [A-SO] |
| Structured outputs | `output_config.format` with `type: json_schema`, no beta header; `claude-haiku-5-5` is listed as supported. Same schema limits as above | [A-SO] |
| Image block | the same: `{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":…}}` | [A-VI] |
| Image size | 10 MB base64 per image; the script keeps `--max-image-mb 5`, so both providers get the same photos | [A-VI] |
| Price | Haiku 5.5, prompts up to 100,000 tokens: **$0.10** per million input, **$0.50** per million output (over 100,000: $0.50 / $2.50; ours are about 3,000). No regional surcharge: global by default; `inference_geo` US-only would cost 1.1x | [A-P] |

The script's defaults for `--provider anthropic`: host `api.anthropic.com`, `--anthropic-version 2026-10-21`,
`--price-in 0.10`, `--price-out 0.50`. Everything else is shared with Vertex: the model ID, `SYSTEM`, `SCHEMA`, the
hint, the sizes, `--max-tokens`, `--mode` and the local schema check. The self-test pins it: both providers'
bodies are equal except `model` (direct) and `anthropic_version` (Vertex). The fallback is unchanged: if the
direct API refuses `output_config`, rerun with `--mode prompt`.

### The owner's commands (direct API)

From a checkout of this PR's branch. The key goes into this one shell only; `read -s` does not echo it, and the
history keeps only the `read` line, not the key. Best a fresh key in its own Console workspace with a low spend
limit, revoked after the spike.

```bash
# 1. The key, for this shell only (zsh and bash): paste it, press Enter. Nothing is shown.
read -rs ANTHROPIC_API_KEY
export ANTHROPIC_API_KEY

# 2. The same photo folder as step 4 above (your own photos only, no people). The dry run sends nothing and shows
#    the request with the image and the key redacted.
python3 scripts/spike/meal-photo.py --provider anthropic --dry-run --keep-images --out /tmp/ryft-meal-dry ~/meal-spike
open /tmp/ryft-meal-dry                          # every image upright?

# 3. The run: every photo at 1568 and 768 px (now prompt v2 and max_tokens 2048 by default; the first run
#    was --prompt v1 --max-tokens 1024. For v1 against v2 use "the comparison run" below)
python3 scripts/spike/meal-photo.py --provider anthropic ~/meal-spike

# 3a. Only if step 3 answered HTTP 400 naming output_config
python3 scripts/spike/meal-photo.py --provider anthropic --mode prompt ~/meal-spike

# 4. Copy the summary into the table below, then drop the key and the local output
unset ANTHROPIC_API_KEY
rm -rf /tmp/ryft-meal-spike-* /tmp/ryft-meal-dry
```

Keep the photo folder (`~/meal-spike`): the Vertex rerun needs the same photos. Tuning (a prompt or schema change)
is a commit on this script; note the commit with each run.

### Results, direct API: prompt v1

The owner's first run: 13 of his own photos at both sizes, `claude-haiku-5-5`, `--mode structured`,
`--max-tokens 1024`, prompt v1 (the script at `2b3693a`), `anthropic-version` 2026-10-21, prices $0.10 / $0.50.
The architect read the answers; no photo and no answer text is recorded here.

| Size (long edge) | Calls | HTTP 200 | Latency p50 ms | p95 ms | Input tokens (mean) | Output tokens (mean) | Cost per photo USD | Schema valid |
|---|---|---|---|---|---|---|---|---|
| 1568 px | 13 | 13 | 4018 | 7462 | 3077 | 673 | 0.000644 | 11/13 |
| 768 px | 13 | 13 | 4279 | 6136 | 1410 | 718 | 0.000500 | 11/13 |

- Structured outputs: accepted, no fallback.
- **Recognition is right.** The owner checked every answer against his photos (2026-12-04): the foods and the
  amounts were all right. The problems are format, units, truncation and granularity, and v2 must not lose
  the recognition.
- Input tokens at 768 px are less than half of those at 1568 px. Output is about half the cost at 1568 px and
  over two thirds at 768 px, and output tokens drive the latency: shorter answers pay twice.

The failure classes, each now a rule in v2 and a metric in the script:

| # | Failure in v1 | v2 rule | Metric |
|---|---|---|---|
| 1 | **Truncation:** 4 of 26 answers stopped at `max_tokens` 1024 mid-JSON (7 items with 2 to 4 alternatives each): the 2 invalid answers per size. Output tokens also drive latency | at most 8 items, 2 assumptions and 2 alternatives per item, each under 8 words; `max_tokens` 2048 for both prompts | `max_tokens` stops; answers over 8 items, lists over 2, strings of 8+ words; output tokens |
| 2 | **Units:** a red wine in `piece`; a beer of 0.5 `ml` (meant 0.5 l: a 1000x error). The enum has no `l` and no `glass` | every drink in `ml`, never `piece`, `slice` or `g`; solid foods in `g`, `piece`/`slice` only for countable things | implausible units (rules below) |
| 3 | **Granularity unstable:** the same photo gives a cheese sandwich as one item at one size and bread and cheese at the other; a cauliflower bake with or without its topping | split a plate into components a food database can match; a standard composite dish (burger, spaghetti Bolognese) stays one item | items per photo (mean) and how they differ between the two sizes of the same photo |
| 4 | **Double counting:** a 500 ml bottle of water and the 250 ml glass poured from it | a bottle and the glass poured from it are one item | read by the owner in `compare.md` |
| 5 | **Shared tables:** wine, beer and water on one photo; nothing asks whose they are | one clarification ("Is everything on the table yours?"); such items listed only if central to the plate | read by the owner in `compare.md` |
| 6 | The nutrient check hit once: a frying fat named "Fett" in an assumption. Not a nutrition value, but the rule stands | no nutrient words anywhere; preparation words ("in Öl gebraten") are fine | nutrient mentions (unchanged) |

## Prompt v2

`--prompt v1|v2` (default `v2`). v1 is the first run's system prompt, byte for byte (the self-test pins its
SHA-256). v2 changes the system prompt only: the schema, the hint, the image block and `max_tokens` are the
same for both, so a comparison measures the prompt. v2's rules, in addition to v1's:

- Drinks always in `ml` (a glass of wine about 150 ml, a bottle of beer 330 or 500 ml), never `piece`, `slice`
  or `g`. Solid foods in `g`; `piece` or `slice` only for countable things (an egg, a roll, a slice of bread).
- Split a plate into components a food database can match (bread, cheese, butter; cauliflower and its
  topping). A standard composite dish stays one item (a burger, a pizza, spaghetti Bolognese).
- A bottle and the glass poured from it are one item, never two.
- Foods or drinks on the table that may belong to someone else: one clarification, "Is everything on the
  table yours?" (in the given language); such items are listed only if central to the plate.
- At most 8 items; per item at most 2 assumptions and 2 alternatives, each under 8 words.
- No nutrient words anywhere; preparation words are fine.

`--max-tokens` defaults to **2048** for both prompts: v1's truncations were a budget problem as much as a
prompt problem, and a v1 rerun at 2048 separates the two.

### The post-checks (structured outputs cannot bound them)

Structured outputs bound neither strings nor numbers nor list lengths, so v2's bounds are prompt rules and
the script checks them on every schema-valid answer, per call (`calls.csv`, the terminal line) and in the
summary:

- **Caps:** answers over 8 items; assumption or alternative lists over 2; strings of 8 words or more.
- **Unit plausibility**, one rule per item: a drink in a unit other than `ml` or `cup` (`drink_unit`); a drink
  under 20 ml (`drink_ml_lt_20`); `g` under 1 (`g_lt_1`); `piece` over 20 (`piece_gt_20`); a quantity of 0 or
  less (`quantity_not_positive`). The first run's red wine in `piece` and beer of 0.5 ml both fail.
- A drink is recognised **by its label** here, a German and English word list: Rotwein, Mineralwasser and red
  wine are drinks; Wassermelone, Milchreis, Schwein, Rotwein-Soße and milk chocolate are not. **A rough
  metric**: an ingredient juice (Zitronensaft at 5 ml) still counts as a drink, and an unlisted drink is
  missed. The schema has no field that says "drink"; whether D2's answer carries one is a contract question
  (below).
- **Summary columns added:** `max_tokens` stops, items per photo (mean over `food` answers), implausible units,
  answers over 8 items, lists over 2, strings of 8+ words; below the table how many photos have a different
  item count at the two sizes (and the mean difference), and which unit rules were hit how often.
- A reused `--out` folder starts clean (old answers removed), so `--compare` never reads an earlier run.

### v1 against v2: recognition must not drop

`--compare RUN_A RUN_B` reads two runs' output folders (refused unless both ran on the same photos:
`photos.txt` must match; a warning when provider, model, mode, `max_tokens` or sizes differ) and reports per
photo and size whether B names the same foods as A. A label of A counts as found in B when the two share a
word, or a word of 4+ letters is the head or tail of a compound on the other side, so a split compound still
matches (Käsebrot against Brot and Käse; Rotwein against Wein) and Wein does not match Schweinebraten. The
terminal gets counts only (items per side, A labels found in B, B labels found in A, the result kinds, a photo
missing or invalid on one side) and per size the photos where every A label was found. The labels side by side, with the unmatched ones on each side, go to `compare.md` in B's folder,
local like the answers: the owner judges the differences there (a lost food is a regression; a split
composite is the point).

### The owner's commands: the comparison run (direct API)

From a checkout of this PR's branch, the key in the shell as in step 1 above, the same photo folder. Both
prompts, both sizes (the default `--sizes 1568,768`), `--max-tokens` 2048 (the default) for both.

```bash
python3 scripts/spike/meal-photo.py --provider anthropic --prompt v1 --out /tmp/ryft-meal-v1 ~/meal-spike
python3 scripts/spike/meal-photo.py --provider anthropic --prompt v2 --out /tmp/ryft-meal-v2 ~/meal-spike
python3 scripts/spike/meal-photo.py --compare /tmp/ryft-meal-v1 /tmp/ryft-meal-v2
open /tmp/ryft-meal-v2/compare.md                # judge the label differences per photo

# Copy both summaries and the compare counts into the table below, then drop the key and the output
unset ANTHROPIC_API_KEY
rm -rf /tmp/ryft-meal-v1 /tmp/ryft-meal-v2
```

### Results, direct API: v1 against v2 (the owner fills this in)

Run on: ____ · script commit: ____ · photos: __ · mode: `structured` · `max_tokens` 2048

| Prompt | Size | HTTP 200 | p50 ms | p95 ms | Output tok mean | Cost per photo USD | Schema valid | `max_tokens` stops | Items per photo | Implausible units | Over the caps (items / lists / strings) | Nutrient mentions |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| v1 | 1568 px | | | | | | | | | | | |
| v1 | 768 px | | | | | | | | | | | |
| v2 | 1568 px | | | | | | | | | | | |
| v2 | 768 px | | | | | | | | | | | |

- Item count differs between sizes: v1 __ of __ photos, v2 __ of __
- Every v1 label found in v2 (`--compare`): 1568 px __ of __ photos, 768 px __ of __
- The differences in `compare.md`, in the owner's words (lost foods? splits? the bottle and the glass? the
  shared-table question asked?): ____
- Decision: v2 / v1 / v3 needed (why): ____

### What D2 takes over

- **Unit plausibility runs server-side on every answer**, whatever the prompt: the same rules as the post-check
  above. An implausible amount is never stored: D2 rejects the item or asks the user (the clarification path),
  it does not guess a correction. A prompt rule lowers the rate; only the server check guarantees it.
- The caps (8 items, 2 assumptions, 2 alternatives, short strings) are prompt rules plus a server-side check
  too, since the schema cannot bound them; an answer over a cap is trimmed or refused, never trusted to fit.
- Open for the contract: how the server knows an item is a drink. The spike uses a label word list; D2 wants
  the answer to say it (a `kind` or similar field in the schema), decided with the contract, not here.
- `max_tokens` sized from the v2 measurements (output tokens p95 plus headroom), and a `max_tokens` stop
  handled as a failed answer, never parsed.

### The later switch to Vertex `eu`

Once Vertex `eu` has quota, the same photos run there before any user data does. Equal on both runs:

- the model ID (`claude-haiku-5-5`), the system prompt (`--prompt`), `SCHEMA` and the hint: the **same script
  commit** as the last direct-API run;
- `--prompt`, `--mode`, `--sizes`, `--max-tokens`, `--lang`, `--market`;
- the **same photo folder** (`~/meal-spike`), so the result is a comparison and not a new sample.

What differs, and only this: the host and route, `anthropic_version` (in the body, `vertex-2023-10-16`, or
`2026-10-21` per the ladder above) and the price ($0.11 / $0.55 on `eu`). The rerun is "The owner's commands, in
order" above, steps 1 to 7, with no `--provider` (Vertex is the default). Compare per size: HTTP 200 and schema
validity, the result kind per photo (`photos.txt` maps the index), item and clarification counts, input tokens
(expected about equal), latency and cost. Fill in "Results, Vertex `eu`" below. A difference in the result kinds or the
schema validity blocks the contract until it is explained.

## Results, Vertex `eu` (the owner fills this in)

Run on: ____ · by: the owner · photos: __ meal + __ without food · mode: `structured` / `prompt` ·
`anthropic_version`: ____ · price confirmed on Google's list: yes / no (P_in ____, P_out ____)

| Size (long edge) | Calls | HTTP 200 | Latency p50 ms | p95 ms | Input tokens (mean) | Output tokens (mean) | Cost per photo USD | Schema valid | `no_food` results (which photos) | Nutrient mentions |
|---|---|---|---|---|---|---|---|---|---|---|
| 1568 px | | | | | | | | | | |
| 768 px | | | | | | | | | | |

- Image input on `eu`: works / fails (HTTP status and error type: ____)
- Structured outputs on `eu`: accepted / refused (fallback used: ____)
- The no-food photos: ____
- Label and amount quality, 768 vs 1568 px, in a sentence: ____
- Decision for the contract (size, mode, `anthropic_version`): ____
