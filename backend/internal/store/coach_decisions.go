package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// CoachHistoryDays is the number of local dates retained for decision export.
const CoachHistoryDays = 400

var errCoachPendingChanged = errors.New("coach work changed during read")

// CoachDecisionNames applies the decision log naming policy.
func (s *Store) CoachDecisionNames(version string) bool {
	if s.CoachLogNames != nil {
		return s.CoachLogNames(version)
	}
	return model.NamesCoachDecisions(s.PrivacyPolicyVersion) && model.NamesCoachDecisions(version)
}

// CoachSubject reads the brief’s account settings and current consent in one snapshot.
func (s *Store) CoachSubject(ctx context.Context, user uuid.UUID) (model.User, error) {
	out := model.User{ID: user}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT tz,birth_year,sleep_base_min FROM users WHERE id=$1`, user).
			Scan(&out.TZ, &out.BirthYear, &out.SleepBaseMin); err != nil {
			return err
		}
		var err error
		out.Consent, err = currentConsent(ctx, tx, user)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return out, err
}

// EnqueueCoachDue fixes the day's due instant and admits pending work in the outbox transaction.
//
// The due marker is normally written with the morning score (UpsertDailyScore), so a failed enqueue here
// rolls back everything but the marker and emitted_at stays NULL: the retry (the end-of-day sweep) admits
// against the stored due_at, never against now or against midnight, so a grant given after the morning score
// cannot admit a new row for the day (the stored cutoff governs new rows only; the outcomes of rows that
// survive are admitted under the current naming grant whenever it was given). Without a marker the call writes it: the morning trigger at now (only for the local
// today), the end-of-day trigger at the given instant. A marker that was emitted admits nothing again.
//
// The flag gates new rows only: with it off the marker is still fixed, and only the outcomes of days that
// already have a decision row (or a row in flight) are admitted, so existing rows finalize (D361).
//
// emit runs in the transaction, once per admission: always for the morning trigger (its push), for the
// end-of-day trigger when the flag is on or something was admitted. A marker the end-of-day trigger settled
// without emitting is marked emitted all the same, or the sweep would lock the account for it for three days.
func (s *Store) EnqueueCoachDue(ctx context.Context, user uuid.UUID, day string, at *time.Time, trigger string, emit func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		on, err := todayRecommendationOn(ctx, tx, user)
		if err != nil {
			return err
		}
		marker, err := fixCoachDue(ctx, tx, user, day, at, trigger)
		if err != nil {
			return err
		}
		morning := trigger != model.CoachDueEndOfDay
		switch {
		case marker == nil:
			// No account, or a morning for a day that is not the account's local today: no marker, nothing admitted.
			if !morning {
				return nil
			}
			return emit(tx)
		case marker.emitted && !morning:
			return nil
		}
		admitted := false
		if !marker.emitted {
			if admitted, err = s.admitCoachDue(ctx, tx, user, day, marker.dueAt, on); err != nil {
				return err
			}
		}
		if morning || on || admitted {
			if err := emit(tx); err != nil {
				return err
			}
		}
		if marker.emitted {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE coach_decision_due SET emitted_at=clock_timestamp()
			WHERE user_id=$1 AND day=$2::date AND emitted_at IS NULL`, user, day)
		return err
	})
}

// coachDueMarker is the stored due moment of one (account, day).
type coachDueMarker struct {
	dueAt   time.Time
	emitted bool
}

