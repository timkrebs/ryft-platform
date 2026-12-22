package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// RFT-110 replaces the hold. There is deliberately no runtime switch.
const heldProvider = "garmin"

var garminRoutes = map[string]string{
	"sleeps": connect.KindSleep, "hrv": connect.KindHRV, "dailies": connect.KindDaily,
	"activities": connect.KindActivity, "deregistrations": connect.KindDeregistration, "permissions": connect.KindPermissions,
}

// Compare fixed-size digests, including a dummy when there is no previous version.
// A short or long path still goes through both comparisons.
func matchesSegment(got, current, previous string) bool {
	a, b, c := connect.Hash(got), connect.Hash(current), connect.Hash(previous)
	first := subtle.ConstantTimeCompare(a[:], b[:])
	second := subtle.ConstantTimeCompare(a[:], c[:])
	return first|second&subtle.ConstantTimeEq(int32(len(previous)), 48) == 1
}

// garminReceiver commits the inbox and its outbox events before answering. The tick sweeps
// the outbox. No provider request, mapping, consumer or inline publisher belongs here (D452).
func (c *connectHook) garminReceiver(ps connect.PushSide) http.HandlerFunc {
	g := c.garmin
	return func(w http.ResponseWriter, r *http.Request) {
		kind, known := garminRoutes[r.PathValue("summary")]
		if !known {
			kind = "unknown"
		}
		outcome, reason := "error", ""
		counts := map[string]int{}
		defer func() {
			metrics.ConnectPushes.WithLabelValues("garmin", kind, outcome).Inc()
			attrs := []any{"provider", "garmin", "kind", kind, "outcome", outcome}
			if reason != "" {
				attrs = append(attrs, "reason", reason)
			}
			for _, o := range itemOutcomes {
				if n := counts[o]; n > 0 {
					attrs = append(attrs, o, n)
				}
			}
			c.log.InfoContext(r.Context(), "connect push", attrs...)
		}()
		reject := func(why string) { reason, outcome = why, "rejected"; httpx.NotFound(w, r) }
		retry := func() {
			w.Header().Set("Retry-After", hookRetryAfter)
			httpx.WriteError(w, 503, "temporarily unavailable")
		}
		match := matchesSegment(r.PathValue("segment"), g.Segment, g.Previous)
		switch {
		case r.Method != http.MethodPost:
			reject("method")
			return
		case g.CloudRun && (len(r.Header.Values("X-Forwarded-Proto")) != 1 || r.Header.Get("X-Forwarded-Proto") != "https"):
			reject("scheme")
			return
		case !match:
			reject("segment")
			return
		case !known:
			reject("summary")
			return
		case !c.clients.InRanges(r, g.CIDRs):
			reject("address")
			return
		}
		httpx.MarkVerified(r)
		select {
		case c.slots <- struct{}{}:
			defer func() { <-c.slots }()
		default:
			outcome = "busy"
			httpx.MarkExpectedUnavailable(r)
			retry()
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		limit := min(g.MaxBytes, connect.MaxPushBytes)
		if r.ContentLength > limit {
			reject("too_large")
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(c.readTimeout))
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			reject("too_large")
			return
		}
		if err != nil {
			reject("bad_body")
			return
		}
		items, err := garmin.SplitPush(kind, body)
		if err != nil {
			reject("bad_body")
			return
		}
		count := func(o store.HookOutcome) {
			counts[string(o)]++
			metrics.ConnectPushItems.WithLabelValues("garmin", kind, string(o)).Inc()
		}
		var hook []store.HookItem
		for _, it := range items {
			if it.Kind != kind || !boundedItem(it) {
				count(store.HookBadItem)
				continue
			}
			if !connect.LinkNotice("garmin", kind) && !model.NamesDirectConnections(c.beta.PrivacyPolicyVersion) {
				count(store.HookNoConsent)
				continue
			}
			hook = append(hook, store.HookItem{Kind: kind, ProviderUserID: it.ProviderUserID, RecordID: it.RecordID, Version: it.Version, Payload: it.Payload, Covers: ps.Covers})
		}
		if len(hook) > 0 {
			outs, err := c.storePush(ctx, "garmin", hook)
			if err != nil || len(outs) != len(hook) {
				retry()
				return
			}
			for _, o := range outs {
				count(o)
			}
		}
		switch {
		case counts["stored"]+counts["updated"]+counts["duplicate"]+counts["stale"] > 0:
			outcome = "accepted"
			w.WriteHeader(http.StatusOK)
		case counts["over_cap"]+counts["id_collision"] > 0:
			retry()
		case counts["no_consent"] > 0:
			reject("no_consent")
		case counts["not_shared"] > 0:
			reject("not_shared")
		case counts["unknown_user"] > 0:
			reject("unknown_user")
		default:
			reject("bad_body")
		}
	}
}
