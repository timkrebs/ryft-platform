package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/timkrebs/ryft/internal/aigateway"
	"github.com/timkrebs/ryft/internal/metrics"
)

func checkMealPhotoSpend(ctx context.Context, read func(context.Context, time.Time) (uint64, error), log *slog.Logger, ceiling int64, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, dbStepBudget)
	defer cancel()
	spend, err := read(ctx, now)
	if err != nil {
		return errors.New("read meal photo monthly spend")
	}
	ratio, high := aigateway.SpendRatio(spend, ceiling)
	metrics.MealPhotoSpendRatio.Set(ratio)
	// D412: the notice only in the day's notice slot, as the connect notices, so policy 6 mails once a day.
	if high && noticeSlot(now) {
		log.WarnContext(ctx, "meal photo spend high", "ratio", ratio, "spend_micro_usd", spend,
			"ceiling_micro_usd", ceiling, "month", now.UTC().Format("2006-01"))
	}
	return nil
}
