package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/nutrition"
	"github.com/timkrebs/ryft/internal/store"
)

// gapCountBudget bounds the count on a barcode miss: the answer waits for it, and a slow or failed count is dropped.
const gapCountBudget = 500 * time.Millisecond

// catalogGaps counts a valid barcode that matched nothing toward the catalog's gap list (D474, migration 0131): the
// account's sketch slot under the gap key, never the account. The answer of the lookup is the same whether it counts,
// skips or fails, and nothing of it is logged.
type catalogGaps struct {
	key       *nutrition.GapKey
	minPolicy string
	count     func(context.Context, store.CatalogGap) (string, error)
}

// newCatalogGaps is nil, so nothing is counted, unless the key and the first naming policy version are set and the
// text in force is of that version or later. The switch and the account's consent are the database's checks, at the
// moment of each count.
func newCatalogGaps(cfg config.NutritionGaps, policyInForce string, count func(context.Context, store.CatalogGap) (string, error)) (*catalogGaps, error) {
	if !cfg.Configured() || policyInForce < cfg.MinPolicyVersion {
		return nil, nil
	}
	key, err := nutrition.NewGapKey(cfg.Key)
	if err != nil {
		return nil, err
	}
	return &catalogGaps{key: key, minPolicy: cfg.MinPolicyVersion, count: count}, nil
}

// purgeCatalogGaps is the tick's retention step: the months outside the window go, whether the counting is on or
// off. The line says how many rows, nothing else.
func purgeCatalogGaps(ctx context.Context, purge func(context.Context) (int, error), log *slog.Logger) error {
	n, err := purge(ctx)
	if err != nil {
		return errors.New("purge catalog gap months")
	}
	if n > 0 {
		log.Info("catalog gap retention", "rows", n)
	}
	return nil
}

// observe offers the miss of gtin (14-digit normal form) by user. It answers nothing: the caller's response never
// depends on it.
func (g *catalogGaps) observe(ctx context.Context, user uuid.UUID, gtin string) {
	if g == nil {
		return
	}
	if !nutrition.GapCountable(gtin) {
		metrics.NutritionCatalogGaps.WithLabelValues("restricted").Inc()
		return
	}
	register, rank := g.key.Slot(user)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gapCountBudget)
	defer cancel()
	out, err := g.count(ctx, store.CatalogGap{User: user, GTIN: gtin, KeyID: g.key.ID(), Register: register,
		Rank: rank, MinPolicyVersion: g.minPolicy})
	// The error is not logged: a statement's error can carry its arguments. The metric shows it.
	if err != nil || (out != store.CatalogGapCounted && out != store.CatalogGapOff && out != store.CatalogGapNoConsent) {
		out = "error"
	}
	metrics.NutritionCatalogGaps.WithLabelValues(out).Inc()
}
