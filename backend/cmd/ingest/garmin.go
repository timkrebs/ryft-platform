package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// heldProvider's deliveries are held (stored 'held', no score) unless CONNECT_GARMIN_APPLY=on (D468 step 3): then its
// sleep and hrv deliveries are applied like any direct record, ranked against the nights already stored
// (DirectRecord.ReplaceOverlap), and the tick drains the held ones. daily and activity are always held. Off again
// holds new deliveries and stops the drain; what was applied stays.
const heldProvider = "garmin"

// garminApplies says whether a Garmin delivery of kind is applied rather than held: the switch is on and kind is
// sleep or hrv. The route must still be enabled (garminEnabled), which the consumer and the drain check apart.
func (c *connectHook) garminApplies(kind string) bool {
	return c.apply && (kind == connect.KindSleep || kind == connect.KindHRV)
}

// A data route needs an explicit floor named in the policy list. Add one only
// with the privacy text covering that kind. Link maintenance needs no grant.
type garminRoute struct {
	summary, minPolicy string
}

var garminRoutes = map[string]garminRoute{
	connect.KindSleep:          {"sleeps", "2026-12-08"},
	connect.KindHRV:            {"hrv", "2026-12-08"},
	connect.KindDaily:          {"dailies", "2026-12-23"},
	connect.KindActivity:       {"activities", "2026-12-23"},
	connect.KindDeregistration: {summary: "deregistrations"},
	connect.KindPermissions:    {summary: "permissions"},
}

func (route garminRoute) enabled(kind string, gate model.ConnectGate) bool {
	return connect.LinkNotice(heldProvider, kind) || gate.Policy >= route.minPolicy &&
		(slices.Contains(gate.Versions(heldProvider, false), route.minPolicy) || gate.PreviewOn(heldProvider) && gate.PreviewKind(kind))
}

func (c *connectHook) garminEnabled(kind string) bool {
	route := c.routes[kind]
	return c.garmin.Types[route.summary] && route.enabled(kind, c.gate)
}

// Compare fixed-size digests, including a dummy when there is no previous version.
// A short or long path still goes through both comparisons.
func matchedSegment(got, current, previous string) string {
	a, b, c := connect.Hash(got), connect.Hash(current), connect.Hash(previous)
	first := subtle.ConstantTimeCompare(a[:], b[:])
	second := subtle.ConstantTimeCompare(a[:], c[:])
	second &= subtle.ConstantTimeEq(int32(len(previous)), 48)
	if first|second == 0 {
		return ""
	}
	if first == 1 {
		return "current"
	}
	return "previous"
}

// garminReceiver commits the inbox and its outbox events before answering. The tick sweeps
// the outbox. No provider request, mapping, consumer or inline publisher belongs here (D452).
func (c *connectHook) garminReceiver(ps connect.PushSide, kind string) http.HandlerFunc {
	g := c.garmin
	return func(w http.ResponseWriter, r *http.Request) {
		segment := matchedSegment(r.PathValue("segment"), g.Segment, g.Previous)
		outcome, reason := "error", ""
		counts := map[string]int{}
		defer func() {
			metrics.ConnectPushes.WithLabelValues("garmin", kind, outcome).Inc()
			attrs := []any{"provider", "garmin", "kind", kind, "outcome", outcome}
			if segment != "" {
				attrs = append(attrs, "segment", segment)
			}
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
		retry := func(status int) {
			w.Header().Set("Retry-After", hookRetryAfter)
			httpx.WriteError(w, status, "temporarily unavailable")
		}
		switch {
		case r.Method != http.MethodPost:
			reject("method")
			return
		case g.CloudRun && (len(r.Header.Values("X-Forwarded-Proto")) != 1 || r.Header.Get("X-Forwarded-Proto") != "https"):
			reject("scheme")
			return
		case segment == "":
			reject("segment")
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
			retry(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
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
		if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			reject("timeout")
			return
		}
		if err != nil {
			reject("bad_body")
			return
		}
		count := func(o store.HookOutcome) {
			counts[string(o)]++
			metrics.ConnectPushItems.WithLabelValues("garmin", kind, string(o)).Inc()
		}
		items, err := garmin.SplitPush(kind, body)
		if err != nil {
			for range items {
				count(store.HookBadItem)
			}
			reject("bad_body")
			return
		}
		var hook []store.HookItem
		for _, it := range items {
			if it.Kind != kind || !boundedItem(it) {
				count(store.HookBadItem)
				continue
			}
			if it.Version == 0 || it.Unversioned {
				count("unversioned") // Additional signal, independent of the store outcome. A ranked sleep counts too.
			}
			if kind == connect.KindDeregistration {
				it.Payload = []byte("{}")
			}
			hook = append(hook, store.HookItem{Kind: kind, ProviderUserID: it.ProviderUserID, RecordID: it.RecordID, Version: it.Version, Payload: it.Payload, Covers: ps.Covers})
		}
		if len(hook) > 0 {
			outs, err := c.storePush(ctx, heldProvider, max(c.minPolicy, c.routes[kind].minPolicy), hook)
			if err != nil || len(outs) != len(hook) {
				class := "store"
				switch {
				case err == nil:
					class = "outcome_count"
				case errors.Is(err, context.DeadlineExceeded):
					class = "timeout"
				case errors.Is(err, context.Canceled):
					class = "canceled"
				}
				c.log.ErrorContext(ctx, "connect push not stored", "provider", heldProvider, "kind", kind, "error_class", class)
				retry(http.StatusServiceUnavailable)
				return
			}
			for _, o := range outs {
				count(o)
			}
		}
		// Our DELETE triggers a notice too. Acknowledge it after the link has
		// closed, preserving the item outcome without a write or an event.
		closed := kind == connect.KindDeregistration && counts["unknown_user"]+counts["no_consent"]+counts["not_shared"] > 0
		switch {
		case counts["over_cap"]+counts["id_collision"] > 0:
			retry(http.StatusServiceUnavailable)
		case closed || counts["stored"]+counts["updated"]+counts["duplicate"]+counts["stale"] > 0:
			outcome = "accepted"
			w.WriteHeader(http.StatusOK)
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
