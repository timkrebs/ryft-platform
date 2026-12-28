package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/fake"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/eventbus"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// Direct connections on ingest (D257, design 7): the hook a provider pushes to, the inbox it fills, the consumer of
// the events that announce its rows, and the tick's upkeep. Ingest holds the push half of each provider only
// (connect.PushRegistry): no token is reachable from here, and processing a push needs none.

// connectStore is what the hook, the consumer and the tick need of the store (*store.Store; a fake in tests).
type connectStore interface {
	ConnectPreviewAccount(context.Context, uuid.UUID) (bool, error)
	StoreInbox(ctx context.Context, provider, minPolicy string, gate model.ConnectGate, items []store.HookItem, emit func(pgx.Tx, model.InboxReceivedEvent) error) ([]store.HookOutcome, error)
	InboxRow(ctx context.Context, id int64) (store.InboxItem, error)
	PendingDirect(ctx context.Context, user uuid.UUID, provider string, except int64, limit int) ([]store.InboxItem, error)
	BumpInboxAttempt(ctx context.Context, id int64, revision int) (int, error)
	FinishInbox(ctx context.Context, id int64, revision int, state, code string) error
	GetUser(ctx context.Context, id uuid.UUID) (model.User, *time.Location, error)
	HoldDirect(ctx context.Context, r store.DirectRecord) (store.DirectOutcome, error)
	ApplyDirect(ctx context.Context, r store.DirectRecord) (store.DirectResult, error)
	HeldDirect(ctx context.Context, provider string, kinds []string, after store.InboxItem, limit int) ([]store.InboxItem, error)
	ApplyHeld(ctx context.Context, r store.DirectRecord) (store.DirectResult, error)
	DropHeldStale(ctx context.Context, id int64, revision int) (bool, error)
	ApplyDeregistration(ctx context.Context, inboxID int64, revision int, user uuid.UUID, provider, minPolicy string, gate model.ConnectGate, emit func(tx pgx.Tx, days []string) error) (store.DirectResult, error)
	ApplyPermissions(ctx context.Context, inboxID int64, revision int, user uuid.UUID, provider, minPolicy string, gate model.ConnectGate, permissions []string, missing bool, covers func(string, []string) bool) (store.DirectOutcome, error)
	RepublishInbox(ctx context.Context, limit int, emit func(tx pgx.Tx, ev model.InboxReceivedEvent) error) (int, error)
	ExpireInbox(ctx context.Context, limit int) (int64, error)
	PurgeInbox(ctx context.Context, limit int) (map[string]int64, error)
	InboxAges(ctx context.Context) (store.InboxAges, error)
}

// The hook reads a body nobody has verified yet, up to connect.MaxPushBytes, so it is bounded twice (D260):
// at most maxHookInflight pushes are in flight per instance (ingest.yaml runs containerConcurrency 4: the rest of
// the slots stay for /v1/sync), and the body must arrive within hookReadTimeout.
const (
	maxHookInflight = 2
	hookReadTimeout = 10 * time.Second
	hookRetryAfter  = "5" // seconds, for retries
)

// connectHook is the hook, the consumer and the tick step.
type connectHook struct {
	garmin      config.GarminPush
	routes      map[string]garminRoute
	gate        model.ConnectGate
	clients     *httpx.ClientKeys
	minPolicy   string        // the oldest privacy policy version whose consent the hook and the consumer accept (D259)
	slots       chan struct{} // the hook's in-flight pushes: a push takes a slot or gets Retry-After
	readTimeout time.Duration // the whole body's deadline
	st          connectStore
	reg         *connect.PushRegistry
	log         *slog.Logger
	insert      func(ctx context.Context, tx pgx.Tx, m events.Message) error // the outbox insert in the caller's transaction
	flush       func(ctx context.Context)                                    // the outbox's inline flush
	now         func() time.Time
	// pauses reads the maintenance pauses (D469): while connections or all is paused the hook still stores every
	// push, but the consumer and the tick's republish leave the rows pending. nil pauses nothing (tests).
	pauses controls.Pauses
	// apply is CONNECT_GARMIN_APPLY=on (D468 step 3): Garmin sleep and hrv are applied, not held (garminApplies).
	apply bool
}

// minPolicy is CONNECT_MIN_POLICY_VERSION (config.Connect.MinPolicyVersion); empty is the policy in force.
func newConnectHook(st connectStore, reg *connect.PushRegistry, beta config.Beta, cfg config.Connect, ob *outbox.Outbox, log *slog.Logger) *connectHook {
	minPolicy := cfg.MinPolicyVersion
	if minPolicy == "" {
		minPolicy = beta.PrivacyPolicyVersion
	}
	return &connectHook{st: st, reg: reg, log: log, now: time.Now, minPolicy: minPolicy, apply: cfg.GarminApply,
		gate: model.ConnectGate{Policy: beta.PrivacyPolicyVersion, Preview: cfg.GarminPreview}, garmin: cfg.GarminPush, routes: garminRoutes,
		slots: make(chan struct{}, maxHookInflight), readTimeout: hookReadTimeout,
		insert: func(ctx context.Context, tx pgx.Tx, m events.Message) error {
			return outbox.Insert(ctx, tx, "ingest", m)
		},
		flush: func(ctx context.Context) { ob.Flush(ctx) }}
}

