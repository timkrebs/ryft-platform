// Package activities holds the pure rules of the activities contract: field checks, access, local days, pace and the PUT and DELETE decisions.
//
// Contract only, not served yet (P1, D480): no route calls it before P2. It must not do I/O; the api (P2) loads
// the stored row, the flags and the consent and writes what an Outcome says.
//
// Invariants:
//   - Identity is (account, id); the caller passes only the account's own row.
//   - A tombstone is never resurrected: a PUT on it is 410.
//   - A retry of the same body (same content, see SameContent) never writes twice.
//   - Days are local calendar days of the recording's zone, DST-aware.
//
// See docs/API.md → Activities; docs/work/2026-12-31-activities-contract/design.md; D480, D481.
package activities
