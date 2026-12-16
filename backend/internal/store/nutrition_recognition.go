package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/localday"
	"github.com/timkrebs/ryft/internal/model"
)

const (
	// RecognitionBudget is the maximum time available to produce a draft.
	RecognitionBudget    = 35 * time.Second
	recognitionLifetime  = 24 * time.Hour
	recognitionRetention = 7 * 24 * time.Hour
)

// Recognition refusals distinguish consent, availability, dispatch and budget failures.
var (
	ErrAIConsentRequired  = errors.New("meal photo AI consent required")
	ErrConsentRequired    = errors.New("current health-data consent required")
	ErrQuota              = errors.New("recognition daily quota reached")
	ErrCeiling            = errors.New("recognition monthly ceiling reached")
	ErrRecognitionReplay  = errors.New("recognition request already admitted")
	ErrClaimLost          = errors.New("recognition admission unavailable for dispatch")
	ErrSendDeadline       = errors.New("recognition send deadline passed")
	ErrGateClosed         = errors.New("recognition feature gate closed")
	ErrRecognitionAge     = errors.New("meal photo age gate closed")
	ErrRecognitionBeta    = errors.New("meal photo beta gate closed")
	ErrRecognitionPlus    = errors.New("meal photo requires Plus")
	ErrRecognitionNotOpen = errors.New("recognition draft is not open")
)

// RecognitionLimitError supplies the HTTP Retry-After value in whole seconds.
// Its cause is ErrQuota or ErrCeiling.
type RecognitionLimitError struct {
	Cause      error
	RetryAfter int
}

func (e *RecognitionLimitError) Error() string { return e.Cause.Error() }
func (e *RecognitionLimitError) Unwrap() error { return e.Cause }

func recognitionLimit(cause error, now, resetsAt time.Time) error {
	return &RecognitionLimitError{Cause: cause, RetryAfter: max(1, int(math.Ceil(resetsAt.Sub(now).Seconds())))}
}

// RecognitionPolicy holds the health policy in force and the provider route
// the AI consent must cover. Both gates fail closed.
type RecognitionPolicy struct {
	HealthVersion    string
	ProviderRoute    string
	NamesMealPhotoAI func(version, route string) bool
}

// AIGranted reports whether state is a grant that covers the route and the account's access.
// The privacy policy in force must also name the meal photo.
func (p RecognitionPolicy) AIGranted(state model.AIConsentPurposeState, allowListed bool) bool {
	return p.grantCovers(state, allowListed) && p.servingNames()
}

func (p RecognitionPolicy) names() func(version, route string) bool {
	if p.NamesMealPhotoAI == nil {
		return model.NamesMealPhotoAI
	}
	return p.NamesMealPhotoAI
}

// servingNames reports whether the policy in force names the meal photo for the route.
func (p RecognitionPolicy) servingNames() bool { return p.names()(p.HealthVersion, p.ProviderRoute) }

// grantCovers is AIGranted without the policy in force, so that admission can check the health grant between the two.
func (p RecognitionPolicy) grantCovers(state model.AIConsentPurposeState, allowListed bool) bool {
	return state.Choice != nil && *state.Choice == "granted" && state.PolicyVersion != nil && state.DecidedAt != nil &&
		p.names()(*state.PolicyVersion, p.ProviderRoute) && (allowListed || model.NamesMealPhotoPublic(*state.PolicyVersion))
}

// RequireRecognitionHealth checks the current health grant inside the caller's
// transaction. For confirm, call it when the ordinary meal write requires consent.
func RequireRecognitionHealth(ctx context.Context, tx pgx.Tx, user uuid.UUID, version string) error {
	if version == "" {
		return ErrConsentRequired
	}
	current, err := currentConsent(ctx, tx, user)
	if err != nil {
		return err
	}
	if current == nil || current.PolicyVersion != version {
		return ErrConsentRequired
	}
	return nil
}