// pushRegistry builds only the push halves. Ingest has no OAuth settings.
func pushRegistry(cfg config.Connect) (*connect.PushRegistry, error) {
	var ps []connect.Provider
	for _, name := range cfg.Providers {
		switch name {
		case "garmin":
			ps = append(ps, garmin.New(garmin.Config{SleepRespiration: cfg.GarminSleepRespiration, SleepOxygen: cfg.GarminSleepOxygen}))
		case config.FakeName:
			ps = append(ps, fake.New(cfg.FakePushSecret))
		default:
			return nil, fmt.Errorf("CONNECT_PROVIDERS names %q, which has no adapter in this build", name)
		}
	}
	reg, err := connect.NewRegistry(ps...)
	if err != nil {
		return nil, err
	}
	return reg.PushSide(), nil
}

// itemOutcomes are the closed set of item outcomes the "connect push" line counts.
var itemOutcomes = []string{"stored", "updated", "duplicate", "stale", "unknown_user", "not_shared", "no_consent", "id_collision", "over_cap", "bad_item", "unversioned"}

// push is POST /connect/{provider}/push (design 7.2). It sits outside /v1/: no bearer, no App Attest, no invite
// gate. The provider's verification is all that stands between the internet and an account's data, so nothing is
// parsed before it passes, and nothing is processed inline: the answer follows the commit of the inbox rows and
// their events.
func (c *connectHook) push(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	ps, ok := c.reg.Get(name)
	own, _ := ps.(connect.OwnRoutes)
	if !ok || (own != nil && own.OwnRoutes()) {
		httpx.NotFound(w, r)
		return
	}
	ctx := r.Context()
	// kind is the push's record kind when all its items share one, "mixed" when they differ and "none" for a
	// request refused before its body was parsed (rejected, too_large, bad_body): the log-based counter
	// ryft_connect_pushes and the metric both label by it.
	outcome, kind, counts := "error", "none", map[string]int{}
	defer func() {
		metrics.ConnectPushes.WithLabelValues(name, kind, outcome).Inc()
		attrs := []any{"provider", name, "kind", kind, "outcome", outcome}
		for _, o := range itemOutcomes {
			if n := counts[o]; n > 0 {
				attrs = append(attrs, o, n)
			}
		}
		c.log.InfoContext(ctx, "connect push", attrs...)
	}()
	// Before anything is read: past the cap the push is answered 503 and nothing is read or stored; the provider
	// sends it again. Sync keeps the instance's other slots.
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		outcome = "busy"
		httpx.MarkExpectedUnavailable(r)
		w.Header().Set("Retry-After", hookRetryAfter)
		httpx.WriteError(w, http.StatusServiceUnavailable, "busy, send the push again")
		return
	}
	limit := min(ps.MaxPushBytes(), connect.MaxPushBytes)
	if r.ContentLength > limit {
		outcome = "too_large"
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "body too large")
		return
	}
	// A short deadline for the whole body: an unverified sender that trickles it holds a slot for seconds, not for
	// the request limit. A writer that cannot set one (a test's recorder) just has none.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(c.readTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		outcome = "too_large"
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "body too large")
		return
	case errors.Is(err, os.ErrDeadlineExceeded):
		outcome = "timeout"
		httpx.WriteError(w, http.StatusRequestTimeout, "body too slow")
		return
	case err != nil:
		outcome = "bad_body"
		httpx.WriteError(w, http.StatusBadRequest, "body unreadable")
		return
	}
	switch err := ps.VerifyPush(r.Header, body, c.now()); {
	case err == nil:
		httpx.MarkVerified(r)
	case errors.Is(err, connect.ErrUnverified):
		outcome = "rejected"
		httpx.WriteError(w, http.StatusUnauthorized, "not verified")
		return
	default:
		outcome = "rejected"
		w.Header().Set("Retry-After", "30")
		httpx.WriteError(w, http.StatusServiceUnavailable, "cannot verify now")
		return
	}
	items, err := ps.SplitPush(body)
	if err != nil || len(items) > connect.MaxItems {
		outcome = "bad_body"
		httpx.WriteError(w, http.StatusBadRequest, "bad body")
		return
	}
	kind = pushKind(items)
	named := c.gate.Versions(name, false) != nil
	badDeregistration := false
	var hook []store.HookItem
	for _, it := range items {
		if !named && it.Kind != connect.KindDeregistration {
			continue
		}
		if !boundedItem(it) {
			badDeregistration = badDeregistration || it.Kind == connect.KindDeregistration
			counts["bad_item"]++
			metrics.ConnectPushItems.WithLabelValues(name, labelKind(it.Kind), "bad_item").Inc()
			continue
		}
		// The verified item header identifies the link. Cleanup needs no health payload.
		if it.Kind == connect.KindDeregistration {
			it.Payload = []byte("{}")
		}
		hook = append(hook, store.HookItem{Kind: it.Kind, RecordID: it.RecordID, ProviderUserID: it.ProviderUserID, Version: it.Version, Payload: it.Payload})
	}
	if !named && len(hook) == 0 && !badDeregistration {
		outcome = "rejected"
		httpx.NotFound(w, r)
		return
	}
	outs, err := c.storePush(ctx, name, c.minPolicy, hook)
	if err != nil {
		c.log.ErrorContext(ctx, "connect push not stored", "provider", name, "err", err)
		w.Header().Set("Retry-After", "30")
		httpx.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable, send the push again")
		return
	}
	fresh, retryDeregistration := false, false
	for i, o := range outs {
		counts[string(o)]++
		metrics.ConnectPushItems.WithLabelValues(name, labelKind(hook[i].Kind), string(o)).Inc()
		fresh = fresh || o == store.HookStored || o == store.HookUpdated
		if hook[i].Kind == connect.KindDeregistration {
			switch o {
			case store.HookStored, store.HookUpdated, store.HookDuplicate, store.HookStale, store.HookUnknownUser:
				// Recorded already, or there is no live link to erase.
			case store.HookBadItem:
				badDeregistration = true // a permanent data error
			default:
				retryDeregistration = true
			}
		}
		if o == store.HookCollision {
			// The adapter's record ids are not unique across users: its bug. Provider and kind only.
			c.log.ErrorContext(ctx, "connect record id collision", "provider", name, "kind", hook[i].Kind)
		}
	}
	if fresh {
		c.flush(ctx) // before the answer: nothing runs after it (D219)
	}
	if retryDeregistration {
		w.Header().Set("Retry-After", "30")
		httpx.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable, send the push again")
		return
	}
	if badDeregistration {
		outcome = "bad_body"
		httpx.WriteError(w, http.StatusBadRequest, "bad deregistration item")
		return
	}
	outcome = "accepted"
	w.WriteHeader(http.StatusOK)
}

