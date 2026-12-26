// Package controls is the account block, the minimum app build and the maintenance pauses as middleware on the
// user routes of api and ingest (D469).
//
// Invariants:
//   - Open unless the operator acts: no stored pause, no block and an empty minimum refuse nothing; a missing or
//     malformed X-RYFT-App-Build is admitted.
//   - No cache: the block is the user row the request loaded; the pauses are read on every request of a paused
//     route's scope. A failed read is closed for that scope only (503 maintenance, state unknown, Retry-After 30);
//     a route outside every scope never reads them.
//   - The order is the contract's: 401 (auth) → 403 account_blocked (Block) → 403 app_attest_required (the
//     service's gate) → 403 update_required → 503 maintenance (Launch) → the invite and consent gates.
//   - Both answers come before the body is read, so a refused request stores nothing.
//   - Every route is classified in the service's Table (narrow path, scope or plain); a test per service walks
//     its muxes. The narrow path (every api DELETE, the exports, the withdrawals, App Attest) is never refused by
//     a block or the hard minimum.
//   - No log line or metric label names an account, a reason or a build.
//
// See docs/API.md → Conventions → Launch controls; D469.
package controls
