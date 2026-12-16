# K1 review (#407)

## Codex adversarial review r1 (base 3d815f45, head 435be2f6): needs-attention, 4 medium
1. **Rollback revives a superseded detail.** After a rollback, a pre-D436 revision that clears `goal` leaves the
   stored detail; if it later sets the same goal back, D436 serves that detail again. Residual: it needs a rollback
   plus a clear-then-restore through an old revision, and the revived detail is compatible with the goal the user
   chose. A trigger would duplicate the mapping table in SQL. Not fixed.
2. **A delayed goal-only PATCH wins over a newer detail.** Last-writer-wins, as for every `/v1/me` field (D436);
   the pair is never torn in either order (store tests). A revision/ETag on the profile is a contract change beyond
   K1. Residual for the head architect.
3. **"A refused request writes nothing" overclaims**: auth's `EnsureUser` can insert or refresh the account row
   before validation (pre-existing). Fixed: API.md now says a refused request applies none of the body's fields.
4. **Access logs carry `user_id`** (pre-existing request logging in auth/logx, not this diff). Residual.
