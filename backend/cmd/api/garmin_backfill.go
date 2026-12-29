package main

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/controls"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// POST /v1/admin/users/{id}/garmin/backfill (key-only): the owner asks Garmin to send one kind's older nights of one
// account again (docs/API.md → Admin routes → Garmin re-delivery; docs/OPERATIONS.md → Garmin). The call runs here
// because only the api opens the tokens, and it never refreshes one: the refresh step owns rotation (D451), and an
// expired token is refused. One provider call per request at most, no retry; the deliveries come later by the normal
// push and D468's ranking. Nothing of the provider's (URL, host, status line, body) and no token is ever logged or
// answered; this path never changes a connection.

// backfiller is what the route needs of the provider (garmin.Provider).
type backfiller interface {
	Covers(kind string, permissions []string) bool
	BackfillConfigured(kind string) bool
	Backfill(ctx context.Context, kind string, start, end time.Time, access string) (garmin.BackfillAnswer, error)
}

// warnBackfillConfig logs one warning per unusable backfill variable (config.GarminBackfill.Problems): its name and
// reason class, never its value. The api starts; the route answers not_configured.
func warnBackfillConfig(log *slog.Logger, b config.GarminBackfill) {
	for _, p := range b.Problems {
		log.Warn("garmin backfill disabled", "variable", p.Key, "reason", p.Reason)
	}
}

// backfillCallBudget bounds the one call (the provider client's own timeout is 10 s at most).
const backfillCallBudget = 10 * time.Second

// garminBackfill is the handler: the account, the body, then connectAPI.backfill, an answer of 200 for every evaluated
// request. A request writes its claim row before the call; the answer's audit row (written after the answer, same
// request id) carries the kind, the days and the final state: the route reads both back for the spacing and the
// repeat guard.
func (a admin) garminBackfill(w http.ResponseWriter, r *http.Request) {
	id, ok := a.resolve(w, r, "id")
	if !ok {
		return
	}
	a.backfillFor(w, r, id)
}

// backfillFor is the route for a resolved account.
func (a admin) backfillFor(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	auditTarget(r, id)
	auditDetail(r, "op", store.BackfillOp)
	var body model.GarminBackfillPost
	if err := httpx.ReadJSON(w, r, &body, 4<<10); err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteDecodeError(w, err)
		return
	}
	if !validDay(body.From) || !validDay(body.To) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, "from and to must be days (YYYY-MM-DD)")
		return
	}
	kind := body.Type
	if kind != connect.KindSleep && kind != connect.KindHRV {
		kind = "other"
	}
	var (
		ans   model.GarminBackfillAnswer
		class string
		err   error
	)
	if a.h.conn == nil {
		ans, class = model.GarminBackfillAnswer{Type: body.Type, From: body.From, To: body.To, DryRun: dryRun(body), Repeat: body.Repeat,
			State: model.BackfillNotServed}, "none"
		f := false
		ans.Checks.Served = &f
	} else if ans, class, err = a.h.conn.backfill(r.Context(), id, body, auditInTx(r, 0)); err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	auditType := body.Type // the audit keeps a type only from the closed set
	if kind == "other" {
		auditType = ""
	}
	for k, v := range map[string]any{"type": auditType, "from": body.From, "to": body.To, "state": ans.State, "dry_run": ans.DryRun, "repeat": body.Repeat} {
		auditDetail(r, k, v)
	}
	metrics.ConnectBackfillRequests.WithLabelValues(kind, ans.State).Inc()
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	a.info(r, "garmin backfill", "target_user", id.String()[:8], "type", kind, "dry_run", ans.DryRun, "state", ans.State, "status_class", class)
	httpx.WriteJSON(w, http.StatusOK, ans)
}

func validDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil && len(s) == len(time.DateOnly)
}

// dryRun is the body's dry_run, true when absent.
func dryRun(b model.GarminBackfillPost) bool { return b.DryRun == nil || *b.DryRun }

