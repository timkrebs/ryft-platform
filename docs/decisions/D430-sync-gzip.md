## D430 — Accept gzip sync uploads and serve the app flag on by default (2026-12-08)

- `POST /v1/sync` accepts plain JSON and gzip. The same 32 MiB limit applies to the wire and decoded bodies.
  Ingest drains gzip through the limit to verify the trailer. It answers `415` with `Accept-Encoding: gzip`
  for other encodings, including `x-gzip` and encoding lists.
- The owner decided on 2026-12-08 that flagged features ship on permanently. With no migration number assigned,
  the API serves `sync.gzip` on in code. An operator row overrides it as a kill switch for the app's use of gzip.
  Ingest accepts both encodings at either flag value.
- Ingest refuses workout and deletion arrays over their existing record limits while decoding, before
  building the slices. The byte caps alone bound samples and sleep.
- The production smoke requires a gzip sync and then a plain JSON sync through the ingest origin,
  with no fallback if the gzip probe fails.
