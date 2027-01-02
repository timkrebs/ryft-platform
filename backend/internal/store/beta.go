package store

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/model"
)

// ErrInvalidCode is an invite redemption refused: the code is unknown, expired, used up, revoked, bound to
// another email than the account's confirmed one, or already redeemed by this account. It is one error for
// all of them (answered 422), so a caller cannot probe which codes exist or why one fails.
var ErrInvalidCode = errors.New("invalid or used code")

// ErrConsentChanged is a grant refused because the account's consent changed (another grant or a withdrawal
// committed) after the request read the account: its consent revision moved (D319). POST /v1/me/consent answers
// 409 consent_changed; the app shows an error on the consent step and the user agrees again.
var ErrConsentChanged = errors.New("consent changed since the request read the account")

// ErrConsentGrantsPaused is the operator pause during a privacy policy cutover (D432).
var ErrConsentGrantsPaused = errors.New("consent grants are temporarily paused")

// currentConsentSQL is the one selection of a user's current consent ($1 the user): the newest unrevoked
// health_processing grant by granted_at, then id. GrantConsentSeen (under lockApply), the sync's and the recovery
// writes' recheck (requireGrant), the profile gate (requireProfileConsent) and userColumns' subqueries order the
// same way; the SQL functions of 0046-0049 order by granted_at alone, which picks the same row because the
// writers never give two of a user's consent events the same time (consentEventAtSQL, D319).
const currentConsentSQL = `SELECT id, policy_version, granted_at FROM public.consents
	WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL ORDER BY granted_at DESC, id DESC LIMIT 1`

// consentEventAtSQL is the time of a new consent event of $1 (a grant or a withdrawal), taken after lockApply:
// the database clock, but strictly after every grant and withdrawal the account has recorded, so events keep the
// lock's order even when the clock steps back (D319).
const consentEventAtSQL = `SELECT GREATEST(clock_timestamp(),
	(SELECT max(GREATEST(granted_at, COALESCE(revoked_at, granted_at))) FROM public.consents
	  WHERE user_id=$1 AND kind='health_processing') + interval '1 microsecond')`

// bumpConsentRev advances the account's consent revision; the caller holds lockApply (D319).
const bumpConsentRev = `UPDATE public.users SET consent_rev = consent_rev + 1 WHERE id=$1`

// currentConsent reads the user's current consent; nil when there is none.
func currentConsent(ctx context.Context, q querier, user uuid.UUID) (*model.Consent, error) {
	var c model.Consent
	err := q.QueryRow(ctx, currentConsentSQL, user).Scan(&c.ID, &c.PolicyVersion, &c.GrantedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// HealthGrantCurrent checks that the grant that admitted the work is still active.
func (s *Store) HealthGrantCurrent(ctx context.Context, user uuid.UUID, grant *model.Consent) (bool, error) {
	if grant == nil {
		return false, nil
	}
	current, err := currentConsent(ctx, s.pool, user)
	return sameGrant(current, grant), err
}

// sameGrant says whether two reads of the current consent found the same grant row: by its immutable id, so a
// later grant of the same version (after a withdrawal, say) is never taken for the earlier one.
func sameGrant(a, b *model.Consent) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.ID != 0 && a.ID == b.ID
}

// namedUse provides the account grant's naming check while the serving
// policy names the same use.
func namedUse(serving string, names func(string) bool) func(string) bool {
	if names == nil || !names(serving) {
		return nil
	}
	return names
}

// lockNamedGrant serializes a write with grant and withdrawal. A repeatable-read
// transaction whose snapshot predates a consent revision retries on the user row.
func lockNamedGrant(ctx context.Context, tx pgx.Tx, user uuid.UUID, grant *model.Consent, names func(string) bool) error {
	if grant == nil || !names(grant.PolicyVersion) {
		return ErrConsentRequired
	}
	if _, err := tx.Exec(ctx, lockApply, user); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT consent_rev FROM public.users WHERE id=$1 FOR SHARE", user); err != nil {
		return err
	}
	return checkNamedGrant(ctx, tx, user, grant, names)
}