// backfill runs the checks in docs/API.md's order and, unless it is a dry run, makes the one call. It answers the
// first failing check's state; an error is a database failure (500), never a refusal. class is the provider's status
// class for the log ("2xx", "4xx", "5xx", "none"). claim is the request's audit row as the admin chain has it (actor,
// action, target, request id); a request writes it, with state "requested", before the call.
func (c *connectAPI) backfill(ctx context.Context, user uuid.UUID, in model.GarminBackfillPost, claim store.AuditEntry) (model.GarminBackfillAnswer, string, error) {
	const provider = "garmin"
	ans := model.GarminBackfillAnswer{Type: in.Type, From: in.From, To: in.To, DryRun: dryRun(in), Repeat: in.Repeat}
	yes, no := true, false
	done := func(check **bool, state string) (model.GarminBackfillAnswer, string, error) {
		*check, ans.State = &no, state
		return ans, "none", nil
	}
	// 1. Served, the flag on for the account, the preview account (served).
	prov, ok, err := c.served(ctx, provider, user)
	if err != nil {
		return ans, "", err
	}
	bf, isBackfiller := prov.(backfiller)
	if !ok || !isBackfiller {
		return done(&ans.Checks.Served, model.BackfillNotServed)
	}
	ans.Checks.Served = &yes
	// 2. Only while the provider's user cap is exactly 1 (the pilot).
	if c.cfg.Caps[provider] != 1 {
		return done(&ans.Checks.CapOne, model.BackfillCapNotOne)
	}
	ans.Checks.CapOne = &yes
	// 3. The type, its pinned request and all three limits.
	b := c.cfg.GarminBackfill
	if b.Limits {
		ans.Limits = &model.GarminBackfillLimits{MaxDays: b.MaxDays, MaxAgeDays: b.MaxAgeDays, SpacingSeconds: int(b.Spacing / time.Second)}
	}
	if (in.Type != connect.KindSleep && in.Type != connect.KindHRV) || !bf.BackfillConfigured(in.Type) || !b.Limits {
		return done(&ans.Checks.Configured, model.BackfillNotConfigured)
	}
	ans.Checks.Configured = &yes
	// 4. The range, in the account's zone: from ≤ to ≤ yesterday, at most max_days, from no earlier than max_age_days
	// ago and than the day the link was made (history "none": only data from the connection on).
	u, loc, err := c.st.GetUser(ctx, user)
	if err != nil {
		return ans, "", err
	}
	if loc == nil {
		loc = time.UTC
	}
	link, err := c.st.BackfillLink(ctx, user, provider, c.connectGate())
	if errors.Is(err, store.ErrNotFound) {
		link, err = store.BackfillLink{}, nil
	}
	if err != nil {
		return ans, "", err
	}
	from, _ := time.ParseInLocation(time.DateOnly, in.From, loc)
	to, _ := time.ParseInLocation(time.DateOnly, in.To, loc)
	start, end := from, time.Date(to.Year(), to.Month(), to.Day()+1, 0, 0, 0, 0, loc)
	today := startOfDay(c.now().In(loc))
	switch {
	case from.After(to) || !to.Before(today):
		return done(&ans.Checks.Range, model.BackfillRangeInvalid)
	case calendarDays(from, to) > b.MaxDays:
		return done(&ans.Checks.Range, model.BackfillRangeTooLong)
	case from.Before(time.Date(today.Year(), today.Month(), today.Day()-b.MaxAgeDays, 0, 0, 0, 0, loc)):
		return done(&ans.Checks.Range, model.BackfillRangeTooOld)
	case link.Status != "" && from.Before(startOfDay(link.ConnectedAt.In(loc))):
		return done(&ans.Checks.Range, model.BackfillBeforeConnection)
	}
	ans.Checks.Range = &yes
	nights, err := c.st.StoredDirectNights(ctx, user, provider, in.Type, start, end)
	if err != nil {
		return ans, "", err
	}
	ans.StoredNights = &nights
	// 5. The account is not blocked (D469).
	if u.Blocked() {
		return done(&ans.Checks.NotBlocked, model.BackfillAccountBlocked)
	}
	ans.Checks.NotBlocked = &yes
	// 6. Connections are not paused (D469), like the refresh step; a pause state that cannot be read is a pause.
	if paused, _ := controls.Paused(ctx, c.pauses, model.ScopeConnections); paused {
		return done(&ans.Checks.NotPaused, model.BackfillPaused)
	}
	ans.Checks.NotPaused = &yes
	// 7. The link is connected and holds a token. needs_reauth is the refresh step's to clear, never this route's.
	switch {
	case link.Status == model.ConnectionNeedsReauth:
		return done(&ans.Checks.Connected, model.BackfillNeedsReauth)
	case link.Status != model.ConnectionConnected || len(link.AccessEnc) == 0:
		return done(&ans.Checks.Connected, model.BackfillNotConnected)
	}
	ans.Checks.Connected = &yes
	ans.Token = &model.GarminBackfillToken{AccessExpiresAt: utcPtr(link.AccessExpires), RefreshDueAt: utcPtr(link.RefreshDue)}
	// 8. The consent in force names the provider (named or preview version).
	if link.ConsentID == 0 {
		return done(&ans.Checks.Consent, model.BackfillNoConsent)
	}
	ans.Checks.Consent = &yes
	// 9. The user shares the type.
	if !bf.Covers(in.Type, link.Permissions) {
		return done(&ans.Checks.Permission, model.BackfillNotShared)
	}
	ans.Checks.Permission = &yes
	// 10. The access token opens and lives past the call. Never refreshed here.
	access, err := c.open(link.AccessEnc, adAccess(provider, user))
	if err != nil || access == "" {
		return done(&ans.Checks.TokenValid, model.BackfillTokenUnreadable)
	}
	if link.AccessExpires == nil || !c.now().Add(backfillCallBudget).Before(*link.AccessExpires) {
		return done(&ans.Checks.TokenValid, model.BackfillTokenExpired)
	}
	ans.Checks.TokenValid = &yes
	// 11. The spacing since the account's last call, and an earlier request of the type that overlaps. A request is
	// decided and claimed (its audit row written) under the account's lock before the call, so two concurrent requests
	// never both call, and a lost answer row leaves the claim counting.
	admit := func(earlier []store.BackfillRequest) bool {
		state, overlapping, wait := backfillHistory(earlier, in, b.Spacing)
		ans.EarlierRequests = &overlapping
		switch state {
		case model.BackfillTooSoon:
			ans.RetryAfterSeconds = wait
			ans.Checks.Spacing, ans.State = &no, state
			return false
		case model.BackfillAlreadyRequested:
			ans.Checks.Spacing, ans.Checks.NotRepeated, ans.State = &yes, &no, state
			return false
		}
		ans.Checks.Spacing, ans.Checks.NotRepeated = &yes, &yes
		return true
	}
	if ans.DryRun {
		earlier, err := c.st.BackfillRequests(ctx, user)
		if err != nil {
			return ans, "", err
		}
		if admit(earlier) {
			ans.State = model.BackfillReady
		}
		return ans, "none", nil
	}
	claim.Details = map[string]any{"op": store.BackfillOp, "type": in.Type, "from": in.From, "to": in.To,
		"state": model.BackfillRequested, "dry_run": false, "repeat": in.Repeat}
	claim.Status = 0 // the claim row: the answer's own row carries the status
	claimed, err := c.st.ClaimBackfill(ctx, user, admit, claim)
	if err != nil {
		return ans, "", err
	}
	if !claimed {
		return ans, "none", nil
	}
	// 12. Right before the call: the consent read in 8 is still the one in force.
	current, err := c.st.RefreshConsentCurrent(ctx, user, link.ConsentID, provider, c.connectGate())
	if err != nil {
		return ans, "", err
	}
	if !current {
		return done(&ans.Checks.Consent, model.BackfillNoConsent)
	}
	// The call, past the owner's hang-up (an answer cut then is unknown to us, not to the provider).
	pctx, cancel := httpx.Detach(ctx, backfillCallBudget)
	defer cancel()
	res, err := bf.Backfill(pctx, in.Type, start, end, access)
	ans.State, ans.RetryAfterSeconds = backfillState(res, err), res.RetryAfter
	return ans, statusClass(res, err), nil
}

