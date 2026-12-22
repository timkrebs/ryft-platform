package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/appstoreapi"
	"github.com/timkrebs/ryft/internal/eventbus"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
)

// tickBudget is the api's POST /internal/tick, all steps together (D219).
const tickBudget = 45 * time.Second

// tickSteps are the api's work between requests, run by the 15-minute tick on whichever
// instance it reaches, as Cloud Run gives no CPU outside a request (D219). Each was a
// timer goroutine of every pod before; all are idempotent, so one instance per tick is
// enough.
type tickSteps struct {
	waitlist           *waitlist
	ping               func(context.Context) error // db.Ping: ryft_db_up, ryft_db_ping_failures_total
	sweep              func(context.Context) error // the outbox's Sweep: what the inline flushes left, and the gauges
	reconcile          func(context.Context)       // accounts.reconcile: it logs its own errors
	settings           func(context.Context)       // confirmGuard.Refresh: it logs and counts its own errors
	purge              func(context.Context) error // purgeInviteEmails
	attest             func(context.Context) error // purgeAppAttest
	coaching           func(context.Context) error
	wearables          func(context.Context) error
	ageSweep           func(context.Context) error // D336: erase weeks outside their grant or age gate
	recognitionCleanup func(context.Context) error
	recognitionSpend   func(context.Context) error
	hydrationCleanup   func(context.Context) error
	healthErasure      func(context.Context) error // D442: erasure of health data after a withdrawal, the retry of what failed inline
	n2r                func(context.Context) error // bounded morning nutrition calibration (D268)
	plus               []eventbus.Tick
	connect            []eventbus.Tick // connectAPI.ticks (D257): purge, gauges (the daily notices), refresh, deregister; each under its own deadline (database steps 8 s, provider steps 25 s), the database ones first
}

// ticks are the steps in order, under the names the tick logs.
func (s tickSteps) ticks() []eventbus.Tick {
	steps := []eventbus.Tick{
		{Name: "db ping", Run: s.ping},
		{Name: "outbox sweep", Run: s.sweep},
		{Name: "account reconcile", Run: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, reconcileBudget)
			defer cancel()
			s.reconcile(ctx)
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("the reconcile ran out of its %s, the next tick goes on: %w", reconcileBudget, err)
			}
			return nil
		}},
		{Name: "invite settings", Run: func(ctx context.Context) error { s.settings(ctx); return nil }},
		{Name: "invite email purge", Run: s.purge},
		{Name: "app attest purge", Run: s.attest},
	}
	// D442: right after the database steps and before every optional, provider and Plus step, so the slow provider
	// calls at the end of the tick cannot starve a pending erasure. It takes at most tickErasureBudget (25 s, like a
	// provider step) and five accounts, and nothing when none waits (two cheap queries), so it does not starve the
	// steps behind it either.
	if s.healthErasure != nil {
		steps = append(steps, eventbus.Tick{Name: "health data erasure", Run: func(ctx context.Context) error {
			sctx, cancel := context.WithTimeout(ctx, tickErasureBudget)
			defer cancel()
			return s.healthErasure(sctx)
		}})
	}
	if s.waitlist != nil {
		steps = append(steps, eventbus.Tick{Name: "waitlist purge", Run: s.waitlist.purge})
	}
	if s.recognitionCleanup != nil {
		steps = append(steps, eventbus.Tick{Name: "meal recognition cleanup", Run: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, dbStepBudget)
			defer cancel()
			if err := s.recognitionCleanup(ctx); err != nil {
				return errors.New("clean up meal photo recognition")
			}
			return nil
		}})
	}
	if s.recognitionSpend != nil {
		steps = append(steps, eventbus.Tick{Name: "meal photo spend", Run: s.recognitionSpend})
	}
	// D396: retention runs independently of the rollout, in its own database budget.
	if s.hydrationCleanup != nil {
		steps = append(steps, eventbus.Tick{Name: "hydration retention", Run: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, dbStepBudget)
			defer cancel()
			if err := s.hydrationCleanup(ctx); err != nil {
				return errors.New("prune hydration tombstones")
			}
			return nil
		}})
	}
	if s.ageSweep != nil {
		// Its own deadline inside the tick's 45 s, like the connect database steps (dbStepBudget): a sweep that runs
		// out ends itself and leaves the rest of the tick; the accounts it did not reach are the next tick's.
		steps = append(steps, eventbus.Tick{Name: "ryft age sweep", Run: func(ctx context.Context) error {
			sctx, cancel := context.WithTimeout(ctx, dbStepBudget)
			defer cancel()
			return s.ageSweep(sctx)
		}})
	}
	if s.wearables != nil {
		steps = append(steps, eventbus.Tick{Name: "wearable inbox", Run: s.wearables})
	}
	if s.n2r != nil {
		steps = append(steps, eventbus.Tick{Name: "nutrition calibration", Run: s.n2r})
	}
	if s.coaching != nil {
		steps = append(steps, eventbus.Tick{Name: "coaching evaluation", Run: s.coaching})
	}
	// Plus last: its reconcile waits on Apple, so it must never take the connect steps' time (the daily notices
	// in the 06:00 tick); it has its own deadline too (B2 review CR2).
	steps = append(steps, s.connect...)
	steps = append(steps, s.plus...)
	// Mail only uses the remaining budget after the app's scheduled work.
	if s.waitlist != nil && s.waitlist.flight != "" {
		steps = append(steps, eventbus.Tick{Name: "waitlist launch", Run: s.waitlist.launch})
	}
	return steps
}