func (c *connectHook) storePush(ctx context.Context, name, minPolicy string, hook []store.HookItem) ([]store.HookOutcome, error) {
	reqID := ""
	if f := httpx.Info(ctx); f != nil {
		reqID = f.RequestID
	}
	return c.st.StoreInbox(ctx, name, minPolicy, c.gate, hook, func(tx pgx.Tx, ev model.InboxReceivedEvent) error {
		ev.RequestID = reqID
		m, err := events.InboxReceived(ev)
		if err != nil {
			return err
		}
		return c.insert(ctx, tx, m)
	})
}

// pushKind is the one kind all of a push's items share (an unknown kind as "unknown"), or "mixed".
func pushKind(items []connect.PushItem) string {
	kind := "none"
	for i, it := range items {
		k := labelKind(it.Kind)
		if i == 0 {
			kind = k
		} else if k != kind {
			return "mixed"
		}
	}
	return kind
}

// boundedItem says whether an item is one the inbox can hold: a known kind and bounded, well-formed text. NUL
// characters and invalid UTF-8 are refused here because Postgres refuses them, and a row that could never be
// stored would turn the provider's retry into a loop.
func boundedItem(it connect.PushItem) bool {
	text := func(s string, max int) bool {
		return len(s) >= 1 && len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
	}
	return connect.KnownKind(it.Kind) && text(it.RecordID, connect.MaxRecordIDLen) && text(it.ProviderUserID, 128) && it.Version >= 0 &&
		len(it.Payload) > 0 && len(it.Payload) <= connect.MaxItemBytes && utf8.Valid(it.Payload) && !strings.Contains(string(it.Payload), `\u0000`)
}

// labelKind is a metric label: the item's kind when it is known, else "unknown".
func labelKind(kind string) string {
	if connect.KnownKind(kind) {
		return kind
	}
	return "unknown"
}

// The window a direct record must fall in is a sync's (screen).
const (
	futureSlackDirect = futureSlack
	pastWindowDirect  = pastWindow
)

// afterDirectParse is set only by the transaction cutover test.
var afterDirectParse func()