// backfillHistory folds the account's earlier rows (newest first) into requests, a claim and its answer by request
// id (the answer's state wins; a claim with no answer stays "requested"), and says whether in is too_soon (a request
// that called, may have called or is still only claimed, inside the spacing; wait is the seconds left) or
// already_requested (an overlapping request of the type in model.BackfillEarlier, without repeat); "" admits it.
// overlapping counts the latter either way.
func backfillHistory(rows []store.BackfillRequest, in model.GarminBackfillPost, spacing time.Duration) (state string, overlapping int, wait *int) {
	type request struct {
		typ, from, to, state string
		age                  time.Duration
	}
	byID := map[string]*request{}
	var all []*request
	for i, r := range rows {
		key := r.RequestID
		if key == "" {
			key = "#" + strconv.Itoa(i) // no id: a request of its own
		}
		q := byID[key]
		if q == nil {
			q = &request{state: r.State, age: r.Age}
			byID[key] = q
			all = append(all, q)
		}
		if q.typ == "" {
			q.typ, q.from, q.to = r.Type, r.From, r.To
		}
		if q.state == model.BackfillRequested && r.State != model.BackfillRequested {
			q.state = r.State
		}
		q.age = min(q.age, r.Age)
	}
	var newest *request
	for _, q := range all {
		called := q.state == model.BackfillRequested || slices.Contains(model.BackfillCalled, q.state)
		if called && (newest == nil || q.age < newest.age) {
			newest = q
		}
		if slices.Contains(model.BackfillEarlier, q.state) && q.typ == in.Type && q.from <= in.To && in.From <= q.to {
			overlapping++
		}
	}
	switch {
	case newest != nil && newest.age < spacing:
		w := int(math.Ceil((spacing - newest.age).Seconds()))
		return model.BackfillTooSoon, overlapping, &w
	case overlapping > 0 && !in.Repeat:
		return model.BackfillAlreadyRequested, overlapping, nil
	}
	return "", overlapping, nil
}