// checkNamedGrant also admits an unlocked history read. Writes must use lockNamedGrant.
func checkNamedGrant(ctx context.Context, q querier, user uuid.UUID, grant *model.Consent, names func(string) bool) error {
	if grant == nil || !names(grant.PolicyVersion) {
		return ErrConsentRequired
	}
	current, err := currentConsent(ctx, q, user)
	if err != nil {
		return err
	}
	if !sameGrant(current, grant) || current.PolicyVersion != grant.PolicyVersion {
		return ErrConsentRequired
	}
	return nil
}

// RequireDiaryGrant checks the admitting food-diary grant inside the write transaction.
func RequireDiaryGrant(ctx context.Context, tx pgx.Tx, user uuid.UUID, grant *model.Consent) error {
	return lockNamedGrant(ctx, tx, user, grant, model.NamesFoodDiary)
}

// GrantConsent records the user's consent to policyVersion and makes it the current one, whatever happened since
// the caller read the account: GrantConsentSeen without the revision check (tests, fixtures).
func (s *Store) GrantConsent(ctx context.Context, userID uuid.UUID, policyVersion string, appVersion *string) error {
	return s.grantConsent(ctx, userID, policyVersion, appVersion, 0, false, 0)
}

// GrantConsentSeen is POST /v1/me/consent's grant (D319). seenRev is the account's consent revision the request
// read with the user row (model.User.ConsentRev; the row is read fresh for every request); policyVersion is the
// version the serving revision requires, already checked by the handler. The grant checks consent.grants under
// its shared lock. A paused grant returns ErrConsentGrantsPaused before taking lockApply. An admitted grant
// takes lockApply and keeps both locks through commit:
//   - the current consent already is policyVersion: nothing changes (its granted_at stays), nil;
//   - the revision is still seenRev: a new row, which becomes current, and the revision moves on. This is also the
//     grant of an older version than the newest after the services rolled back to the revision that requires it:
//     the request read the account after the newer grant, so it lands;
//   - otherwise a grant or a withdrawal committed after this request read the account (a 2026-11-26 grant still in
//     flight on the retiring revision while the user granted 2026-11-28 on the new one; a grant read before
//     another device granted and withdrew): nothing changes, ErrConsentChanged. A withdrawal is never undone by a
//     grant read before it.
func (s *Store) GrantConsentSeen(ctx context.Context, userID uuid.UUID, policyVersion string, appVersion *string, seenRev int64) error {
	return s.grantConsent(ctx, userID, policyVersion, appVersion, seenRev, true, 0)
}

// GrantConsentSeenWithin is GrantConsentSeen that waits at most wait for the account's locks (D442): while an
// erasure of the account runs it holds the apply lock, and a request that waits for it holds a database connection.
// It answers ErrConsentBusy when the wait ran out; nothing was recorded.
func (s *Store) GrantConsentSeenWithin(ctx context.Context, userID uuid.UUID, policyVersion string, appVersion *string, seenRev int64, wait time.Duration) error {
	return s.grantConsent(ctx, userID, policyVersion, appVersion, seenRev, true, wait)
}

// ErrConsentBusy is a consent change that gave up waiting for the account's locks (a running erasure holds them): the
// change was rolled back whole, and the caller answers 503 with Retry-After.
var ErrConsentBusy = errors.New("store: the account's locks are held by a running erasure")

// lockWaitSQL limits every lock wait of the transaction (a transaction-scoped setting: it ends with it, and holds
// through a pooler).
const lockWaitSQL = `SELECT set_config('lock_timeout', $1, true)`

// lockWait ends a transaction's lock waits after wait (none when wait is 0).
func lockWait(ctx context.Context, tx pgx.Tx, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	_, err := tx.Exec(ctx, lockWaitSQL, fmt.Sprintf("%dms", wait.Milliseconds()))
	return err
}

// busyIfLockTimeout turns Postgres's lock_not_available (55P03) into ErrConsentBusy, for a transaction that set a wait.
func busyIfLockTimeout(err error, wait time.Duration) error {
	var pgErr *pgconn.PgError
	if wait > 0 && errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		return ErrConsentBusy
	}
	return err
}