// consume is the handler of inbox.received (design 7.3). Every outcome but a transient error acks the message; a
// transient error (the database) returns it, the row stays pending, and Pub/Sub delivers again. It is idempotent
// (D100): a row no longer pending is acked untouched.
func (c *connectHook) consume(ctx context.Context, ev model.InboxReceivedEvent) error {
	// D469: while connections is paused the row stays pending, untouched (no attempt counted), and the event is acked;
	// the tick's republish brings it back after the resume. A failed read of the pause is a retry: nothing processed.
	if paused, err := controls.Paused(ctx, c.pauses, model.ScopeConnections); paused {
		controls.Skipped("ingest", "connect_inbox", controls.Cause(err))
		if err != nil {
			return c.retry(ctx, ev.Provider, ev.Kind, err)
		}
		return nil
	}
	row, err := c.st.InboxRow(ctx, ev.InboxID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && row.State != "pending") {
		return nil
	}
	if err != nil {
		return c.retry(ctx, ev.Provider, ev.Kind, err)
	}
	if ev.Revision != row.Revision || ev.UserID != row.UserID || ev.Provider != row.Provider || ev.Kind != row.Kind {
		return nil
	}
	if row.Blocked && row.Kind != connect.KindDeregistration {
		// D469: a blocked account's rows are held pending, untouched, until the unblock (then the tick's republish).
		// A deregistration still runs: a block never holds the end of a link.
		controls.Skipped("ingest", "connect_inbox", controls.CauseBlocked)
		return nil
	}
	minPolicy := c.minPolicy
	if row.Provider == heldProvider {
		route := c.routes[row.Kind]
		// Process already queued link notices even if their URL has since been removed.
		if !connect.LinkNotice(row.Provider, row.Kind) && !c.garminEnabled(row.Kind) {
			return c.finish(ctx, row, "dropped", "no_consent")
		}
		minPolicy = max(minPolicy, route.minPolicy)
	}
	n, err := c.st.BumpInboxAttempt(ctx, row.ID, row.Revision)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return c.retry(ctx, row.Provider, row.Kind, err)
	}
	if n >= store.MaxInboxAttempts {
		return c.finish(ctx, row, "failed", "attempts")
	}
	user, loc, err := c.st.GetUser(ctx, row.UserID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return c.finish(ctx, row, "dropped", "no_connection")
	case err != nil:
		return c.retry(ctx, row.Provider, row.Kind, err)
	}
	// Consent, whatever CONSENT_ENFORCE says: health data from a source the user never agreed to is not stored
	// (D257, GDPR Art. 9). Consent to the cutoff version or a later one counts, a withdrawn one never does (D259).
	if !connect.LinkNotice(row.Provider, row.Kind) {
		ok, err := c.consented(ctx, row.Provider, user, minPolicy)
		if err != nil {
			return c.retry(ctx, row.Provider, row.Kind, err)
		}
		if !ok {
			return c.finish(ctx, row, "dropped", "no_consent")
		}
	}
	ps, ok := c.reg.Get(row.Provider)
	if !ok {
		return c.finish(ctx, row, "failed", "provider_off")
	}
	rec, err := ps.ParseRecord(row.Kind, row.Payload)
	if n == 1 && rec.UnknownFields > 0 {
		c.log.InfoContext(ctx, "connect unknown fields", "provider", row.Provider, "kind", labelKind(row.Kind), "count", rec.UnknownFields, "names", rec.UnknownNames)
	}
	if n == 1 && rec.Dropped > 0 {
		// Points and intervals the mapping left out (D468): a count only.
		c.log.InfoContext(ctx, "connect dropped", "provider", row.Provider, "kind", labelKind(row.Kind), "count", rec.Dropped)
	}
	if err != nil {
		// The reason is a code from connect's fixed set, or "other" (D468); the inbox error stays parse.
		c.log.InfoContext(ctx, "connect parse failed", "provider", row.Provider, "kind", labelKind(row.Kind), "reason", connect.ParseReason(err))
		return c.finish(ctx, row, "failed", "parse")
	}
	emit := func(reason string) func(tx pgx.Tx, days []string) error { return c.ingested(ctx, row, reason) }
	switch row.Kind {
	case connect.KindSleep, connect.KindHRV, connect.KindDaily, connect.KindActivity:
		r, code := c.screenRecord(row, rec, loc)
		if code != "" {
			state := "failed"
			if code == "stale" {
				state = "dropped"
			}
			return c.finish(ctx, row, state, code)
		}
		r.Covers = ps.Covers
		if row.Provider == heldProvider {
			r.MinPolicy = minPolicy
			if !c.garminApplies(row.Kind) {
				o, err := c.st.HoldDirect(ctx, r)
				if err != nil {
					return c.retry(ctx, row.Provider, row.Kind, err)
				}
				if o == store.DirectHeld {
					c.logShapes(ctx, rec.Shapes)
				}
				return c.done(ctx, row, o, nil)
			}
			// D468 step 3: one night per real night, whatever the summary id (store.DirectRecord.ReplaceOverlap).
			r.ReplaceOverlap = true
		}
		r.Emit = emit(model.ReasonConnect)
		var alsoShapes map[int64][]connect.SeriesShape
		r.Also, alsoShapes = c.alsoPending(ctx, row, ps, loc, r)
		if afterDirectParse != nil {
			afterDirectParse()
		}
		res, err := c.st.ApplyDirect(ctx, r)
		if err != nil && len(r.Also) > 0 && ctx.Err() == nil {
			// A record among the others may be what failed: this row on its own, so it is not failed with it.
			c.log.WarnContext(ctx, "connect inbox batch failed, applying the row alone", "provider", row.Provider, "kind", row.Kind, "records", len(r.Also))
			r.Also = nil
			res, err = c.st.ApplyDirect(ctx, r)
		}
		if err != nil {
			return c.retry(ctx, row.Provider, row.Kind, err)
		}
		if res.Outcome == store.DirectBlocked {
			// Blocked between the read and the write (D469): the row stays pending, untouched, as above.
			controls.Skipped("ingest", "connect_inbox", controls.CauseBlocked)
			return nil
		}
		if res.Outcome == store.DirectApplied {
			c.logShapes(ctx, rec.Shapes)
		}
		kinds := map[int64]string{}
		for _, x := range r.Also {
			kinds[x.InboxID] = x.Kind
		}
		for _, id := range res.Also {
			metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, labelKind(kinds[id]), "processed").Inc()
			c.logShapes(ctx, alsoShapes[id])
		}
		for _, id := range res.NotShared {
			metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, labelKind(kinds[id]), string(store.DirectNotShared)).Inc()
		}
		for _, id := range res.Stale {
			metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, labelKind(kinds[id]), string(store.DirectStale)).Inc()
		}
		if len(res.Also) > 0 {
			c.log.InfoContext(ctx, "connect inbox batch", "provider", row.Provider, "records", 1+len(res.Also))
		}
		return c.done(ctx, row, res.Outcome, res.Days)
	case connect.KindDeregistration:
		res, err := c.st.ApplyDeregistration(ctx, row.ID, row.Revision, row.UserID, row.Provider, c.minPolicy, c.gate, emit(model.ReasonDisconnect))
		if err != nil {
			return c.retry(ctx, row.Provider, row.Kind, err)
		}
		return c.done(ctx, row, res.Outcome, res.Days)
	case connect.KindPermissions:
		missing := slices.ContainsFunc(ps.Required(), func(p string) bool { return !slices.Contains(rec.Permissions, p) })
		o, err := c.st.ApplyPermissions(ctx, row.ID, row.Revision, row.UserID, row.Provider, c.minPolicy, c.gate, rec.Permissions, missing, ps.Covers)
		if err != nil {
			return c.retry(ctx, row.Provider, row.Kind, err)
		}
		return c.done(ctx, row, o, nil)
	}
	return c.finish(ctx, row, "failed", "parse")
}