// RecognitionEchoes are the five validated request fields that follow a draft.
type RecognitionEchoes struct {
	InputMethod *string    `json:"input_method"`
	ConsumedAt  *time.Time `json:"consumed_at"`
	Timezone    *string    `json:"timezone"`
	MealType    *string    `json:"meal_type"`
	Language    *string    `json:"language"`
}

// RecognitionAdmission carries the attempt identity and both admitting
// revisions. Hold on to it until storing the draft, even if a withdrawal
// deletes the database row in the meantime.
type RecognitionAdmission struct {
	ID              uuid.UUID        `json:"id"`
	AttemptID       uuid.UUID        `json:"-"`
	ReservedUsage   RecognitionUsage `json:"-"`
	UserID          uuid.UUID        `json:"-"`
	ClientRequestID uuid.UUID        `json:"client_request_id"`
	AdmittedAt      time.Time        `json:"admitted_at"`
	QuotaDay        string           `json:"quota_day"`
	ClaimedAt       *time.Time       `json:"claimed_at"`
	RecognitionEchoes
	Market         *string `json:"market"`
	AIRevision     string  `json:"-"`
	ConsentRev     int64   `json:"-"`
	Drafted        bool    `json:"drafted"`
	memoryRevision *int64
	aiDecidedAt    time.Time
	writeStarted   bool
	writeStartedAt *time.Time
	usageRecorded  bool
}

const recognitionAdmissionColumns = `id, attempt_id, user_id, client_request_id, admitted_at, quota_day::text, claimed_at,
	input_method, consumed_at, timezone, meal_type, language, market, ai_revision, ai_decided_at, consent_rev,
	drafted, write_started, write_started_at, usage_recorded, recognition_memory_revision`

func scanRecognitionAdmission(row pgx.Row) (RecognitionAdmission, error) {
	var a RecognitionAdmission
	err := row.Scan(&a.ID, &a.AttemptID, &a.UserID, &a.ClientRequestID, &a.AdmittedAt, &a.QuotaDay, &a.ClaimedAt,
		&a.InputMethod, &a.ConsumedAt, &a.Timezone, &a.MealType, &a.Language, &a.Market, &a.AIRevision, &a.aiDecidedAt, &a.ConsentRev,
		&a.Drafted, &a.writeStarted, &a.writeStartedAt, &a.usageRecorded, &a.memoryRevision)
	return a, err
}

// AdmitInput binds a validated photo request to the current consent and budget policy.
type AdmitInput struct {
	UserID          uuid.UUID
	Request         model.NutritionRecognitionImagePost // Validated echoes and revision. The image is never used by the store.
	Policy          RecognitionPolicy
	PhotoLimit      int
	CeilingMicroUSD int64
	Reservation     RecognitionUsage
}

