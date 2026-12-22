## D454 — Confirm delivery shapes on the owner's account (2026-12-22)

Amended 2026-12-22 (owner's facts)

The `deregistrations` list requires only `userId` per entry. Our `permissions` route receives
`userPermissionsChange`. Each entry has `userId`, `summaryId`, a string list `permissions` and
`changeTimeInSeconds`. Timestamps are Unix seconds. Permission names follow D451.

Data entries have `userId` and `summaryId`. The summary type names the list. The four keys
`sleeps`, `hrv`, `dailies` and `activities` remain provisional until recorded shapes confirm them.
Treat the remaining data fields, units, stage codes and ordering as provisional. Pin the
assumptions on handwritten synthetic items, then confirm each against deliveries the owner records
on their own account. Keep the provider documentation private. Parse required fields strictly and
count unknown fields, logging at most 20 identifier names once per revision. No values leave ingest.

The operator tool reads retained items for one account. It replaces values in memory, orders synthetic
epoch seconds and keeps at most five array elements. Both boolean values become false. Replace every
key outside `^[A-Za-z][A-Za-z0-9_]*$` before constructing any synthetic string from its name.
Only explicitly named uppercase enumerations may survive. Write under the adapter's testdata/shapes
directory and review the result before committing fixtures. Never save a raw capture. A follow-up changes the provisional
tables and golden tests together. Recording a shape gives no permission to score it (D452).