// alsoPending are the account's other pending sleep and hrv rows, parsed and screened, to store in the same
// transaction as row's (P2-3): one ingested event for the lot, not one per row in front of the account's next
// sync in scoring's per-user order. A row that does not parse or screen is left to its own delivery (it fails or
// drops there); a failed read of the list is no batch. A Garmin row joins only when it would be applied on its own
// (garminApplies, its route enabled, main's consent cutoff) and is ranked like main (ReplaceOverlap); a Garmin row
// of a kind already in the batch whose span overlaps it is left to its own delivery, so the batch's order never
// decides which copy of a night stays (the copies are ranked one delivery after the other). shapes are the
// records' unread series (D472), logged by the caller for the rows the transaction stored.
func (c *connectHook) alsoPending(ctx context.Context, row store.InboxItem, ps connect.PushSide, loc *time.Location, main store.DirectRecord) (out []store.DirectRecord, shapes map[int64][]connect.SeriesShape) {
	others, err := c.st.PendingDirect(ctx, row.UserID, row.Provider, row.ID, store.MaxBatchRecords-1)
	if err != nil {
		return nil, nil
	}
	// The store adds others only while main's rows and theirs stay within MaxBatchRows. Main itself is not bound by
	// it: one record may hold connect.MaxRows rows plus connect.MaxSeriesRows per overnight series (600 + 2×1440),
	// and a record that large is stored alone. Counting main here keeps others the store would skip out of the list.
	rows := len(main.Sleep) + len(main.Samples)
	for _, o := range others {
		held := o.Provider == heldProvider
		if held && (!c.garminApplies(o.Kind) || !c.garminEnabled(o.Kind) || max(c.minPolicy, c.routes[o.Kind].minPolicy) != main.MinPolicy) {
			continue
		}
		rec, err := ps.ParseRecord(o.Kind, o.Payload)
		if err != nil {
			continue
		}
		r, code := c.screenRecord(o, rec, loc)
		if code != "" || rows+len(r.Sleep)+len(r.Samples) > store.MaxBatchRows {
			continue
		}
		if held && slices.ContainsFunc(append([]store.DirectRecord{main}, out...), func(x store.DirectRecord) bool { return overlaps(x, r) }) {
			continue
		}
		r.MinPolicy, r.ReplaceOverlap = main.MinPolicy, held
		rows += len(r.Sleep) + len(r.Samples)
		out = append(out, r)
		if len(rec.Shapes) > 0 {
			if shapes == nil {
				shapes = map[int64][]connect.SeriesShape{}
			}
			shapes[o.ID] = rec.Shapes
		}
	}
	return out, shapes
}

// logShapes writes D472's shape evidence for the unread series of one row, called once per row revision when a
// transaction holds or stores it (pending → held or processed happens once; a retry or a redelivered event finds
// the row no longer pending). A held row's later drain does not log again: its hold did. Bucketed counts, the
// spacing and the class only, without the request's fields (request id, user, route), so the line names no
// account, record, day or value.
func (c *connectHook) logShapes(ctx context.Context, shapes []connect.SeriesShape) {
	for _, s := range shapes {
		c.log.InfoContext(logx.WithoutFields(ctx), "garmin sleep series shape", "series", s.Series, "points_bucket", s.PointsBucket, "spacing_s", s.SpacingS, "unit_class", s.UnitClass)
	}
}

// overlaps says whether two records of one kind share any instant of their spans (closed, so an instant sample counts).
func overlaps(a, b store.DirectRecord) bool {
	if a.Kind != b.Kind {
		return false
	}
	alo, ahi := recordSpan(a)
	blo, bhi := recordSpan(b)
	return !alo.After(bhi) && !blo.After(ahi)
}

// recordSpan is the first start and the last end of a record's rows.
func recordSpan(r store.DirectRecord) (lo, hi time.Time) {
	widen := func(start, end time.Time) {
		if lo.IsZero() || start.Before(lo) {
			lo = start
		}
		if end.After(hi) {
			hi = end
		}
	}
	for _, s := range r.Sleep {
		widen(s.Start, s.End)
	}
	for _, s := range r.Samples {
		widen(s.Start, s.End)
	}
	return lo, hi
}

// ingested is the Emit of an inbox row's apply: the ingested event (reason) with the final days, keyed
// inbox:<id>:<revision> so a repeat of the same revision is one event (D100).
func (c *connectHook) ingested(ctx context.Context, row store.InboxItem, reason string) func(tx pgx.Tx, days []string) error {
	return func(tx pgx.Tx, days []string) error {
		m, err := events.Ingested(model.IngestedEvent{UserID: row.UserID, Days: days, Reason: reason}, fmt.Sprintf("inbox:%d:%d", row.ID, row.Revision))
		if err != nil {
			return err
		}
		return c.insert(ctx, tx, m)
	}
}

