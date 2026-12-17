# Review: Direction Science page (step 7)

## 1. Numbers against SCORING.md (scoring-scientist, read-only, 2026-12-16)

Every number in `web/content/science/en.mdx` traced to `docs/SCORING.md` (L), `docs/ARCHITECTURE.md` (A) or the code.

| Section | Numbers → source |
|---|---|
| sources | per hour, most samples, tie by name → L21; sleep: most asleep, then most minutes → L22; HR 0 missing → L1951; same moment once, the higher → L1950; workouts → L49–64; one source per night → L23; RHR that day or the day before → L2017; time in bed only → L787–790; night rule → L926–940; carried RHR → L952–956 |
| baselines | 30 days → L989; log space / geometric mean → A371, A375; flipped z → A397–398; 7 → L998; 0.18 / 3.5 / 1.0 → L1000; usual range (new) → L961–985 |
| recovery | 1.2, 50/77/23 → A396–397; 0.45 / 0.25 / 0.25 / 0.05 → A397–398; renormalise → A399; 1–100 → `algorithms.go:177`; 67 / 34–66 / 1–33 → A400–401 |
| readiness | 0.6 / 0.4 → A404; 14, 50, 0→10, 21 → A405–406; 67 / 34 / 7 → A408–409 |
| strain | 0.25, 0.75 → L721; 0.64/1.92, 0.86/1.67 → L723; 0.75/1.795 → L725; 80 → L738; example table → L742–745; female scale open → L751; 5 min → A414; zones → A424–425; 190, Tanaka → L907–908; strength → L387–435 (11.0 / 8.0 / 5.1 → L433–435) |
| sleep | 20:00–13:00 → L760; 60 min → L776; 10:00, 13:00–20:00, 20 / 90 min → L778–784; need → L798–802; 0.7, 7 nights → L799; 90 % in bed → L787; 0.6/0.2/0.2, 0.40 → L807–809; 80/60 → A448; 85 / 55 → L814–818; base 14/7, 6 h–9 h 30 → L820–828; 7 h 40 → L837 |
| journal | 90 days → L872; 5 + 5 → L881; 90 %, 1,000, 5th/95th, seeded → L883–886 |
| versions | 2026.12.4 → L1901; bump rule → L1908–1911; 455 days → L1913; 20 Oct 2026 → L1903 |
| limitations | 7 → L998; 190 → L907 |

### Mismatches (verified by the lead against the cited lines) and what this PR does

| # | Page text | Source | Action |
|---|---|---|---|
| 1 | Strain: sex counts once you agreed to a version that names it; "no version does yet" | L723–725: both the serving policy and the consent must name it; privacy 2026-12-17 is the first (in force, D440) | fixed |
| 2 | Recovery table: respiratory rate "higher is worse, an early sign of illness" | brief: no medical claims | fixed: "higher is worse" |
| 3 | Baselines / Limitations: "fewer than 7 days of history", "the first 7 nights" | L994–1000: `min(H, R) < 7`, nights with an HRV and days with an own resting HR | fixed |
| 4 | Limitations: late data changes a day's numbers "that day" | L1995–2005: later days within 30 days are rescored too | fixed |
| 5 | Limitations: "weights, curves and bands are ryft's own" | Banister, Tanaka, Epley are published | fixed |
| 6 | Sources: a re-written copy "is merged into one" | L56: the newest upload stays | fixed |
| 7 | Usual-range draft: "does not move it"; in-bed-only nights | L972–973, L978–980 | wording corrected before it shipped |

## 2. Code review (code-reviewer, read-only, 2026-12-16): no blockers

| # | Class | Finding | State |
|---|---|---|---|
| 1 | should-fix | `tests/output.test.ts`: the guard against live pages linking into the preview matched only `href="/preview/science"`, not `…#recovery` | fixed: prefix match on `/preview` |
| 2 | should-fix | `lib/content.ts` `loadMdx` refactor has no test: legal untouched, branding, URLs/attributes untouched, `splitBeforeH2` | fixed: `tests/content.test.ts` |
| 3 | nit | `web/CLAUDE.md:70` names `content/science/meta.json`, which does not exist | fixed: points at the front matter |
| 4 | nit | `/preview/science` written in three places (Landing ×2, Shell) | open for the switch PR (it rewrites every preview path) |
| 5 | nit | "no lowercase ryft" reads body text only, not attributes | accepted: none today |
| 6 | nit | the TOC card sits in the first screen at 1440 and loads part-way through its scroll entrance (faded) | fixed: the TOC does not move |

Sound: CSP and scripts, guards and focus exclusions, tokens only, table semantics, preview isolation, the live
`/science` plugins, no vacuous test.

Gaps in the source docs (not page errors, not changed here): SCORING.md's version table (L1947) has no 2026.12.4
row; L137 vs L789 on time-in-bed-only nights (page follows L789); A438 "longest block" vs L777 (page follows L777);
ARCHITECTURE.md A417–419 has the same out-of-date sex sentence as #1.
