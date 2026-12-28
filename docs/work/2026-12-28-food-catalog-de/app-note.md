# Note for the app builder: food catalog DE (ticket C1)

Date: 2026-12-28. Contract: `docs/API.md` → Nutrition food selection (Barcode, Per 100 ml, Lookups never
save, Base tier and Plus) and Meal recognition from a photo. No shape changed; nothing new to decode.

## Only the RYFT API
- Food data comes from `/v1/nutrition/*` only. Never call a catalog source (Open Food Facts, BLS, USDA)
  from the app, and never compute nutrients on the device: the server calculates every value it saves.
- Send search text and barcodes in the JSON body, as the routes take them. Never put them in a URL,
  a log or an analytics event.

## Check before saving
- Show product, brand, variant (for example "1,5 % Fett", "ungesüßt"), amount with its unit and the
  kcal before the save button. The kcal shown come from the server (`reference_portion`,
  `default_portion`, `last_used_portion` or the portion's preview).
- Per-100-ml foods: `reference_unit: "ml"`. Offer ml (or the measured portion) for them; grams need a
  verified density, otherwise the save answers `422`.
- Save only on the user's explicit save: `POST /v1/nutrition/meals` with one `client_request_id` per
  meal, resent unchanged after a lost answer.

## Barcode
- `200` with one match: open the review of that product.
- `200` with `matches: []`: unknown. Offer the search (prefilled empty) and "create a private food"
  (`POST /v1/nutrition/foods/custom`). A private food carries no barcode, so the code stays unknown.
- `conflicted: true`: show the matches (the user's market first) and let the user pick;
  `truncated: true`: 20 shown, offer the search too.
- `422` (invalid code): "This code could not be read." Offer scan again and the search. `400` means the
  app sent something malformed.

## Never save on scan or AI result
- A scan, a search, a detail view and a photo draft save nothing on the server. Do not save one in the
  app either, not even as a queued draft meal. The photo draft is a suggestion: only its confirm
  (`POST /v1/nutrition/recognition/{id}/confirm`) after the user's review saves a meal.

## Base tier and Plus
- Base tier (no Plus, no AI consent): search, barcode, food detail and portions, private foods,
  favourites, meals, goals, daily and range totals. They need the diary flag in `GET /v1/config` and,
  for writes, the health-data consent (`403 consent_required` → the consent screen; reads and export
  stay open).
- Plus: the photo log. Offer it only when `plus.features["nutrition.photo"]` is a key, and when it is
  `true` (the server's default) only with `GET /v1/me` → `plus.active` true. It also needs
  `flags["nutrition.recognition"]`, the age rule and the meal-photo AI consent. The server checks
  everything again; `403 plus_required`, `403 ai_consent_required` and `404` are final for that request.
- The server checks no age on the diary today. Do not add an age rule to the diary in the app; that is
  an open product question.
