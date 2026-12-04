package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// PlusNotifications counts deliveries by a bounded notification type and outcome.
	PlusNotifications = promauto.NewCounterVec(prometheus.CounterOpts{Name: "ryft_plus_notifications_total", Help: "App Store notifications by known type and outcome."}, []string{"type", "outcome"})
	// PlusRejected counts bounded verification and freshness failures.
	PlusRejected = promauto.NewCounterVec(prometheus.CounterOpts{Name: "ryft_plus_rejected_total", Help: "Rejected App Store notifications by verification step."}, []string{"step"})
	// PlusTransactions counts outcomes from requests and status reconciliation.
	PlusTransactions = promauto.NewCounterVec(prometheus.CounterOpts{Name: "ryft_plus_transactions_total", Help: "App transaction submissions by outcome."}, []string{"outcome"})
	// PlusTransitions counts evaluations from newly processed notification rows.
	PlusTransitions = promauto.NewCounterVec(prometheus.CounterOpts{Name: "ryft_plus_transitions_total", Help: "Entitlement changes observed by the notification consumer."}, []string{"transition"})
)