// Check the latest unrevoked grant against the serving policy and preview account.
// The grant must also meet the configured cutoff. YYYY-MM-DD versions sort in date order.
func (c *connectHook) consented(ctx context.Context, provider string, u model.User, minPolicy string) (bool, error) {
	if u.Consent == nil || u.Consent.PolicyVersion < minPolicy {
		return false, nil
	}
	versions, err := store.ConnectVersions(ctx, c.gate, provider, u.ID, c.st.ConnectPreviewAccount)
	return slices.Contains(versions, u.Consent.PolicyVersion), err
}

// screenRecord is a sync's screen for a parsed record: known stages and types, the window, and a bounded span and
// size. It returns the record to store, or a code: "stale" (nothing left inside the window: dropped) or "parse"
// (a record that cannot be one: failed). The rows' origin, vendor and source are the store's to stamp.
func (c *connectHook) screenRecord(row store.InboxItem, rec connect.Records, loc *time.Location) (store.DirectRecord, string) {
	now := c.now()
	r := store.DirectRecord{Gate: c.gate, InboxID: row.ID, Revision: row.Revision, UserID: row.UserID, Provider: row.Provider, Kind: row.Kind, RecordID: row.RecordID, MinPolicy: c.minPolicy, Loc: loc,
		NightState: rec.NightState}
	outside := func(start, end time.Time) bool {
		return start.After(now.Add(futureSlackDirect)) || end.Before(now.Add(-pastWindowDirect))
	}
	// Segments, workouts and other samples share MaxRows; each overnight series the parser read has MaxSeriesRows of
	// its own (D471, D472), as the parser bounds them.
	rows, series := len(rec.Sleep)+len(rec.Workouts), map[string]int{}
	for _, s := range rec.Samples {
		if slices.Contains(rec.Series, s.Type) {
			series[s.Type]++
		} else {
			rows++
		}
	}
	if rows > connect.MaxRows {
		return r, "parse"
	}
	for _, n := range series {
		if n > connect.MaxSeriesRows {
			return r, "parse"
		}
	}
	r.Series = slices.Clone(rec.Series)
	var lo, hi time.Time
	widen := func(start, end time.Time) {
		if lo.IsZero() || start.Before(lo) {
			lo = start
		}
		if end.After(hi) {
			hi = end
		}
	}
	for _, s := range rec.Sleep {
		switch {
		case !model.KnownSleepStages[s.Stage] || !s.End.After(s.Start):
			return r, "parse"
		case outside(s.Start, s.End):
			continue
		}
		widen(s.Start, s.End)
		r.Sleep = append(r.Sleep, s)
	}
	for _, s := range rec.Samples {
		switch {
		// The D304 types are gated on sync (flag and policy version, D307); no connection may store them.
		case !model.KnownSampleTypes[s.Type] || gatedType(s.Type) || s.End.Before(s.Start):
			return r, "parse"
		case outside(s.Start, s.End):
			continue
		}
		widen(s.Start, s.End)
		r.Samples = append(r.Samples, s)
	}
	workouts := 0
	for _, w := range rec.Workouts {
		if w.Activity == "" || !w.End.After(w.Start) {
			return r, "parse"
		}
		if outside(w.Start, w.End) {
			continue
		}
		widen(w.Start, w.End)
		workouts++
	}
	switch {
	case len(r.Sleep)+len(r.Samples)+workouts == 0:
		return r, "stale"
	case hi.Sub(lo) > connect.MaxSpan:
		return r, "parse"
	}
	return r, ""
}

// done records the outcome of an apply and flushes the event after successful processing.
func (c *connectHook) done(ctx context.Context, row store.InboxItem, o store.DirectOutcome, days []string) error {
	switch o {
	case store.DirectApplied:
		if len(days) > 0 {
			c.flush(ctx)
		}
		metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, row.Kind, "processed").Inc()
		c.log.InfoContext(ctx, "connect inbox", "provider", row.Provider, "kind", row.Kind, "outcome", "processed", "days", len(days))
	case store.DirectHeld, store.DirectNoConnection, store.DirectNoConsent, store.DirectNotShared, store.DirectStale:
		metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, row.Kind, string(o)).Inc()
		c.log.InfoContext(ctx, "connect inbox", "provider", row.Provider, "kind", row.Kind, "outcome", string(o))
	}
	return nil // not pending any more: a repeat, nothing to do
}

// finish ends a row without applying it: dropped (its payload goes at once) or failed (kept 7 days), with its code.
func (c *connectHook) finish(ctx context.Context, row store.InboxItem, state, code string) error {
	err := c.st.FinishInbox(ctx, row.ID, row.Revision, state, code)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return c.retry(ctx, row.Provider, row.Kind, err)
	}
	outcome := code
	if state == "failed" {
		outcome = "failed"
	}
	metrics.ConnectInboxProcessed.WithLabelValues(row.Provider, row.Kind, labelOutcome(outcome)).Inc()
	c.log.InfoContext(ctx, "connect inbox", "provider", row.Provider, "kind", row.Kind, "outcome", labelOutcome(outcome), "code", code)
	return nil
}

// labelOutcome keeps ryft_connect_inbox_processed_total's closed outcomes: a dropped row's code is its outcome
// (no_consent, no_connection, not_shared, stale), every failure is "failed".
func labelOutcome(o string) string {
	switch o {
	case "no_consent", "no_connection", "not_shared", "stale", "failed":
		return o
	}
	return "failed"
}

