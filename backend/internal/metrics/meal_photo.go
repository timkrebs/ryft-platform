package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// MealPhotoSpendRatio is this UTC month's settled and reserved cost over the ceiling.
	MealPhotoSpendRatio = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "ryft_meal_photo_spend_ratio", Help: "Meal photo spend plus reservations divided by the current UTC month's ceiling.",
	})
	// MealPhotoCalls counts written provider attempts by outcome.
	MealPhotoCalls = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ryft_meal_photo_calls_total", Help: "Meal photo provider calls by outcome.",
	}, []string{"provider", "outcome"})
	// MealPhotoTokens counts reported provider tokens in each direction.
	MealPhotoTokens = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ryft_meal_photo_tokens_total", Help: "Meal photo provider tokens by direction.",
	}, []string{"provider", "direction"})
	// MealPhotoCost accumulates reported call costs in micro-US dollars.
	MealPhotoCost = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ryft_meal_photo_cost_micro_usd_total", Help: "Meal photo provider cost in micro-US dollars.",
	}, []string{"provider"})
	// MealPhotoLatency measures provider exchange duration.
	MealPhotoLatency = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "ryft_meal_photo_latency_seconds", Help: "Meal photo provider exchange duration.",
		Buckets: []float64{0.25, 0.5, 1, 2, 4, 6, 8, 12, 20, 30},
	}, []string{"provider"})
	// MealPhotoDrafts counts the states of newly stored drafts.
	MealPhotoDrafts = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ryft_meal_photo_drafts_total", Help: "Created meal photo drafts by state.",
	}, []string{"state"})
	// MealPhotoRefusals counts recognition gate refusals.
	MealPhotoRefusals = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ryft_meal_photo_refusals_total", Help: "Meal photo refusals by gate.",
	}, []string{"gate"})
)