// afterConsentGrantsCheck runs in tests once an admitted grant holds both the shared pause lock and lockApply.
var afterConsentGrantsCheck func()

// consentGrantsOpen takes the shared consent-grants lock before lockApply (D432). Its separate flag read under
// Read Committed sees any PUT or DELETE that committed while the grant waited for the shared lock.
// Only an explicit enabled=false row pauses; an absent row, an enabled row and any rollout let the grant through.
// The lock stays held until the transaction ends, so a pause that returned cannot interleave with this grant.
func consentGrantsOpen(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, lockConsentGrantsShared, model.FlagConsentGrants); err != nil {
		return err
	}
	var paused bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM feature_flags WHERE key=$1 AND NOT enabled)`,
		model.FlagConsentGrants).Scan(&paused); err != nil {
		return err
	}
	if paused {
		return ErrConsentGrantsPaused
	}
	return nil
}

func (s *Store) withGrantLocks(ctx context.Context, user uuid.UUID, fn func(pgx.Tx) error) error {
	return s.withGrantLocksWithin(ctx, user, 0, fn)
}

// withGrantLocksWithin is withGrantLocks with a limit on the lock waits (see GrantConsentSeenWithin); 0 waits as long
// as it takes.
func (s *Store) withGrantLocksWithin(ctx context.Context, user uuid.UUID, wait time.Duration, fn func(pgx.Tx) error) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := lockWait(ctx, tx, wait); err != nil {
			return err
		}
		if err := consentGrantsOpen(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		if afterConsentGrantsCheck != nil {
			afterConsentGrantsCheck()
		}
		return fn(tx)
	})
	return busyIfLockTimeout(err, wait)
}

func (s *Store) grantConsent(ctx context.Context, userID uuid.UUID, policyVersion string, appVersion *string, seenRev int64, check bool, wait time.Duration) error {
	return s.withGrantLocksWithin(ctx, userID, wait, func(tx pgx.Tx) error {
		cur, err := currentConsent(ctx, tx, userID)
		if err != nil {
			return err
		}
		if cur != nil && cur.PolicyVersion == policyVersion {
			return nil
		}
		if check {
			var rev int64
			if err := tx.QueryRow(ctx, `SELECT consent_rev FROM public.users WHERE id=$1`, userID).Scan(&rev); err != nil {
				return err
			}
			if rev != seenRev {
				return ErrConsentChanged
			}
		}
		// D442: a grant never brings erased health data back. While the withdrawal's erasure is pending nothing is
		// recorded; the caller runs the erasure (RunDueHealthErasure) and asks again. The erasure does not move
		// consent_rev, so the same request's revision still passes the check above.
		pending, err := hasPendingErasure(ctx, tx, userID)
		if err != nil {
			return err
		}
		if pending {
			return ErrErasurePending
		}
		var grantID int64
		if err := tx.QueryRow(ctx, `INSERT INTO consents (user_id, kind, policy_version, app_version, granted_at)
			VALUES ($1, 'health_processing', $2, $3, (`+consentEventAtSQL+`)) RETURNING id`, userID, policyVersion, appVersion).Scan(&grantID); err != nil {
			return err
		}
		if err := rebindCoachPending(ctx, tx, userID, grantID, s.CoachDecisionNames(policyVersion)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, bumpConsentRev, userID)
		return err
	})
}

// RevokeConsent withdraws the current consent under the native ingest apply lock. revoked_at is a consent event
// time (consentEventAtSQL): after the lock and after every grant the account has, so a withdrawal that waited for
// a grant is recorded after it, as the lock ordered them. The revision moves on even when no grant is active, so
// a grant read before this withdrawal is refused (D319).
//
// A revoked row is marked as due for the erasure (erase_due_at, D442), in the same transaction, when the serving policy
// says a withdrawal erases the health data, or when the row's own policy version does
// (model.ErasesHealthDataOnWithdrawal): a service rolled back to an older config still erases the withdrawal of a
// consent given under the newer text. The erasure itself is not part of the withdrawal: the caller runs it afterwards
// (RunDueHealthErasure), and the api's tick retries what failed.
func (s *Store) RevokeConsent(ctx context.Context, userID uuid.UUID) error {
	return s.RevokeConsentWithin(ctx, userID, 0)
}

// RevokeConsentWithin is RevokeConsent that waits at most wait for the account's locks (0: as long as it takes). While
// an erasure of the account runs it holds the apply lock, and a request that waits for it holds a database connection:
// the caller uses a short wait when a job is already pending. It answers ErrConsentBusy when the wait ran out; the
// withdrawal is then not recorded and the caller asks the app to send it again (its revision bump is needed, D319).
func (s *Store) RevokeConsentWithin(ctx context.Context, userID uuid.UUID, wait time.Duration) error {
	erase := model.ErasesHealthDataOnWithdrawal(s.PrivacyPolicyVersion)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockWait(ctx, tx, wait); err != nil {
			return err
		}
		return revokeConsent(ctx, tx, userID, erase)
	})
	return busyIfLockTimeout(err, wait)
}

// revokeConsent withdraws the current consent. erase says the serving policy erases on withdrawal; a row whose own
// version erases gets its job either way. The jobs are set in the withdrawal's transaction, so a withdrawal that commits
// always carries them and a repeated one, which revokes nothing, makes none. The versions are read under the apply lock,
// so the rows that are revoked are the rows that were read, and the validity rule of the model function stays in Go.
func revokeConsent(ctx context.Context, tx pgx.Tx, userID uuid.UUID, erase bool) error {
	if _, err := tx.Exec(ctx, lockApply, userID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, policy_version FROM consents WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`, userID)
	if err != nil {
		return err
	}
	due := []int64{}
	for rows.Next() {
		var id int64
		var version string
		if err := rows.Scan(&id, &version); err != nil {
			return err
		}
		if erase || model.ErasesHealthDataOnWithdrawal(version) {
			due = append(due, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	revoked, err := tx.Exec(ctx, `UPDATE consents SET revoked_at = (`+consentEventAtSQL+`)
		WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`, userID)
	if err != nil {
		return err
	}
	// The jobs follow in the same transaction, one row each (no array parameter: not every pool registers the array
	// types); both statements commit or roll back together, under the apply lock.
	for _, id := range due {
		if _, err := tx.Exec(ctx, `UPDATE consents SET erase_due_at = statement_timestamp() WHERE id=$1 AND user_id=$2`, id, userID); err != nil {
			return err
		}
	}
	// D336: the weekly RYFT Age rows and the two per-day heart-zone keys are derived data that a 403 would hide
	// from the user, so a withdrawal erases them in the same transaction (the two exceptions to "a withdrawal
	// deletes nothing").
	if err := eraseRyftAge(ctx, tx, userID); err != nil {
		return err
	}
	for _, query := range []string{
		// D452: 0120 excludes link notices from held. The api cannot read kind or payload.
		`DELETE FROM provider_inbox WHERE user_id=$1 AND state='held'`,
		`DELETE FROM coach_decisions WHERE user_id=$1`,
		`DELETE FROM coach_decision_pending WHERE user_id=$1`,
		`DELETE FROM notifications_sent WHERE user_id=$1 AND category='COACH_GUARDRAIL'`,
		`DELETE FROM coach_guardrail_periods WHERE user_id=$1`, // the period's state goes with its claim (D380)
		// D469: a withdrawn account's scoring events kept by a pause or a block are not scored after it.
		`DELETE FROM scoring_deferred WHERE user_id=$1`,
	} {
		if _, err := tx.Exec(ctx, query, userID); err != nil {
			return statusStoreError{err}
		}
	}
	if _, err := tx.Exec(ctx, bumpConsentRev, userID); err != nil {
		return err
	}
	// With no grant to update, the withdrawal trigger cannot erase a
	// legacy draft that survived an earlier withdrawal.
	if revoked.RowsAffected() == 0 {
		return eraseRecognition(ctx, tx, userID)
	}
	return nil
}

// inviteAlphabet has no 0/O, 1/I/L: codes are read aloud and typed on a phone.
const inviteAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// NormalizeInvite turns what a user typed (any case, spaces, dashes) into the
// stored form RYFT7K3MQX9P; "" when it cannot be a code.
func NormalizeInvite(s string) string {
	s = strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\t", "").Replace(s))
	if !strings.HasPrefix(s, "RYFT") {
		s = "RYFT" + s
	}
	if len(s) != 12 {
		return ""
	}
	for _, r := range s[4:] {
		if !strings.ContainsRune(inviteAlphabet, r) {
			return ""
		}
	}
	return s
}

// ShowInvite formats a stored code for people: RYFT-7K3M-QX9P.
func ShowInvite(code string) string {
	if len(code) != 12 {
		return code
	}
	return code[:4] + "-" + code[4:8] + "-" + code[8:]
}

// newInviteCode draws 8 characters uniformly (bytes ≥ 248 are rejected, so the
// modulo is unbiased): 31^8 ≈ 8.5·10^11 codes.
func newInviteCode() (string, error) {
	out := make([]byte, 0, 8)
	b := make([]byte, 16)
	for len(out) < 8 {
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		for _, v := range b {
			if int(v) < 248 && len(out) < 8 {
				out = append(out, inviteAlphabet[int(v)%len(inviteAlphabet)])
			}
		}
	}
	return "RYFT" + string(out), nil
}

// FoldEmail is the form an address is compared in: the ASCII letters lower-cased and nothing else changed, not
// even whitespace (an address Supabase holds with a space around it is not the stored one). No plus-address or
// dot folding (both would widen who may redeem a bound code), and no Unicode case folding: the Kelvin sign
// would otherwise lower-case to an ASCII k and match a mailbox it is not.
func FoldEmail(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

// PrintableASCII says whether every byte of s is a visible ASCII character: no space, no control character, no
// DEL and nothing outside ASCII. It is the byte rule of an address in a bound code, on both sides: the operator's
// input (ParseInviteEmail) and the email Supabase holds for the account (a different byte string never matches).
func PrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// ParseInviteEmail validates the address an invite is made for and returns it in the stored form: printable
// ASCII without spaces, at most 254 characters, one @, a name, and a domain of at least two non-empty labels.
// It matches the CHECK of beta_invite_codes.email (migration 0033), which is the backstop. The address is
// never looked up.
func ParseInviteEmail(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 5 || len(s) > 254 {
		return "", false
	}
	if !PrintableASCII(s) {
		return "", false
	}
	e := FoldEmail(s)
	name, domain, ok := strings.Cut(e, "@")
	if !ok || name == "" || strings.Contains(domain, "@") {
		return "", false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, l := range labels {
		if l == "" {
			return "", false
		}
	}
	return e, true
}

// openInvite is the condition for a code that can be redeemed now (used by the lookup and by the
// statement that spends the use, so the two cannot drift). $1 is the stored code.
const openInvite = `code = $1 AND revoked_at IS NULL AND uses < max_uses AND (expires_at IS NULL OR expires_at > now())`

// BoundInviteEmail says whether code can be redeemed now and is bound to an email, and to which one. The
// caller asks Supabase for the account's confirmed email only then, so an unbound code never depends on
// that lookup and nothing is asked for a code that does not exist. A bound code that is not open reads
// as ("", false), like an unknown one: RedeemInvite refuses both the same way.
func (s *Store) BoundInviteEmail(ctx context.Context, code string) (email string, bound bool, err error) {
	norm := NormalizeInvite(code)
	if norm == "" {
		return "", false, nil
	}
	var e *string
	err = s.pool.QueryRow(ctx, `SELECT email FROM beta_invite_codes WHERE `+openInvite, norm).Scan(&e)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, err
	case e == nil:
		return "", false, nil
	}
	return *e, true, nil
}

// spendInvite uses one use of a code for an account and records who: one statement decides, so a use is
// never spent without its row and two accounts cannot both take the last one (the row lock of the UPDATE
// serialises them, and READ COMMITTED re-evaluates uses < max_uses and revoked_at for the second).
// $3 is the account's confirmed email, NULL when it has none: a bound code then never matches.
const spendInvite = `WITH spent AS (
	UPDATE beta_invite_codes SET uses = uses + 1
	WHERE ` + openInvite + `
	  AND (email IS NULL OR email = $3::text)
	  AND NOT EXISTS (SELECT 1 FROM beta_invite_uses WHERE code = $1 AND user_id = $2::uuid)
	RETURNING code)
INSERT INTO beta_invite_uses (code, user_id) SELECT code, $2::uuid FROM spent RETURNING code`

// RedeemInvite gives the user beta access with code. used says whether a use of the code was spent (false
// for an account that already had access, which is checked first and spends nothing). verifiedEmail is the
// email Supabase holds for the account and has confirmed ("" when it has none, it is not confirmed, or
// Supabase was not asked): a bound code is spent only for the same address, trimmed and lower-cased, with no
// plus-address or dot folding. Every refusal is ErrInvalidCode.
func (s *Store) RedeemInvite(ctx context.Context, userID uuid.UUID, code, verifiedEmail string) (used bool, err error) {
	var verified *string
	if e := FoldEmail(verifiedEmail); e != "" {
		verified = &e
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var has bool
		if err := tx.QueryRow(ctx, `SELECT beta_access_at IS NOT NULL FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&has); err != nil {
			return err
		}
		if has {
			return nil
		}
		norm := NormalizeInvite(code)
		if norm == "" {
			return ErrInvalidCode
		}
		var spent string
		err := tx.QueryRow(ctx, spendInvite, norm, userID, verified).Scan(&spent)
		var pgErr *pgconn.PgError
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrInvalidCode
		case errors.As(err, &pgErr) && pgErr.Code == "23505": // the primary key: this account has used the code
			return ErrInvalidCode
		case err != nil:
			return err
		}
		used = true
		_, err = tx.Exec(ctx, `UPDATE users SET beta_access_at = now(), beta_invite_code = $2 WHERE id=$1`, userID, norm)
		return err
	})
	return used, err
}

// NewInvite is what CreateInvite stores.
type NewInvite struct {
	Note      string
	MaxUses   int
	ExpiresAt *time.Time
	Email     *string // lower-cased and validated by the caller; nil: anyone with the code
	CreatedBy string  // "key:3fa1c2d9" or "user:<uuid>"
}

const inviteColumns = `code, note, max_uses, uses, expires_at, created_at, email, created_by, revoked_at`

func scanInvite(r pgx.Row) (model.BetaInvite, error) {
	var i model.BetaInvite
	var createdBy string
	err := r.Scan(&i.Code, &i.Note, &i.MaxUses, &i.Uses, &i.ExpiresAt, &i.CreatedAt, &i.Email, &createdBy, &i.RevokedAt)
	i.Code = ShowInvite(i.Code)
	i.CreatedBy = actorFromCreatedBy(createdBy)
	i.UsesBy = []model.InviteUse{}
	return i, err
}

// actorFromCreatedBy reads beta_invite_codes.created_by: "key" (the fingerprint was not kept: no id),
// "key:3fa1c2d9" or "user:<uuid>".
func actorFromCreatedBy(s string) model.Actor {
	kind, id, has := strings.Cut(s, ":")
	if !has || id == "" {
		return model.Actor{Kind: kind}
	}
	return model.Actor{Kind: kind, ID: &id}
}

// CreateInvite makes a new code (retrying the rare collision).
func (s *Store) CreateInvite(ctx context.Context, in NewInvite) (model.BetaInvite, error) {
	for attempt := 0; ; attempt++ {
		code, err := newInviteCode()
		if err != nil {
			return model.BetaInvite{}, err
		}
		inv, err := scanInvite(s.pool.QueryRow(ctx, `INSERT INTO beta_invite_codes (code, note, max_uses, expires_at, email, created_by)
			VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (code) DO NOTHING RETURNING `+inviteColumns,
			code, in.Note, in.MaxUses, in.ExpiresAt, in.Email, in.CreatedBy))
		if errors.Is(err, pgx.ErrNoRows) && attempt < 5 {
			continue
		}
		return inv, err
	}
}

// Invites lists every code, newest first, each with the accounts that redeemed it (oldest first) and still
// exist. Emails are as stored; the caller masks them. One snapshot, so a use is never listed without the
// code's count.
func (s *Store) Invites(ctx context.Context) ([]model.BetaInvite, error) {
	out := []model.BetaInvite{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+inviteColumns+` FROM beta_invite_codes ORDER BY created_at DESC, code`)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.BetaInvite, error) { return scanInvite(r) }); err != nil {
			return err
		}
		at := make(map[string]int, len(out))
		for k, inv := range out {
			at[NormalizeInvite(inv.Code)] = k
		}
		rows, err = tx.Query(ctx, `SELECT i.code, i.user_id, u.email, i.at FROM beta_invite_uses i JOIN users u ON u.id = i.user_id
			ORDER BY i.at, i.user_id`)
		if err != nil {
			return err
		}
		var code string
		var u model.InviteUse
		_, err = pgx.ForEachRow(rows, []any{&code, &u.UserID, &u.Email, &u.At}, func() error {
			if k, ok := at[code]; ok {
				u.ShortID = u.UserID.String()[:8]
				u.At = u.At.UTC()
				out[k].UsesBy = append(out[k].UsesBy, u)
			}
			u = model.InviteUse{}
			return nil
		})
		return err
	})
	return out, err
}

// RevokeInvite revokes a code: it stays listed and nobody redeems it any more; accounts that redeemed it
// keep their access. Idempotent (the first revoke time is kept). It also caps expires_at at the revoke
// time, so an image from before migration 0033, which reads no revoked_at, refuses the code too.
// ErrNotFound when the code is unknown.
func (s *Store) RevokeInvite(ctx context.Context, code string) error {
	norm := NormalizeInvite(code)
	if norm == "" {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `UPDATE beta_invite_codes
		SET revoked_at = COALESCE(revoked_at, now()),
		    expires_at = CASE WHEN revoked_at IS NULL THEN LEAST(COALESCE(expires_at, now()), now()) ELSE expires_at END
		WHERE code = $1`, norm)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// PurgeInviteEmails clears the emails and notes of codes that have not been redeemable for longer than age
// (revoked, expired, or used up that long ago): the address of someone who only asked for an invite (and a
// note that may name them) is not kept for good. A bound code loses its email and its note; an unbound code
// with a note loses the note (it may name someone too). Idempotent: a cleared code no longer matches. A
// used-up code whose account is gone has no use time left, so its creation time stands in. Clearing is safe:
// a code that cannot be redeemed cannot be widened by losing its binding. It also sets revoked_at on a bound
// code that is not used up, so a purged code stays dead even if someone later edits expires_at in SQL (a
// used-up code stays used up by itself and keeps its status). An unbound code keeps revoked_at as it is, so
// an expired one still reads expired, not revoked; an open one keeps its note.
func (s *Store) PurgeInviteEmails(ctx context.Context, age time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE beta_invite_codes c SET email = NULL, note = '',
		  revoked_at = CASE WHEN c.email IS NULL OR c.uses >= c.max_uses THEN c.revoked_at ELSE COALESCE(c.revoked_at, now()) END
		WHERE (c.email IS NOT NULL OR c.note <> '') AND (
		  c.revoked_at < now() - $1::interval
		  OR c.expires_at < now() - $1::interval
		  OR (c.uses >= c.max_uses AND COALESCE((SELECT max(i.at) FROM beta_invite_uses i WHERE i.code = c.code), c.created_at)
		      < now() - $1::interval))`, fmt.Sprintf("%d seconds", int64(age.Seconds())))
	return tag.RowsAffected(), err
}