// retry counts a transient failure and returns it, so the push is nacked and delivered again.
func (c *connectHook) retry(ctx context.Context, provider, kind string, err error) error {
	metrics.ConnectInboxProcessed.WithLabelValues(provider, labelKind(kind), "retry").Inc()
	return fmt.Errorf("inbox: %w", err)
}

// ---- the tick ---------------------------------------------------------------------------------------------------

const (
	inboxBatch      = 500 // rows per statement
	republishBatch  = 100
	noticeHourUTC   = 6 // the tick that starts 06:00 to 06:14 UTC writes the day's notice
	noticeMinuteMax = 14
)

// tick is ingest's step "connect inbox" (design 7.4): the pending rows older than an hour get their event again, the
// rows pending for 7 days fail, the retained ones are deleted, and the gauges and the daily notice are set.
func (c *connectHook) tick(ctx context.Context) error {
	var errs []error
	{ // a provider turned off still has rows to keep, so this runs whatever is served
		emit := func(tx pgx.Tx, ev model.InboxReceivedEvent) error {
			m, err := events.InboxReceived(ev)
			if err != nil {
				return err
			}
			return c.insert(ctx, tx, m)
		}
		// D469: no republish and no expiry while connections is paused (or its state cannot be read): the rows wait
		// pending, none is lost to the pause. The purge (no pending row) and the gauges keep running. A blocked
		// account's rows are held by the store's queries themselves.
		if paused, err := controls.Paused(ctx, c.pauses, model.ScopeConnections); paused {
			controls.Skipped("ingest", "connect_republish", controls.Cause(err))
			controls.Skipped("ingest", "connect_expire", controls.Cause(err))
			if err != nil {
				errs = append(errs, fmt.Errorf("republish and expire: the pause state could not be read: %w", err))
			}
		} else {
			if n, err := c.st.RepublishInbox(ctx, republishBatch, emit); err != nil {
				errs = append(errs, fmt.Errorf("republish: %w", err))
			} else if n > 0 {
				c.log.InfoContext(ctx, "connect inbox republished", "rows", n)
			}
			if n, err := c.st.ExpireInbox(ctx, inboxBatch); err != nil {
				errs = append(errs, fmt.Errorf("expire: %w", err))
			} else if n > 0 {
				c.log.InfoContext(ctx, "connect inbox expired", "rows", n)
			}
			if c.apply {
				if err := c.drainHeld(ctx); err != nil {
					errs = append(errs, fmt.Errorf("drain held: %w", err))
				}
			}
		}
		purged, err := c.st.PurgeInbox(ctx, inboxBatch)
		for state, n := range purged {
			if n > 0 {
				metrics.ConnectInboxPurged.WithLabelValues(state).Add(float64(n))
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("purge: %w", err))
		}
	}
	ages, err := c.st.InboxAges(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("ages: %w", err))
	} else {
		metrics.ConnectInboxOldest.WithLabelValues("pending").Set(ages.Pending)
		metrics.ConnectInboxOldest.WithLabelValues("failed").Set(ages.Failed)
		metrics.ConnectInboxOldest.WithLabelValues("held").Set(ages.Held)
		if ages.FailedRows > 0 && dailyNoticeSlot(c.now()) {
			// One of ryft_notices' kinds (Cloud Monitoring policy 6): at most once a day, while rows are failed.
			c.log.WarnContext(ctx, "connect inbox failed", "rows", ages.FailedRows)
		}
		if c.apply && ages.HeldRows > 0 && dailyNoticeSlot(c.now()) {
			// SRE R2: held rows the drain has not applied while the switch is on (kept, refused or busy), once a day,
			// a count only; the "connect held kept/refused/busy" lines say why.
			c.log.WarnContext(ctx, "connect inbox held", "rows", ages.HeldRows)
		}
	}
	return errors.Join(errs...)
}

// A tick applies at most heldBatch held rows, reading at most heldPages pages of heldBatch (so rows that stay held
// at the head of the list cannot stop the ones behind them).
const (
	heldBatch = 25
	heldPages = 4
)

// drainHeld applies up to heldBatch held Garmin sleep and hrv rows (D468 step 3), oldest received first, each through
// the consumer's parse, screen and store (ApplyHeld: the consent, link and permission checks under the apply lock)
// with its own ingested event (inbox:<id>:<revision>). The caller runs it only while CONNECT_GARMIN_APPLY is on and
// connections is not paused, and the pause is read again before each page; a blocked account's rows are not listed,
// and an account blocked since the list leaves its row held (DirectBlocked). Only kinds that apply with their route enabled
// are listed. A row that does not parse or screen stays held, never pending and never failed: the purge removes it
// with the other holds; a row with nothing left inside the window (screen "stale") is dropped stale. A row the
// database refuses (SQLSTATE class 22 or 23) is logged and stays held, the drain goes on. Any other error ends the
// drain; the next tick goes on.
//
// The drain has its own deadline (heldDrainDeadline) and ApplyHeld waits at most a short lock_timeout for the
// account's apply lock (SRE R1): a busy lock or the deadline leaves the row held, logs `connect held busy` with the
// class only and ends the drain without failing the tick; the next tick goes on.
func (c *connectHook) drainHeld(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, heldDrainDeadline)
	defer cancel()
	err := c.drainHeldPages(ctx)
	if class := drainStopped(ctx, err); class != "" {
		c.log.WarnContext(ctx, "connect held busy", "provider", heldProvider, "class", class)
		return nil
	}
	return err
}

