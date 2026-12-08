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
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// foldRequest is the fold of one sync (D146): the request's workout sources, starts from
// one day before its first workout to one day after its last. nil without workouts.
func foldRequest(ws []model.Workout) *store.FoldScope {
	if len(ws) == 0 {
		return nil
	}
	seen := map[string]bool{}
	sc := store.FoldScope{Sources: []string{}, From: ws[0].Start, To: ws[0].Start}
	for _, w := range ws {
		if !seen[w.Source] {
			seen[w.Source] = true
			sc.Sources = append(sc.Sources, w.Source)
		}
		if w.Start.Before(sc.From) {
			sc.From = w.Start
		}
		if w.Start.After(sc.To) {
			sc.To = w.Start
		}
	}
	sc.From, sc.To = sc.From.Add(-24*time.Hour), sc.To.Add(24*time.Hour)
	return &sc
}

// foldWorkouts is the one-off for copies already stored (D146, D426). It exits
// non-zero when any account fails.
// Cloud Run supplies the job identity in the environment. The job writes events to
// ingest's outbox for the next sweep (D219).
func foldWorkouts(args []string) int {
	log := httpx.Logger("ingest-fold")
	cfg, err := config.Load("ingest")
	if err != nil {
		log.Error("invalid fold job configuration")
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// Startup retries log raw database errors, which can include identifiers.
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2, slog.New(slog.DiscardHandler))
	if err != nil {
		log.Error("fold job could not open the migrated database", "reason", foldErrorReason(err))
		return 1
	}
	defer pool.Close()
	beta, err := config.LoadBeta() // the consent mode, as scoring's rescore reads it
	if err != nil {
		log.Error("invalid fold job consent configuration")
		return 1
	}
	_, cloudRunJob := os.LookupEnv("CLOUD_RUN_JOB")
	return runFold(ctx, store.New(pool), beta.Consent, !cloudRunJob, args, os.Stdout, log)
}

// runFold is foldWorkouts after the connection, so tests can hand in a store.
func runFold(ctx context.Context, st *store.Store, consent config.Mode, showScopedDays bool, args []string, out io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("fold-workouts", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	user := fs.String("user", "", "fold only this user (uuid); default every user")
	dry := fs.Bool("dry-run", false, "list what would be folded; write nothing")
	all := fs.Bool("all", false, "a real run (no -dry-run) over every user; required when -user is not given")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(out)
			fs.Usage()
		} else {
			log.Error("invalid flags; use -help for usage")
		}
		return 2
	}
	if fs.NArg() > 0 { // "fold-workouts dry-run" or "<uuid> -dry-run" would otherwise run for real
		log.Error("unexpected arguments; flags only: -user <uuid>, -dry-run, -all", "n", fs.NArg())
		return 2
	}
	if *user != "" && *all {
		log.Error("-user and -all exclude each other")
		return 2
	}
	if *user == "" && !*dry && !*all {
		log.Error("a real run over every user needs -all; use -user <uuid> for one, or -dry-run to list")
		return 2
	}
	var users []uuid.UUID
	if *user != "" {
		id, err := uuid.Parse(*user)
		if err != nil {
			log.Error("-user must be a uuid")
			return 2
		}
		users = []uuid.UUID{id}
	} else {
		var err error
		if users, err = st.UserIDs(ctx); err != nil {
			log.Error("fold job could not list accounts")
			return 1
		}
	}
	var folded, groups, days, affected, failed, skipped int
	for i, id := range users {
		if ctx.Err() != nil {
			break
		}
		u, _, err := st.GetUser(ctx, id)
		var grant *model.Consent
		if err == nil && consent == config.ModeOn {
			grant = u.Consent
			if grant == nil {
				skipped++
				continue
			}
		}
		var gs []store.FoldGroup
		if err == nil {
			gs, err = st.FoldWorkouts(ctx, id, grant, *dry, func(tx pgx.Tx, days []string) error {
				m, err := events.Ingested(model.IngestedEvent{UserID: id, Days: days, Reason: model.ReasonSync, RequestID: "fold-workouts"}, "")
				if err != nil {
					return err
				}
				return outbox.Insert(ctx, tx, "ingest", m)
			})
		}
		if errors.Is(err, store.ErrHealthKitConsentChanged) {
			skipped++
			continue
		}
		if err != nil {
			log.Error("fold account failed", "n", i+1, "of", len(users), "reason", foldErrorReason(err))
			failed++
			continue
		}
		if len(gs) > 0 {
			affected++
		}
		accountDays := make(map[string]bool)
		for _, g := range gs {
			groups++
			folded += len(g.Folded)
			accountDays[g.Day] = true
			if showScopedDays && *user != "" {
				fmt.Fprintf(out, "day=%s folded=%d\n", g.Day, len(g.Folded))
			}
		}
		days += len(accountDays)
	}
	mode := "folded"
	if *dry {
		mode = "would fold"
	}
	if ctx.Err() != nil {
		log.Error("fold job interrupted")
	}
	fmt.Fprintf(out, "%s %d workouts in %d groups on %d days of %d of %d accounts, %d skipped without consent, %d failed\n", mode, folded, groups, days, affected, len(users), skipped, failed)
	if ctx.Err() != nil || failed > 0 {
		return 1
	}
	return 0
}

// foldErrorReason exposes only a fixed class or SQLSTATE for an error.
func foldErrorReason(err error) string {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, store.ErrHealthKitConsentChanged):
		return "consent"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), pgconn.Timeout(err):
		return "timeout"
	case db.LoginRefused(err):
		return "login_refused"
	case errors.As(err, &pgErr):
		return pgErr.Code
	default:
		return "other"
	}
}