// backfillState maps the provider's answer to a state by its status class only.
func backfillState(res garmin.BackfillAnswer, err error) string {
	switch {
	case errors.Is(err, garmin.ErrBackfillUnknown):
		return model.BackfillUnknownOutcome
	case err != nil:
		return model.BackfillProviderUnavailable
	case res.Status/100 == 2:
		return model.BackfillAccepted
	case res.Status == http.StatusTooManyRequests:
		return model.BackfillProviderRateLimit
	case res.Status == http.StatusConflict:
		return model.BackfillProviderDuplicate
	case res.Status == http.StatusUnauthorized:
		return model.BackfillProviderTokenFail
	case res.Status == http.StatusForbidden:
		return model.BackfillProviderForbidden
	case res.Status >= 500:
		return model.BackfillProviderUnavailable
	}
	return model.BackfillProviderRefused
}

func statusClass(res garmin.BackfillAnswer, err error) string {
	if err != nil || res.Status < 100 || res.Status > 599 {
		return "none"
	}
	return strconv.Itoa(res.Status/100) + "xx"
}

// startOfDay is t's calendar day at 00:00 in t's zone.
func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// calendarDays counts the days from from to to, both included, by date (a DST day is one day).
func calendarDays(from, to time.Time) int {
	a := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a)/(24*time.Hour)) + 1
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