// fixCoachDue reads the day's marker, writing it first when there is none (see EnqueueCoachDue). It returns
// nil when there is no marker and none could be written. The account's lock is held, and a concurrent
// UpsertDailyScore writes the same row with ON CONFLICT DO NOTHING, so one of the two wins and the other reads it.
func fixCoachDue(ctx context.Context, tx pgx.Tx, user uuid.UUID, day string, at *time.Time, trigger string) (*coachDueMarker, error) {
	var m coachDueMarker
	err := tx.QueryRow(ctx, `INSERT INTO coach_decision_due (user_id,day,due_at,trigger)
		SELECT id,$2::date,COALESCE($3::timestamptz,clock_timestamp()),$4 FROM users
		WHERE id=$1 AND ($4='end_of_day' OR $2::date=(clock_timestamp() AT TIME ZONE tz)::date)
		ON CONFLICT DO NOTHING RETURNING due_at`, user, day, at, trigger).Scan(&m.dueAt)
	if err == nil {
		return &m, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	err = tx.QueryRow(ctx, `SELECT due_at, emitted_at IS NOT NULL FROM coach_decision_due
		WHERE user_id=$1 AND day=$2::date`, user, day).Scan(&m.dueAt, &m.emitted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// admitCoachDue queues the day's pending work for the grant that is current now, if it names the log. The
// stored due moment governs new rows only: a 'row' record is queued when the flag is on (rows) and the grant
// was given before due. An outcome record is for a row that survives (a decision row, or a row in flight), the
// log already holds it, so it is queued under the current naming grant whenever that was given: a grant
// accepted after due still finalizes the rows an earlier grant wrote (D361). With the flag off, an outcome is
// queued only for a day that already has a decision row. It reports whether it queued anything.
func (s *Store) admitCoachDue(ctx context.Context, tx pgx.Tx, user uuid.UUID, day string, due time.Time, rows bool) (bool, error) {
	grant, err := currentConsent(ctx, tx, user)
	if err != nil || grant == nil || !s.CoachDecisionNames(grant.PolicyVersion) {
		return false, err
	}
	newRow := rows && grant.GrantedAt.Before(due)
	tag, err := tx.Exec(ctx, `INSERT INTO coach_decision_pending (user_id,day,kind,grant_id)
		SELECT $1::uuid,$2::date,'row',$3::bigint WHERE $4::boolean
		UNION ALL SELECT $1,$2::date-1,'outcome',$3 WHERE
			EXISTS (SELECT FROM coach_decisions WHERE user_id=$1 AND day=$2::date-1)
			OR EXISTS (SELECT FROM coach_decision_pending WHERE user_id=$1 AND day=$2::date-1 AND kind='row')
		UNION ALL SELECT $1,$2::date,'outcome',$3 WHERE
			EXISTS (SELECT FROM coach_decision_due WHERE user_id=$1 AND day=$2::date+1)
			AND ($4::boolean OR EXISTS (SELECT FROM coach_decisions WHERE user_id=$1 AND day=$2::date))
		ON CONFLICT DO NOTHING`, user, day, grant.ID, newRow)
	return err == nil && tag.RowsAffected() > 0, err
}

// CoachDueCandidate is one (account, local day) the end-of-day sweep may still have to mark.
type CoachDueCandidate struct {
	User uuid.UUID
	TZ   string
	Day  string // YYYY-MM-DD in the account's time zone, by the database clock
}

// CoachDueCandidates lists the (account, day) pairs of the last three local days, today excluded,
// for accounts whose current grant names the log and whose day has no due marker yet, or one that was
// never emitted (the morning enqueue failed after the score wrote it), so the sweep takes the account
// lock only for work that is not done. The flag is not read: with it off the sweep still finalizes
// the outcomes of existing decisions. EnqueueCoachDue's marker check stays the authority: a marker
// emitted after this read makes the enqueue a no-op.
func (s *Store) CoachDueCandidates(ctx context.Context, versions []string) ([]CoachDueCandidate, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id,u.tz,((clock_timestamp() AT TIME ZONE u.tz)::date + o.n)::text
		FROM users u
		JOIN pg_timezone_names z ON z.name=u.tz
		JOIN LATERAL (SELECT policy_version FROM consents WHERE user_id=u.id AND kind='health_processing'
			AND revoked_at IS NULL ORDER BY granted_at DESC,id DESC LIMIT 1) c ON true
		CROSS JOIN generate_series(-3,-1) AS o(n)
		LEFT JOIN coach_decision_due due ON due.user_id=u.id AND due.day=(clock_timestamp() AT TIME ZONE u.tz)::date + o.n
		WHERE c.policy_version=ANY($1::text[]) AND due.emitted_at IS NULL
		ORDER BY u.id,2,3`, versions)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CoachDueCandidate])
}

// PruneCoachDue removes markers beyond the seven-day replay window.
func (s *Store) PruneCoachDue(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM coach_decision_due WHERE due_at < now() - interval '7 days'`)
	return err
}

// CoachPending holds the admitting grant for one row or outcome.
type CoachPending struct {
	Day, Kind string
	GrantID   int64
}

// CoachPending returns work in day order with each row before its outcome.
func (s *Store) CoachPending(ctx context.Context, user uuid.UUID, through string) ([]CoachPending, error) {
	rows, err := s.pool.Query(ctx, `SELECT day::text,kind,grant_id FROM coach_decision_pending
		WHERE user_id=$1 AND day<=$2::date ORDER BY day,kind DESC`, user, through)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CoachPending])
}

