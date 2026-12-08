package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// rescore recomputes the last -days dates of every user with the current
// scoring rules, oldest first so the baselines build up, then exits. The default,
// ryftage.RescoreDays (455), reaches the oldest window of the RYFT Age history; the
// engine takes at most scoring.MaxRangeDays per call, so the range runs in chunks
// (rescoreChunks), after the account's learned sleep base is reconciled (rescoreAccount). It runs
// with scoring's own role and credentials, on GCP as a one-off Cloud Run job
// (docs/OPERATIONS.md → Rescoring, D337), locally through scripts/rescore_all.sh;
// no user tokens, no admin key, no recompute gate.
func rescore(args []string) int {
	fs := flag.NewFlagSet("rescore", flag.ContinueOnError)
	days := fs.Int("days", ryftage.RescoreDays, "dates back from each user's local today, today included (max 455)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	log := httpx.Logger("scoring-rescore")
	if *days < 1 || *days > ryftage.RescoreDays {
		log.Error("days must be 1-455", "days", *days)
		return 2
	}
	ctx, st, engine, done, err := offline(log)
	if err != nil {
		return 1
	}
	defer done()

	users, err := st.UserIDs(ctx)
	if err != nil {
		log.Error("list users", "err", err)
		return 1
	}
	start, failed, skipped := time.Now(), 0, 0
	for i, id := range users {
		user, loc, err := st.GetUser(ctx, id)
		if err != nil {
			log.Warn("load user", "user_id", id, "err", err)
			failed++
			continue
		}
		if !engine.Admits(user) {
			log.Info("user skipped, no consent", "user_id", id, "n", i+1, "of", len(users))
			skipped++
			continue
		}
		chunks := rescoreChunks(time.Now().In(loc), *days)
		rerr := rescoreAccount(ctx, engine, id, chunks)
		if rerr != nil {
			log.Warn("rescore user", "user_id", id, "err", rerr)
			failed++
			continue
		}
		log.Info("user rescored", "user_id", id, "from", chunks[0].from, "chunks", len(chunks), "n", i+1, "of", len(users))
	}
	log.Info("rescore done", "users", len(users), "skipped", skipped, "failed", failed, "model_version", scoring.ModelVersion,
		"took", time.Since(start).Round(time.Second).String())
	if failed > 0 {
		return 1
	}
	return 0
}

// rescoreAccount first reconciles the account's learned sleep base with the current learner (D340), so the range,
// oldest first, is scored with the base it leaves. The first run of a model version scored the learner's window with
// the base in use, so when the base moved (applied, reset), a range shorter than that window (-days below 31) starts
// at the window instead. The reconcile decides once per model version: a rerun of the job, or a retry after an
// interruption, gets the stored outcome back without rescoring the window or learning again, and widens the range
// from it the same way, so it ends on the first run's base and rows.
func rescoreAccount(ctx context.Context, engine *scoring.Engine, id uuid.UUID, chunks []dayRange) error {
	if len(chunks) == 0 {
		return nil
	}
	today := chunks[len(chunks)-1].to
	outcome, err := engine.ReconcileLearnedBase(ctx, id, today)
	if err != nil {
		return fmt.Errorf("sleep base: %w", err)
	}
	if from := scoring.LearnWindowFrom(today); (outcome == scoring.LearnApplied || outcome == scoring.LearnReset) && from < chunks[0].from {
		chunks = slices.Clone(chunks)
		chunks[0].from = from
	}
	return scoreChunks(ctx, engine, id, chunks)
}

// scoreChunks scores each chunk once, oldest first.
func scoreChunks(ctx context.Context, engine *scoring.Engine, id uuid.UUID, chunks []dayRange) error {
	for _, chunk := range chunks {
		if err := engine.ComputeRangeChunk(ctx, id, chunk.from, chunk.to); err != nil {
			return err
		}
	}
	return nil
}

// dayRange is an inclusive range of local dates, YYYY-MM-DD.
type dayRange struct{ from, to string }

// rescoreChunks splits the last days dates up to and including today into consecutive ranges of at most
// scoring.MaxRangeDays dates (the engine's cap, D22), oldest first, with no gap and no overlap.
func rescoreChunks(today time.Time, days int) []dayRange {
	last := ryftage.CivilDate(today)
	var chunks []dayRange
	for from := last.AddDate(0, 0, -(days - 1)); !from.After(last); {
		to := from.AddDate(0, 0, scoring.MaxRangeDays-1)
		if to.After(last) {
			to = last
		}
		chunks = append(chunks, dayRange{from.Format(time.DateOnly), to.Format(time.DateOnly)})
		from = to.AddDate(0, 0, 1)
	}
	return chunks
}

// offline opens the database for a one-off subcommand with scoring's own role. It reads
// the service's settings with config.Load, though a subcommand publishes nothing (its
// engine has no OnScored), so one loader refuses the same mistakes for both (locally
// compose's PUBSUB_EMULATOR_HOST and ALLOW_INSECURE_PUSH). As a Cloud Run job
// (CLOUD_RUN_JOB) it needs no push identity and no GCP_PROJECT: DATABASE_URL, its
// password and the beta policy settings are all it reads.
func offline(log *slog.Logger) (context.Context, *store.Store, *scoring.Engine, func(), error) {
	cfg, err := config.Load("scoring")
	if err != nil {
		log.Error("config", "err", err)
		return nil, nil, nil, nil, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, log)
	if err != nil {
		stop()
		log.Error("db", "err", err)
		return nil, nil, nil, nil, err
	}
	beta, err := config.LoadBeta()
	if err != nil {
		pool.Close()
		stop()
		log.Error("beta config", "err", err)
		return nil, nil, nil, nil, err
	}
	st := store.New(pool)
	engine := scoringEngine(st, log, beta)
	return ctx, st, engine, func() { pool.Close(); stop() }, nil
}

// scoringEngine applies the same serving policy to the worker and offline rescores.
func scoringEngine(st *store.Store, log *slog.Logger, beta config.Beta) *scoring.Engine {
	st.PrivacyPolicyVersion = beta.PrivacyPolicyVersion
	engine := scoring.NewEngine(st, log)
	engine.SetConsentMode(beta.Consent)
	return engine
}

// learnBaselines runs the weekly sleep-baseline estimate for every user now,
// whatever the weekday (after a deploy, or after changing its rules), then
// exits: scoring learn-baselines.
func learnBaselines(args []string) int {
	fs := flag.NewFlagSet("learn-baselines", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	log := httpx.Logger("scoring-learn")
	ctx, st, engine, done, err := offline(log)
	if err != nil {
		return 1
	}
	defer done()
	users, err := st.UserIDs(ctx)
	if err != nil {
		log.Error("list users", "err", err)
		return 1
	}
	outcomes, failed := map[string]int{}, 0
	for _, id := range users {
		user, loc, err := st.GetUser(ctx, id)
		if err != nil {
			log.Warn("load user", "user_id", id, "err", err)
			failed++
			continue
		}
		if !engine.Admits(user) {
			outcomes["no_consent"]++
			continue
		}
		outcome, err := engine.LearnBaseline(ctx, id, time.Now().In(loc).Format("2006-01-02"))
		if err != nil {
			log.Warn("learn sleep baseline", "user_id", id, "err", err)
			failed++
			continue
		}
		outcomes[outcome]++
	}
	log.Info("learn-baselines done", "users", len(users), "applied", outcomes[scoring.LearnApplied],
		"kept", outcomes[scoring.LearnKept], "insufficient", outcomes[scoring.LearnInsufficient], "no_consent", outcomes["no_consent"], "failed", failed)
	if failed > 0 {
		return 1
	}
	return 0
}