// plusReconcileBatch is how many purchases one tick asks Apple about: 96 ticks a day check up to 1,920 purchases
// daily, and at Apple's 4 s timeout a batch fits providerStepBudget only when Apple answers; the step's deadline
// ends it otherwise, and the rest wait for the next tick.
const plusReconcileBatch = 20

func (h *handler) plusTicks() []eventbus.Tick {
	steps := []eventbus.Tick{{Name: "plus purge", Run: func(ctx context.Context) error {
		if err := h.st.PurgePlus(ctx, h.plusNow()); err != nil {
			return errors.New("purge Plus records")
		}
		return nil
	}}}
	if h.plusApple == nil || !h.plusApple.Configured() {
		h.log.Info("Plus reconcile skipped", "reason", "app_store_key_unconfigured")
		return steps
	}
	return append(steps, eventbus.Tick{Name: "plus reconcile", Run: func(ctx context.Context) error {
		sctx, cancel := context.WithTimeout(ctx, providerStepBudget)
		defer cancel()
		err := h.reconcilePlus(sctx)
		if sctx.Err() != nil && ctx.Err() == nil {
			return nil // the step's own deadline (it may have cut a database call too): the rest waits for the next tick
		}
		return err
	}})
}

// reconcilePlus runs every tick: the pending support links, then a batch of bound purchases not asked about for
// 20 hours (PlusReconcileItems), so each is checked about once a day (D365's daily reconcile, D378).
func (h *handler) reconcilePlus(ctx context.Context) error {
	now := h.plusNow()
	links, err := h.st.PlusPendingLinks(ctx)
	if err != nil {
		return errors.New("read pending Plus links")
	}
	for _, link := range links {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := h.reconcilePlusLink(ctx, link, now); err != nil {
			return err
		}
	}
	items, err := h.st.PlusReconcileItems(ctx, now, plusReconcileBatch)
	if err != nil {
		return errors.New("read Plus subscriptions")
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		environment := "Production"
		if item.Environment == "sandbox" {
			environment = "Sandbox"
		}
		status, err := h.plusApple.Status(ctx, environment, item.ID)
		if ctx.Err() != nil {
			return ctx.Err() // the step's deadline cut the call: this purchase stays at the head for the next tick
		}
		if errors.Is(err, appstoreapi.ErrNotFound) {
			// Apple definitely knows no such subscription (a sandbox reset): that is its answer, so the purchase
			// leaves the reconcile once its period has ended instead of being asked every day (B2 review CR12).
			metrics.PlusTransactions.WithLabelValues("reconcile_not_found").Inc()
			if err = h.st.MarkPlusNotFound(ctx, item.ID, now); err != nil {
				return errors.New("mark Plus subscription not found")
			}
			continue
		}
		if err != nil {
			// Apple did not answer for it: marked, so it does not hold the head of the queue; asked again tomorrow.
			metrics.PlusTransactions.WithLabelValues("reconcile_unavailable").Inc()
			if err = h.st.MarkPlusReconciled(ctx, item.ID, now); err != nil {
				return errors.New("mark Plus subscription reconciled")
			}
			continue
		}
		if _, err = h.recordPlusStatus(ctx, status, now); err != nil {
			return errors.New("record Plus subscription status")
		}
		if status.Transaction.Ownership == "PURCHASED" {
			if _, err = h.st.BindPlus(ctx, status.Transaction); err != nil {
				return errors.New("bind reconciled Plus subscription")
			}
		}
		// Marked only once Apple's answer is stored: a failed write leaves it first in line for the next tick.
		if err = h.st.MarkPlusReconciled(ctx, item.ID, now); err != nil {
			return errors.New("mark Plus subscription reconciled")
		}
	}
	return nil
}

func (h *handler) reconcilePlusLink(ctx context.Context, link store.PlusLink, now time.Time) error {
	state := ""
	anchor := storekit.Transaction{OriginalID: link.ID} // a failed link needs no more
	status, err := h.plusApple.Status(ctx, "Production", link.ID)
	if err == nil {
		if _, err = h.recordPlusStatus(ctx, status, now); err != nil {
			return errors.New("record pending Plus link status")
		}
		token, err := h.st.PlusToken(ctx, link.User)
		if err != nil {
			return errors.New("read Plus link token")
		}
		if appleToken, err := uuid.Parse(status.Transaction.Token); err == nil && token == appleToken {
			state, anchor = "done", status.Transaction // the finish applies D365 rule 1 relative to Apple's current transaction
		}
	}
	if state == "" && !link.Created.AddDate(0, 0, 7).After(now) {
		state = "failed"
	}
	if state == "" {
		return nil
	}
	user := link.User
	audit := store.AuditEntry{Action: "plus reconcile link", KeyFingerprint: "system:plus", TargetUser: &user, Status: 200}
	if err = h.st.FinishPlusLink(ctx, user, anchor, state == "done", now, &audit); err != nil && !errors.Is(err, store.ErrPlusOwner) {
		return errors.New("finish pending Plus link")
	}
	return nil
}