// WriteCoachDecision inserts a brief once and consumes the pending row.
func (s *Store) WriteCoachDecision(ctx context.Context, user uuid.UUID, work CoachPending, grant *model.Consent, names func(string) bool, decision model.CoachDecision) error {
	return s.finishCoachPending(ctx, user, work, grant, names, func(tx pgx.Tx) error {
		brief, err := json.Marshal(decision.Brief)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO coach_decisions (user_id,day,brief,model_version,coaching_version,grant_id)
			VALUES ($1,$2::date,$3::jsonb,$4,$5,$6) ON CONFLICT DO NOTHING`,
			user, work.Day, string(brief), decision.ModelVersion, decision.CoachingVersion, grant.ID)
		return err
	})
}

// WriteCoachOutcome finalizes an existing decision and consumes the pending outcome.
func (s *Store) WriteCoachOutcome(ctx context.Context, user uuid.UUID, work CoachPending, grant *model.Consent, names func(string) bool, outcome model.CoachOutcome) error {
	return s.finishCoachPending(ctx, user, work, grant, names, func(tx pgx.Tx) error {
		body, err := json.Marshal(outcome)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE coach_decisions SET outcome=$3::jsonb, final_at=clock_timestamp()
			WHERE user_id=$1 AND day=$2::date AND outcome IS NULL`, user, work.Day, string(body))
		if err != nil || tag.RowsAffected() != 0 {
			return err
		}
		var waiting bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM coach_decision_pending
			WHERE user_id=$1 AND day=$2::date AND kind='row')
			AND NOT EXISTS (SELECT FROM coach_decisions WHERE user_id=$1 AND day=$2::date)`, user, work.Day).Scan(&waiting)
		if err == nil && waiting {
			return errCoachPendingChanged
		}
		return err
	})
}

func (s *Store) finishCoachPending(ctx context.Context, user uuid.UUID, work CoachPending, grant *model.Consent,
	names func(string) bool, write func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		var id int64
		var expired bool
		err := tx.QueryRow(ctx, `SELECT p.grant_id,p.day < (clock_timestamp() AT TIME ZONE u.tz)::date - 399
			FROM coach_decision_pending p JOIN users u ON u.id=p.user_id
			WHERE p.user_id=$1 AND p.day=$2::date AND p.kind=$3`, user, work.Day, work.Kind).Scan(&id, &expired)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		current, err := currentConsent(ctx, tx, user)
		if err != nil {
			return err
		}
		if !expired {
			if current == nil || id != current.ID || !sameGrant(current, grant) || id != work.GrantID {
				return errCoachPendingChanged
			}
			if names(current.PolicyVersion) {
				if err := write(tx); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM coach_decision_pending WHERE user_id=$1 AND day=$2::date AND kind=$3`, user, work.Day, work.Kind)
		return err
	})
}

