// Package notify decides what RYFT pushes, to whom and when.
//
// The pushes are the morning score, a scored strength session or its records, a
// silent refresh, and a reminder when no data has arrived. cmd/notify runs it.
//
// Delivery writes claims, token status and retry events. The coach producer
// also maintains its decision and guardrail state under the same role.
//
// Invariants:
//   - A claimed (user, day, category) is sent once: a redelivered event or a
//     second pod finds the claim and sends nothing; the claim is released only
//     when APNs could not be reached (D72). Per-sync refreshes are never
//     claimed.
//   - Quiet hours hold the morning alert until they end if that is still the
//     same local day, and drop it otherwise; session and record pushes are
//     dropped, SYNC_STALE is skipped, and silent refreshes ignore them (D70).
//   - Per-sync refreshes are throttled to one per RefreshEvery per account, in
//     the single replica's memory; the morning refresh (once a day, claimed)
//     counts toward it (D92).
//   - Alerts carry fixed localized text. The app loads details after the account check.
//
// See docs/API.md → Push notifications; D70–D73, D92.
package notify