// AdmitRecognition checks both grants and budgets and records one charged
// admission with the current memory revision (D407). ErrRecognitionReplay
// tells the caller to rerun RecognitionReplay.
func (s *Store) AdmitRecognition(ctx context.Context, in AdmitInput) (RecognitionAdmission, error) {
	var a RecognitionAdmission
	err := s.withApplyLock(ctx, in.UserID, func(tx pgx.Tx) error {
		p := in.Request
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM nutrition_recognition_admissions
			WHERE user_id=$1 AND client_request_id=$2)`, in.UserID, p.ClientRequestID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrRecognitionReplay
		}
		allowListed, err := checkRecognitionFlags(ctx, tx, in.UserID)
		if err != nil {
			return err
		}
		ai, err := currentMealPhotoConsent(ctx, tx, in.UserID)
		if err != nil {
			return err
		}
		if ai.Revision != "" && ai.Revision != p.AIConsentRevision {
			return ErrConsentChanged
		}
		if !in.Policy.grantCovers(ai, allowListed) {
			return ErrAIConsentRequired
		}
		if err := RequireRecognitionHealth(ctx, tx, in.UserID, in.Policy.HealthVersion); err != nil {
			return err
		}
		// The health grant answers first; a serving policy that does not name the meal photo admits no model call.
		if !in.Policy.servingNames() {
			return ErrAIConsentRequired
		}
		q, err := readRecognitionQuota(ctx, tx, in.UserID)
		if err != nil {
			return err
		}
		if q.photos >= in.PhotoLimit {
			return recognitionLimit(ErrQuota, q.now, q.resetsAt)
		}
		attempt := uuid.New()
		if err := reserveRecognitionSpend(ctx, tx, q.now, attempt, in.CeilingMicroUSD, in.Reservation); err != nil {
			return err
		}
		a, err = scanRecognitionAdmission(tx.QueryRow(ctx, `INSERT INTO nutrition_recognition_admissions
			(id, user_id, client_request_id, admitted_at, quota_day, input_method, consumed_at, timezone, meal_type, language,
			 market, ai_revision, ai_decided_at, consent_rev, attempt_id, recognition_memory_revision)
			VALUES ($1,$2,$3,$4,$5::date,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,
			  (SELECT recognition_memory_revision FROM users WHERE id=$2))
			ON CONFLICT (user_id, client_request_id) DO NOTHING RETURNING `+recognitionAdmissionColumns,
			uuid.New(), in.UserID, p.ClientRequestID, q.now, q.day, p.InputMethod, p.ConsumedAt, p.Timezone, p.MealType,
			p.Language, p.Market, ai.Revision, ai.DecidedAt, q.consentRev, attempt))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRecognitionReplay
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO nutrition_recognition_quota (user_id,day,photos) VALUES ($1,$2::date,1)
			ON CONFLICT (user_id,day) DO UPDATE SET photos=nutrition_recognition_quota.photos+1`, in.UserID, q.day)
		return err
	})
	if err != nil {
		return RecognitionAdmission{}, err
	}
	a.ReservedUsage = in.Reservation
	return a, nil
}

type recognitionQuotaState struct {
	now, resetsAt       time.Time
	day                 string
	consentRev          int64
	photos, unsupported int
}

func readRecognitionQuota(ctx context.Context, tx pgx.Tx, user uuid.UUID) (recognitionQuotaState, error) {
	var q recognitionQuotaState
	var zone string
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp(), tz, consent_rev FROM users WHERE id=$1`, user).
		Scan(&q.now, &zone, &q.consentRev); err != nil {
		return q, err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return q, err
	}
	local := q.now.In(loc)
	q.day = local.Format(time.DateOnly)
	q.resetsAt = localday.DayStartIn(local.Year(), local.Month(), local.Day()+1, loc)
	err = tx.QueryRow(ctx, `SELECT photos, unsupported FROM nutrition_recognition_quota WHERE user_id=$1 AND day=$2::date`,
		user, q.day).Scan(&q.photos, &q.unsupported)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return q, err
}

// RecognitionQuotaInput supplies the photo, refused-image and spend limits.
type RecognitionQuotaInput struct {
	UserID                       uuid.UUID
	PhotoLimit, UnsupportedLimit int
	CeilingMicroUSD              int64
	ReserveMicroUSD              int64
}

// CheckRecognitionQuota is the advisory budget check before image decoding.
// AdmitRecognition and RecordUnsupportedRecognition enforce their own limits.
func (s *Store) CheckRecognitionQuota(ctx context.Context, in RecognitionQuotaInput) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q, err := readRecognitionQuota(ctx, tx, in.UserID)
		if err != nil {
			return err
		}
		if q.photos >= in.PhotoLimit || q.unsupported >= in.UnsupportedLimit {
			return recognitionLimit(ErrQuota, q.now, q.resetsAt)
		}
		return checkRecognitionCeiling(ctx, tx, q.now, recognitionMonth(q.now).Format(time.DateOnly), in.CeilingMicroUSD, in.ReserveMicroUSD)
	})
}

// RecordUnsupportedRecognition spends one rejected-image slot. Only a
// successful increment may produce an image_unsupported response.
func (s *Store) RecordUnsupportedRecognition(ctx context.Context, in RecognitionQuotaInput) error {
	return s.withApplyLock(ctx, in.UserID, func(tx pgx.Tx) error {
		q, err := readRecognitionQuota(ctx, tx, in.UserID)
		if err != nil {
			return err
		}
		if q.unsupported >= in.UnsupportedLimit || q.photos >= in.PhotoLimit {
			return recognitionLimit(ErrQuota, q.now, q.resetsAt)
		}
		_, err = tx.Exec(ctx, `INSERT INTO nutrition_recognition_quota (user_id,day,unsupported) VALUES ($1,$2::date,1)
			ON CONFLICT (user_id,day) DO UPDATE SET unsupported=nutrition_recognition_quota.unsupported+1`, in.UserID, q.day)
		return err
	})
}

// RollbackAdmission erases an unclaimed admission and refunds the photo to its
// original quota day. A draft recovered after the budget keeps its count.
func (s *Store) RollbackAdmission(ctx context.Context, user, id uuid.UUID) error {
	return s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		return takeBackRecognition(ctx, tx, user, id, false)
	})
}

func takeBackRecognition(ctx context.Context, tx pgx.Tx, user, id uuid.UUID, final bool) error {
	var attempt uuid.UUID
	err := tx.QueryRow(ctx, `WITH removed AS (
		DELETE FROM nutrition_recognition_admissions WHERE user_id=$1 AND id=$2 AND NOT drafted
			AND NOT write_started AND (claimed_at IS NULL OR $3) RETURNING quota_day, attempt_id
	), refund AS (
		UPDATE nutrition_recognition_quota q SET photos=q.photos-1 FROM removed r
		WHERE q.user_id=$1 AND q.day=r.quota_day
	)
	SELECT attempt_id FROM removed`, user, id, final).Scan(&attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return releaseRecognitionSpend(ctx, tx, []uuid.UUID{attempt})
}

func eraseRecognition(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT public.erase_meal_photo_recognition($1)`, user)
	return err
}

