package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
	"github.com/timkrebs/ryft/internal/store"
)

const (
	minRecomputeDays        = 30
	recomputeAccountTimeout = 2 * time.Minute
)

func parseN2RRecomputeDays(args []string, output io.Writer) (int, error) {
	fs := flag.NewFlagSet("n2r-recompute", flag.ContinueOnError)
	fs.SetOutput(output)
	days := fs.Int("days", 60, "days through each account's local today (30-120)")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	if fs.NArg() != 0 {
		return 0, errors.New("n2r-recompute accepts only the -days flag")
	}
	// The rebuild resets every calibration pair of the account, and tuning looks back 29 days before a night: a
	// shorter window would drop pairs it never rewrites (D347).
	if *days < minRecomputeDays || *days > 120 {
		return 0, errors.New("-days must be 30-120")
	}
	return *days, nil
}

// n2rRecompute refreshes historical nights without starting the API server (D347).
func n2rRecompute(args []string) int {
	days, err := parseN2RRecomputeDays(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	log := httpx.Logger("api-n2r-recompute")
	var result rebuildCounts
	defer func() {
		log.Info("n2r recompute done", "accounts", result.accounts, "nights", result.nights, "no_consent", result.noConsent, "failed", result.failed,
			"n2r_version", score.N2RVersion)
	}()
	cfg, err := config.Load("api")
	if err != nil {
		log.Error("n2r recompute config", "err", err)
		return 1
	}
	beta, err := config.LoadBeta()
	if err == nil {
		err = beta.RequirePolicy()
	}
	if err != nil {
		log.Error("n2r recompute beta config", "err", err)
		return 1
	}
	if !model.NamesNutritionPilot(beta.PrivacyPolicyVersion) {
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, log)
	if err != nil {
		log.Error("n2r recompute database", "err", err)
		return 1
	}
	defer pool.Close()
	st := store.New(pool)
	all, err := st.Flags(ctx)
	if err != nil {
		log.Error("n2r recompute could not read Nutrition rollout")
		return 1
	}
	if !nutritionRolloutActive(all) {
		return 0
	}
	users, err := st.UserIDs(ctx)
	if err != nil {
		log.Error("n2r recompute could not list accounts")
		return 1
	}
	now := time.Now()
	result = sweepN2R(ctx, log, users, func(ctx context.Context, user uuid.UUID) (int, bool, bool, error) {
		return st.RecomputeN2RNights(ctx, user, days, now, beta.PrivacyPolicyVersion)
	})
	if result.failed > 0 || ctx.Err() != nil {
		return 1
	}
	return 0
}

type rebuildCounts struct{ accounts, nights, noConsent, failed int }

// sweepN2R rebuilds each account in turn. RecomputeN2RNights checks the account's Nutrition rollout inside its
// own transaction, so an allow-list cleared during the sweep stops the next account's rebuild.
func sweepN2R(ctx context.Context, log *slog.Logger, users []uuid.UUID,
	rebuild func(context.Context, uuid.UUID) (int, bool, bool, error)) (result rebuildCounts) {
	for _, user := range users {
		if ctx.Err() != nil {
			break
		}
		// One account's rebuild holds its profile row (the tick waits on it): bound it so a stuck account cannot hold
		// the lock for the whole job (D347).
		accountCtx, cancel := context.WithTimeout(ctx, recomputeAccountTimeout)
		count, enrolled, eligible, err := rebuild(accountCtx, user)
		cancel()
		result.nights += count
		switch {
		case err != nil:
			// A database error carries no health values (as scoring rescore logs it). The account's rebuild is one
			// transaction: nothing of it was written, and a rerun starts from the same state.
			result.accounts++
			result.failed++
			log.Error("n2r recompute account failed", "user_id", user, "nights", count, "err", err)
		case eligible:
			result.accounts++
			log.Info("n2r recomputed", "user_id", user, "nights", count)
		case enrolled:
			// Enrolled without a consent to the policy in force: nothing is written; run the job again after the
			// account consents (OPERATIONS.md).
			result.noConsent++
			log.Info("n2r recompute skipped, no consent", "user_id", user)
		}
	}
	return result
}
