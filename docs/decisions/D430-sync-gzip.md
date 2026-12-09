## D430 — Accept gzip sync uploads and serve the app flag on by default (2026-12-08)

- `POST /v1/sync` accepts plain JSON and gzip. The same 32 MiB limit applies to the wire and decoded bodies.
  Ingest drains gzip through the limit to verify the trailer. It answers `415` with `Accept-Encoding: gzip`
  for other encodings, including `x-gzip` and encoding lists.
- The owner decided on 2026-12-08 that flagged features ship on permanently. With no migration number assigned,
  the API serves `sync.gzip` on in code. An operator row overrides it as a kill switch for the app's use of gzip.
  Ingest accepts both encodings at either flag value.
- Ingest streams all four record arrays in both encodings and checks the budget before decoding the next
  record into a Go struct. The limits are 25 000 samples and 25 000 sleep segments (the app's 20 000-record
  page maximum plus 25 %), 5 000 workouts and 2 000 deletions. An over-limit array returns `422` and
  nothing of the request is stored.
- At 64-bit struct sizes the slices hold at most 25 000 × 176 B + 25 000 × 160 B + 5 000 × 248 B
  + 2 000 × 32 B ≈ 9.7 MB of records, or up to roughly 30 MB transiently with append growth. The 32 MiB
  decoded body bounds string data. That puts the record slices and strings at roughly 65 MiB per request or
  less, about 260 MiB at `containerConcurrency: 4`, well under ingest's 1 GiB. Concurrency stays at 4.
- A repeated top-level key returns `400`, even if an earlier array exceeded its budget. After overflow,
  ingest scans the remaining JSON for duplicate keys without decoding excess records into structs. The app
  sends each key once. Accepting a repeated key would hide a malformed client.
- The production smoke requires a gzip sync and then a plain JSON sync through the ingest origin,
  with no fallback if the gzip probe fails.