// RecognitionAdult checks the minimum age in the year of the account's timezone.
func RecognitionAdult(u model.User, now time.Time) bool {
	loc, err := time.LoadLocation(u.TZ)
	return err == nil && u.BirthYear != nil && model.RyftAgeAdult(now.In(loc).Year(), *u.BirthYear)
}

// RecognitionPlusPolicy carries the feature map and the account's entitlement evaluator.
type RecognitionPlusPolicy struct {
	Features   map[string]bool
	IsEntitled func(PlusAccountFacts, time.Time) bool
}

// CheckRecognitionPlus applies the feature map and current Plus entitlement.
// Dispatch uses the same policy with facts read in its write transaction.
func (s *Store) CheckRecognitionPlus(ctx context.Context, user uuid.UUID, policy RecognitionPlusPolicy, now time.Time) error {
	var facts PlusAccountFacts
	if policy.requiresPlus() {
		var err error
		facts, err = s.PlusFacts(ctx, user)
		if err != nil {
			return err
		}
	}
	return policy.check(facts, now)
}

func (p RecognitionPlusPolicy) requiresPlus() bool { return p.Features["nutrition.photo"] }

func (p RecognitionPlusPolicy) check(facts PlusAccountFacts, now time.Time) error {
	required, offered := p.Features["nutrition.photo"]
	if !offered || (required && (p.IsEntitled == nil || !p.IsEntitled(facts, now))) {
		return ErrRecognitionPlus
	}
	return nil
}

// ClaimInput supplies an admission and the policies to recheck at dispatch.
type ClaimInput struct {
	UserID, ID        uuid.UUID
	Policy            RecognitionPolicy
	Plus              RecognitionPlusPolicy
	RequireBetaAccess bool
	SendWindow        time.Duration // Route budget minus the provider timeout.
	SendBy            time.Time     // Latest write start that leaves time before the request deadline.
	CeilingMicroUSD   int64
}

// ClaimRecognition durably claims the one dispatch. Every attempt must obtain
// its own successful claim before reaching the final check.
func (s *Store) ClaimRecognition(ctx context.Context, in ClaimInput, gateOpen func() error) error {
	return s.dispatchRecognition(ctx, in, gateOpen, nil)
}