// DropExpiredCoachPending discards expired work before computing its brief.
func (s *Store) DropExpiredCoachPending(ctx context.Context, user uuid.UUID, work CoachPending) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM coach_decision_pending p USING users u WHERE u.id=p.user_id
		AND p.user_id=$1 AND p.day=$2::date AND p.kind=$3 AND p.day < (clock_timestamp() AT TIME ZONE u.tz)::date - 399`, user, work.Day, work.Kind)
	return err
}

// GuardrailClaimDays is how long a COACH_GUARDRAIL claim in notifications_sent can still matter:
// ClaimGuardrail looks back at most 60 days (an open period); one more covers the user's own zone.
const GuardrailClaimDays = 61

// PruneCoachLog removes bounded batches of expired decisions and pending records, and of
// COACH_GUARDRAIL claims older than GuardrailClaimDays: the claim's category says the user had a
// guardrail, so it does not outlive the lookback that reads it (D361).
func (s *Store) PruneCoachLog(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM notifications_sent WHERE ctid IN (
		SELECT n.ctid FROM notifications_sent n JOIN users u ON u.id=n.user_id
		WHERE n.category=$1 AND n.day < (now() AT TIME ZONE u.tz)::date - $2::int ORDER BY n.day LIMIT 5000)`,
		model.NotifyCoachGuardrail, GuardrailClaimDays); err != nil {
		return err
	}
	for _, table := range []string{"coach_decisions", "coach_decision_pending"} {
		if _, err := s.pool.Exec(ctx, `DELETE FROM `+table+` WHERE ctid IN (
			SELECT d.ctid FROM `+table+` d JOIN users u ON u.id=d.user_id
			WHERE d.day < (now() AT TIME ZONE u.tz)::date - 399 ORDER BY d.day LIMIT 5000)`); err != nil {
			return err
		}
	}
	return nil
}

const coachDecisionColumns = `d.day::text,d.brief,d.model_version,d.coaching_version,d.written_at,d.outcome,d.final_at`

func scanCoachDecision(row pgx.Row) (model.CoachDecision, error) {
	var out model.CoachDecision
	var finalAt *time.Time
	err := row.Scan(&out.Day, &out.Brief, &out.ModelVersion, &out.CoachingVersion, &out.WrittenAt, &out.Outcome, &finalAt)
	if out.Outcome != nil && finalAt != nil {
		out.Outcome.FinalAt = finalAt.UTC()
	}
	out.WrittenAt = out.WrittenAt.UTC()
	return out, err
}

// CoachDecision reads a single prior decision under the grant used by the brief.
func (s *Store) CoachDecision(ctx context.Context, user uuid.UUID, day string, grant *model.Consent) (*model.CoachDecision, error) {
	if grant == nil {
		return nil, nil
	}
	out, err := scanCoachDecision(s.pool.QueryRow(ctx, `SELECT `+coachDecisionColumns+`
		FROM coach_decisions d WHERE d.user_id=$1 AND d.day=$2::date
		AND $3=(SELECT id FROM consents WHERE user_id=$1 AND kind='health_processing'
			AND revoked_at IS NULL ORDER BY granted_at DESC,id DESC LIMIT 1)`, user, day, grant.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &out, err
}

// CoachDecisions exports the account’s decisions in ascending day order.
func (s *Store) CoachDecisions(ctx context.Context, user uuid.UUID, from, to string) ([]model.CoachDecision, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+coachDecisionColumns+`
		FROM coach_decisions d WHERE d.user_id=$1 AND d.day BETWEEN $2::date AND $3::date ORDER BY d.day`, user, from, to)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.CoachDecision, error) { return scanCoachDecision(row) })
	if out == nil {
		out = []model.CoachDecision{}
	}
	return out, err
}

func rebindCoachPending(ctx context.Context, tx pgx.Tx, user uuid.UUID, grantID int64, named bool) error {
	if named {
		_, err := tx.Exec(ctx, `UPDATE coach_decision_pending SET grant_id=$2 WHERE user_id=$1`, user, grantID)
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM coach_decision_pending WHERE user_id=$1`, user)
	return err
}