// heldDrainDeadline bounds one tick's drain, so it never takes the tick's time from the outbox sweep and the rest.
const heldDrainDeadline = 15 * time.Second

// drainStopped is "lock_timeout" for a lost wait for a lock (store.ErrHeldBusy, SQLSTATE 55P03), "deadline" when
// the drain's deadline passed, else "".
func drainStopped(ctx context.Context, err error) string {
	if err == nil {
		return ""
	}
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, store.ErrHeldBusy), errors.As(err, &pg) && pg.Code == "55P03":
		return "lock_timeout"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "deadline"
	}
	return ""
}

func (c *connectHook) drainHeldPages(ctx context.Context) error {
	ps, ok := c.reg.Get(heldProvider)
	if !ok {
		return nil
	}
	var kinds []string
	for _, kind := range []string{connect.KindHRV, connect.KindSleep} {
		if c.garminApplies(kind) && c.garminEnabled(kind) {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	var after store.InboxItem
	applied := 0
	for page := 0; page < heldPages && applied < heldBatch; page++ {
		// D469: a pause set while the drain runs stops it before the next page (the caller checked before the first).
		if paused, err := controls.Paused(ctx, c.pauses, model.ScopeConnections); paused {
			controls.Skipped("ingest", "connect_held", controls.Cause(err))
			return nil
		}
		rows, err := c.st.HeldDirect(ctx, heldProvider, kinds, after, heldBatch)
		if err != nil {
			return err
		}
		for _, row := range rows {
			after = row
			if applied >= heldBatch {
				break
			}
			if !slices.Contains(kinds, row.Kind) {
				continue
			}
			_, loc, err := c.st.GetUser(ctx, row.UserID)
			if errors.Is(err, store.ErrNotFound) {
				continue // a deleted account takes its inbox with it
			}
			if err != nil {
				return err
			}
			rec, err := ps.ParseRecord(row.Kind, row.Payload)
			if err != nil {
				c.keepHeld(ctx, row, "parse")
				continue
			}
			r, code := c.screenRecord(row, rec, loc)
			if code == string(store.DirectStale) {
				// Nothing left inside the window: dropped stale, as the consumer drops a pending one.
				if moved, err := c.st.DropHeldStale(ctx, row.ID, row.Revision); err != nil {
					return err
				} else if moved {
					_ = c.done(ctx, row, store.DirectStale, nil)
				}
				continue
			}
			if code != "" {
				c.keepHeld(ctx, row, code)
				continue
			}
			r.Covers, r.ReplaceOverlap = ps.Covers, true
			r.MinPolicy = max(c.minPolicy, c.routes[row.Kind].minPolicy)
			r.Emit = c.ingested(ctx, row, model.ReasonConnect)
			res, err := c.st.ApplyHeld(ctx, r)
			if class := refusedClass(err); class != "" {
				// The database refuses this row's data (22 data exception, 23 integrity): it stays held for the purge,
				// the rows behind it still apply.
				c.log.WarnContext(ctx, "connect held refused", "provider", row.Provider, "kind", labelKind(row.Kind), "class", class)
				continue
			}
			if err != nil {
				return err
			}
			if res.Outcome == store.DirectBlocked {
				// Blocked between the list and the apply (D469): the row stays held, untouched.
				controls.Skipped("ingest", "connect_held", controls.CauseBlocked)
				continue
			}
			applied++
			_ = c.done(ctx, row, res.Outcome, res.Days)
		}
		if len(rows) < heldBatch {
			break
		}
	}
	return nil
}

// refusedClass is the SQLSTATE class ("22" or "23") when err is the database refusing one row's data, else "".
func refusedClass(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && len(pg.Code) == 5 && (pg.Code[:2] == "22" || pg.Code[:2] == "23") {
		return pg.Code[:2]
	}
	return ""
}

// keepHeld logs a held row the drain left held: provider, kind and why (parse, or a screen code), nothing else. No
// metric: the row is listed again next tick, and ryft_connect_inbox_processed_total counts each row once.
func (c *connectHook) keepHeld(ctx context.Context, row store.InboxItem, outcome string) {
	c.log.InfoContext(ctx, "connect held kept", "provider", row.Provider, "kind", labelKind(row.Kind), "outcome", outcome)
}

// dailyNoticeSlot is true for the tick that starts 06:00 to 06:14 UTC: the one tick of the day that writes the
// connection notices, so policy 6 notifies once a day, not every 15 minutes.
func dailyNoticeSlot(t time.Time) bool {
	t = t.UTC()
	return t.Hour() == noticeHourUTC && t.Minute() <= noticeMinuteMax
}

// register mounts the hook and the consumer's push route on mux.
func (c *connectHook) register(mux *http.ServeMux, tr *eventbus.Transport) error {
	mux.HandleFunc("POST /connect/{provider}/push", c.push)
	if ps, ok := c.reg.Get("garmin"); ok && c.garmin.Segment != "" {
		for kind, route := range c.routes {
			if c.garminEnabled(kind) {
				mux.HandleFunc("/connect/garmin/{segment}/"+route.summary, c.garminReceiver(ps, kind))
			}
		}
	}
	if tr == nil {
		return nil
	}
	p, err := tr.Push(events.ConsumerIngest, events.IngestHandler(c.consume), nil)
	if err != nil {
		return err
	}
	p.Register(mux)
	return nil
}