// FinalCheckRecognition rechecks a claimed dispatch and invokes write while the
// consent lock is held. The writer must honor the context's two-second deadline.
// Call this once after a successful ClaimRecognition, even on a write or commit error.
func (s *Store) FinalCheckRecognition(ctx context.Context, in ClaimInput, gateOpen func() error, write func(context.Context) error) error {
	if write == nil {
		return errors.New("recognition dispatch writer is required")
	}
	return s.dispatchRecognition(ctx, in, gateOpen, write)
}

func (s *Store) dispatchRecognition(ctx context.Context, in ClaimInput, gateOpen func() error, write func(context.Context) error) error {
	final := write != nil
	var outcome error
	err := s.withApplyLock(ctx, in.UserID, func(tx pgx.Tx) error {
		// Birth-year patches hold the apply lock. Timezone-only patches,
		// beta changes and admin grants serialize on the users row. SHARE
		// allows the key-share locks taken by purchase binding foreign keys.
		var profile model.User
		if err := tx.QueryRow(ctx, `SELECT birth_year,tz,beta_access_at IS NOT NULL FROM users WHERE id=$1 FOR SHARE`, in.UserID).
			Scan(&profile.BirthYear, &profile.TZ, &profile.BetaAccess); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrClaimLost
			}
			return err
		}
		a, err := scanRecognitionAdmission(tx.QueryRow(ctx, `SELECT `+recognitionAdmissionColumns+
			` FROM nutrition_recognition_admissions WHERE user_id=$1 AND id=$2 FOR UPDATE`, in.UserID, in.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrClaimLost
		}
		if err != nil {
			return err
		}
		if a.Drafted || a.writeStarted || (a.ClaimedAt != nil) != final {
			return ErrClaimLost
		}
		// Hold the attempt lock through the final write so a sweep cannot
		// reconcile it while a writer is starting.
		state := "reserved"
		if final {
			state = "armed"
		}
		var month string
		err = tx.QueryRow(ctx, `SELECT month::text FROM model_spend_attempts WHERE id=$1 AND state=$2 FOR UPDATE`,
			a.AttemptID, state).Scan(&month)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrClaimLost
		}
		if err != nil {
			return err
		}
		if err := checkRecognitionDispatch(ctx, tx, a, in, profile, month); err != nil {
			switch {
			case errors.Is(err, ErrConsentChanged), errors.Is(err, ErrGateClosed), errors.Is(err, ErrCeiling),
				errors.Is(err, ErrRecognitionAge), errors.Is(err, ErrRecognitionPlus), errors.Is(err, ErrRecognitionBeta):
				outcome = err
			default:
				return err
			}
		} else if gateOpen != nil {
			outcome = gateOpen()
		}
		if outcome != nil {
			return takeBackRecognition(ctx, tx, in.UserID, in.ID, final)
		}
		// Read the database clock after all gates. A deadline refusal
		// preserves the counted admission without setting the write marker.
		admittedSendBy := a.AdmittedAt.Add(in.SendWindow)
		var requestSendBy *time.Time
		if !in.SendBy.IsZero() {
			requestSendBy = &in.SendBy
		}
		if final {
			tag, err := tx.Exec(ctx, `UPDATE nutrition_recognition_admissions
				SET write_started=true, write_started_at=stamp.now
				FROM (SELECT clock_timestamp() AS now) stamp
				WHERE user_id=$1 AND id=$2 AND stamp.now<$3 AND ($4::timestamptz IS NULL OR stamp.now<=$4)`,
				in.UserID, in.ID, admittedSendBy, requestSendBy)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				outcome = ErrSendDeadline
				return releaseRecognitionSpend(ctx, tx, []uuid.UUID{a.AttemptID})
			}
		} else {
			var now time.Time
			if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
				return err
			}
			if !now.Before(admittedSendBy) || (requestSendBy != nil && now.After(*requestSendBy)) {
				outcome = ErrSendDeadline
				return releaseRecognitionSpend(ctx, tx, []uuid.UUID{a.AttemptID})
			}
			if _, err := tx.Exec(ctx, `UPDATE model_spend_attempts SET state='armed', armed_at=$2 WHERE id=$1`,
				a.AttemptID, now); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET claimed_at=$3 WHERE user_id=$1 AND id=$2`,
				in.UserID, in.ID, now)
			return err
		}
		writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		outcome = write(writeCtx)
		return nil
	})
	if err != nil {
		return err
	}
	return outcome
}

func checkRecognitionDispatch(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, in ClaimInput, profile model.User, month string) error {
	policyVersion, err := checkRecognitionGrants(ctx, tx, a, in.Policy)
	if err != nil {
		if errors.Is(err, ErrAIConsentRequired) || errors.Is(err, ErrConsentRequired) {
			return ErrConsentChanged
		}
		return err
	}
	if in.RequireBetaAccess && !profile.BetaAccess {
		return ErrRecognitionBeta
	}
	var purchaseIDs []string
	if in.Plus.requiresPlus() {
		// Period and renewal writers lock the parent, including before an
		// insert carrying a revocation. A rebind out of the account locks the
		// same row. A new binding into the account can only add eligibility.
		// Take these locks before flags: account erasure uses that order,
		// including for purchases that carry a token of the erased account.
		var err error
		purchaseIDs, err = plusPurchaseIDs(ctx, tx, a.UserID, true)
		if err != nil {
			return err
		}
	}
	allowListed, err := checkRecognitionFlags(ctx, tx, a.UserID)
	if err != nil {
		return err
	}
	if !allowListed && !model.NamesMealPhotoPublic(policyVersion) {
		return ErrConsentChanged
	}
	var facts PlusAccountFacts
	if in.Plus.requiresPlus() {
		var err error
		facts, err = readPlusFacts(ctx, tx, a.UserID, purchaseIDs, true)
		if err != nil {
			return err
		}
	}
	// Sample the database clock after the eligibility locks have been acquired.
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return err
	}
	if !RecognitionAdult(profile, now) {
		return ErrRecognitionAge
	}
	if err := in.Plus.check(facts, now); err != nil {
		return err
	}
	return checkRecognitionCeiling(ctx, tx, now, month, in.CeilingMicroUSD, 0)
}

// Read the current rows in the write transaction and report explicit tester access.
func checkRecognitionFlags(ctx context.Context, tx pgx.Tx, user uuid.UUID) (allowListed bool, err error) {
	rows, err := tx.Query(ctx, `SELECT `+flagColumns+` FROM feature_flags
		WHERE key IN ($1,$2,$3) ORDER BY key FOR SHARE`, model.FlagNutritionRecognition, model.FlagNutritionDiary, model.FlagNutrition)
	if err != nil {
		return false, err
	}
	active, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.FeatureFlag, error) { return scanFlag(row) })
	if err != nil {
		return false, err
	}
	on := flags.Evaluate(active, user)
	if !on[model.FlagNutritionRecognition] || (!on[model.FlagNutritionDiary] && !on[model.FlagNutrition]) {
		return false, ErrGateClosed
	}
	return flags.AllowListed(active, model.FlagNutritionRecognition, user), nil
}

func checkRecognitionGrants(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, policy RecognitionPolicy) (string, error) {
	ai, err := currentMealPhotoConsent(ctx, tx, a.UserID)
	if err != nil {
		return "", err
	}
	// The dispatch check applies the current rollout policy once it has locked the flags.
	if !policy.AIGranted(ai, true) || !ai.DecidedAt.Equal(a.aiDecidedAt) {
		return "", ErrAIConsentRequired
	}
	var rev int64
	err = tx.QueryRow(ctx, `SELECT consent_rev FROM users WHERE id=$1`, a.UserID).Scan(&rev)
	if err != nil {
		return "", err
	}
	// Health consent events rotate both revisions. When the AI choice is
	// still the admitting choice, a changed health revision identifies its withdrawal.
	if rev != a.ConsentRev {
		return "", ErrConsentRequired
	}
	if ai.Revision != a.AIRevision {
		return "", ErrAIConsentRequired
	}
	return *ai.PolicyVersion, RequireRecognitionHealth(ctx, tx, a.UserID, policy.HealthVersion)
}
