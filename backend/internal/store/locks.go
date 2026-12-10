package store

// Advisory locks (transaction-level, pg_advisory_xact_lock) in use. The first key is
// the class, the second a hash of the object. A class is never reused: a new lock takes
// the next number, so two unrelated paths never serialise on one key.
//
//	7419001  migrationLock (internal/db/db.go; one key, all migrators)
//	7419002  lockUser         EnsureUser and DeleteUser, per user; the merge takes it for both accounts
//	                        first (D302: then lockApply for both, each pair in uuid-string order);
//	                        DeleteUser takes lockApply right after it, the same order (D319)
//	7419003  lockSession      saves of one Train session, per user and session
//	7419004  lockEnrollments  a user's plan enrolment changes
//	7419005  lockApply        a user's HealthKit writes and sync apply, workout fold and standalone upsert,
//	                        SetWorkoutDuplicates, ApplySessionPass, ReleaseSessionWorkouts, PutWorkoutRating,
//	                        the consent-bound UpsertDailyScore,
//	                        native connection changes, inbox writes, consent changes, and a
//	                        PATCH /v1/me with sex or weight_kg (D306), the status switch (D332), a check-in
//	                        delete, before lockCheckin as PutCheckin's lockGrant (D351); the
//	                        n2r-recompute (RecomputeN2RNights, one account's whole rebuild); the
//	                        coach's writers, which re-read the grant and the flag under it: EnqueueCoachDue,
//	                        WriteCoachDecision and WriteCoachOutcome (finishCoachPending), and notify's
//	                        ClaimGuardrail (D361); and the account merge, for both accounts, after lockUser (D302)
//	7419006  relayLock        the outbox relay, per publisher (internal/events/outbox; every
//	                        drain of a Flush or a Sweep, so one publisher's rows go out in
//	                        id order across instances, D101, D219)
//	7419007  lockAttest       a user's App Attest writes (CreateAttestChallenge, PutAttestKey),
//	                        so the caps of 5 challenges and 10 keys hold across api instances
//	7419009  lockConnectCap  a provider's user cap and its confirm swap (D257), per provider.
//	                        7419008 belongs to open PR push/activity-scored.
//	7419010  lockCheckin     a user's check-in writes and their rescoring of the later ones (D292), per user
//	7419011  consent.grants  the consent.grants switch (D432), one key. Both consent grants (grantConsent and
//	                        GrantMealPhotoAIConsent) take it shared, after lockApply and before they read the flag;
//	                        PutFlag and DeleteFlag of that key take it exclusive before the write, so a successful
//	                        pause means every grant admitted before it has committed. It also orders the first
//	                        creation of the row, where there is no row to lock. Order: lockApply, then this lock; no
//	                        path holds it and then takes lockApply (the writers take no account lock).
const (
	lockUser        = `SELECT pg_advisory_xact_lock(7419002, hashtext($1::text))`
	lockSession     = `SELECT pg_advisory_xact_lock(7419003, hashtext($1::text || ':' || $2::text))`
	lockEnrollments = `SELECT pg_advisory_xact_lock(7419004, hashtext($1::text))`
	lockApply       = `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`
	lockAttest      = `SELECT pg_advisory_xact_lock(7419007, hashtext($1::text))`
	lockConnectCap  = `SELECT pg_advisory_xact_lock(7419009, hashtext($1::text))`
	lockCheckin     = `SELECT pg_advisory_xact_lock(7419010, hashtext($1::text))`

	lockConsentGrantsShared    = `SELECT pg_advisory_xact_lock_shared(7419011, hashtext($1::text))`
	lockConsentGrantsExclusive = `SELECT pg_advisory_xact_lock(7419011, hashtext($1::text))`
)
