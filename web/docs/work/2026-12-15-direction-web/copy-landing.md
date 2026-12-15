# Landing page copy, as drawn

Read from the Figma frame `Landing · Desktop` (`185:2017`) on 2026-12-15, in reading order. The mobile frame has the same text.

Rule for the build: where the site already has copy for the same thing (`messages/en.json`), the site's copy wins, with "RYFT" in capitals. The lines marked **new** have no counterpart on the site and were written for this design; they need the owner's eye before the switch.

## Navigation

- Links: How it works · Science · Beta
- Button: Join the beta

## Hero

- Pill: For iPhone · Beta on TestFlight
- Headline: Your whole health.
- Lead: RYFT turns the heart rate, sleep and workouts your watch or ring already tracks into four daily scores. You can see how each one is calculated.
- Buttons: Join the beta · Explore the scores
- Facts: Works with Apple Health · Hosted in the EU · Free during beta

## Four scores

- Headline: Four scores. One clearer day.
- Lead: See how you slept, how you recovered, and how much you’ve taken on. Readiness brings recovery and sleep together so you can plan your day.
- Readiness, 1–100, sample 78: How ready you are for today’s strain. Inputs: Recovery 60 %, Sleep performance 40 %.
- Recovery, 1–100, sample 82: How your body handled last night, against your own baseline. Inputs: Heart rate variability 45 %, Resting heart rate 25 %, Sleep performance 25 %, Respiratory rate 5 %.
- Sleep, 0–100 %, sample 91 %: How much of the sleep you needed you got. Inputs: Time asleep (actual), Your sleep need (learned). **new:** the short forms "actual" and "learned".
- Strain, 0–21, sample 12.4: How much load your heart carried today. Inputs: Heart-rate reserve (by the minute), Logged strength sessions (+ load). **new:** the short forms "by the minute" and "+ load".
- Link on each card: How we calculate it
- Note: Illustrative data. RYFT is a wellness app, not a medical device. Its scores are estimates, not a diagnosis.

The weights must be the ones the site publishes today from `docs/SCORING.md`; the numbers above are what the design shows, not a second source.

## In the app

- Pill: In the app
- Headline: Go beyond the morning score.
- Lead: Log what you do during the day and see how your habits and training relate to the trends in your health data.
- Train: Plans, sessions and sets, with a rest timer, last time’s numbers and your personal records. Picture: `images/app-train-card@3x.png`.
- Journal: A short morning sheet about yesterday. After five days with a habit and five without, RYFT shows how your recovery differed. Panel (HTML, sample data): Alcohol · the morning after · −14 points · Recovery difference · With 61 · Without 75.
- Trends (**new**, the site says "Insights"): See how heart rate variability, resting heart rate and sleep move over weeks, against your own baseline. Panel (HTML, sample data): Heart rate variability · 7 days · 68 ms · Mon … Sun.
- Note: Illustrative app views with sample data.

## How it works (all three steps **new**)

- Headline: From your wrist to your morning.
- Lead: Start with the watch or ring you already wear.
- 01 Wear what you already have: Any watch or ring that writes heart rate and sleep to Apple Health.
- 02 Connect Apple Health: You choose what RYFT may read. Nothing syncs before you agree.
- 03 Check your morning scores: Four scores every morning, and what went into each one.

## Science

- Pill: Science
- Headline: Every score has a formula.
- Lead: See the inputs, weights and ranges behind every number. Each stored score records the version of the model that calculated it.
- Button: Read the science
- Panel: Recovery · Inputs and weights · the four inputs with 45, 25, 25 and 5 % · Each one compared with your previous 30 days.

## Privacy (the three tiles are **new**)

- Headline: Your health data stays in your control.
- Hosted in the EU: Services run in Belgium, the database in Frankfurt.
- Export or delete: Export your data or delete your account in the app, at any time.
- No tracking: No cookies, no analytics, nothing loaded from third parties.

## FAQ

- Headline: Good to know.
- Lead: What you need to get started with RYFT.
- Drawn questions (**new** wording): Which watches and rings work? · What do I need for the beta? · Is RYFT a medical device? · What does RYFT cost? · Where is my data stored?

For the build, use five items of the site's own list (`home.faq.items`) with their reviewed answers instead of the drawn wording: "Which devices work?", "Does RYFT cost anything?", "Is RYFT a medical device?", "Where is my data?" and "How long does RYFT need to learn my baseline?". The first one is open.

## Beta card

- Pill: Public beta · opens 1 January 2027 (**new**; after that date it follows what `/beta` says)
- Headline: Explore your scores.
- Lead: Try RYFT for iPhone in the free beta on TestFlight. Places are limited. (**new:** "Places are limited.")
- Button: How to join
- Picture: `images/app-health@3x.png`, cut off at the bottom of the card.

## Footer

- Wordmark, then: Your whole health.
- Product: How it works · Science · Beta
- Help: Support · FAQ
- Legal: Privacy · Terms · Licences · Impressum
- © 2026 RYFT · Wellness, not medical advice. · No cookies, no analytics, nothing loaded from third parties.
