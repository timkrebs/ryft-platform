package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/apple"
	"github.com/timkrebs/ryft/internal/appstoreapi"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/events"
	"github.com/timkrebs/ryft/internal/events/outbox"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/plus"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
)

const plusFlag = "plus.enabled"
const plusBodyLimit = 64 << 10

type plusApple interface {
	Configured() bool
	Status(context.Context, string, string) (appstoreapi.Status, error)
	Lookup(context.Context, string) ([]storekit.Transaction, error)
	SetToken(context.Context, string, string, string) error
}

func (h *handler) setupPlus(cfg config.Plus) error {
	v, err := storekit.New(cfg.Bundle, append(slices.Clone(cfg.Public.ProductIDs), cfg.Retired...))
	if err != nil {
		return err
	}
	var key *ecdsa.PrivateKey
	if cfg.KeyP8 != "" {
		key, err = apple.ParseKey(cfg.KeyP8)
		if err != nil || key.Curve != elliptic.P256() {
			return errors.New("APPSTORE_KEY_P8 must be a P-256 Apple key")
		}
	}
	cfg.KeyP8, cfg.ErasureKey = "", nil // the handler needs neither: the store holds the erasure key
	h.plusConfig = cfg
	h.plusVerifier = v
	h.plusApple = appstoreapi.New(cfg.IssuerID, cfg.KeyID, cfg.Bundle, key, v)
	return nil
}

func (h *handler) plusNow() time.Time {
	if h.plusClock != nil {
		return h.plusClock().UTC()
	}
	return time.Now().UTC()
}

func (h *handler) plusSettings(all []model.FeatureFlag, id uuid.UUID) plus.Settings {
	return plus.Settings{Sandbox: h.plusConfig.Sandbox, Listed: flags.Listed(all, plusFlag, id)}
}

func (h *handler) plusPublic() model.PlusConfig {
	if h.plusConfig.Public.Features == nil {
		return model.PlusConfig(config.DefaultPlusConfig())
	}
	return model.PlusConfig(h.plusConfig.Public)
}

func (h *handler) plusEntitlement(ctx context.Context, user uuid.UUID, now time.Time) (model.Plus, error) {
	all, err := h.st.Flags(ctx)
	if err != nil {
		return model.Plus{}, err
	}
	return h.plusEntitlementWithFlags(ctx, user, now, all)
}

func (h *handler) plusEntitlementWithFlags(ctx context.Context, user uuid.UUID, now time.Time, all []model.FeatureFlag) (model.Plus, error) {
	p, g, err := h.st.PlusFacts(ctx, user)
	if err != nil {
		return model.Plus{}, err
	}
	return plus.Entitlement(p, g, h.plusSettings(all, user), now), nil
}

func (h *handler) plusRoute(w http.ResponseWriter, r *http.Request) (uuid.UUID, []model.FeatureFlag, bool) {
	id := userOf(r).ID
	if h.plusVerifier == nil {
		httpx.NotFound(w, r)
		return id, nil, false
	}
	all, err := h.st.Flags(r.Context())
	if err != nil {
		plusRetry(w)
		return id, nil, false
	}
	if !flags.Enabled(all, plusFlag, id) {
		httpx.NotFound(w, r)
		return id, nil, false
	}
	return id, all, true
}

func (h *handler) plusToken(w http.ResponseWriter, r *http.Request) {
	user, _, ok := h.plusRoute(w, r)
	if !ok {
		return
	}
	token, err := h.st.PlusToken(r.Context(), user)
	if err != nil {
		plusRetry(w)
		return
	}
	httpx.WriteJSON(w, 200, model.PlusToken{Token: token.String()})
}

func plusRetry(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "purchase state unavailable")
}

// Read the full bounded body before parsing, and keep client-supplied JSON
// keys out of error messages, which are used in operator tooling.
func readPlusJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, plusBodyLimit))
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err != nil || !json.Valid(raw) || dec.Decode(dst) != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid purchase request")
		return false
	}
	return true
}

func plusOtherAccount(w http.ResponseWriter, r *http.Request) {
	httpx.WriteCodedError(w, r, http.StatusConflict, model.CodePlusOtherAccount, "purchase is linked to another account")
}

func (h *handler) writePlus(w http.ResponseWriter, r *http.Request, user uuid.UUID, now time.Time) {
	result, err := h.plusEntitlement(r.Context(), user, now)
	if err != nil {
		plusRetry(w)
		return
	}
	httpx.WriteJSON(w, 200, result)
}

func (h *handler) plusTransactions(w http.ResponseWriter, r *http.Request) {
	user, all, ok := h.plusRoute(w, r)
	if !ok {
		return
	}
	outcome := "invalid"
	defer func() { metrics.PlusTransactions.WithLabelValues(outcome).Inc() }()
	var body struct {
		Transaction string `json:"signed_transaction"`
		Renewal     string `json:"signed_renewal_info"`
	}
	if !readPlusJSON(w, r, &body) {
		return
	}
	if body.Transaction == "" {
		httpx.WriteError(w, http.StatusBadRequest, "signed_transaction is required")
		return
	}
	now := h.plusNow()
	p, err := h.plusVerifier.Transaction(body.Transaction, now)
	var renewal *storekit.Renewal
	if err == nil {
		renewal, err = h.plusVerifier.Renewal(body.Renewal, p, now)
	}
	if plus.TransactionAnswer(err == nil, model.PlusPeriod{}, model.PlusRenewal{}, plus.Settings{}, false, false, now) == plus.Invalid {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "signed purchase did not verify")
		return
	}
	ctx := r.Context()
	outcome = "unavailable"
	state, err := h.st.RecordPlus(ctx, p, renewal, store.PlusEvidence{}, now)
	if err != nil {
		plusRetry(w)
		return
	}
	settings := h.plusSettings(all, user)
	answer := func(s store.PlusState) plus.Answer {
		current := plus.Current(s.Purchase.Periods)
		// The submitted ownership and environment also have to count, even if a
		// different period carries the subscription's latest state.
		if !settings.Counts(model.PlusPeriod{Ownership: p.Ownership, Environment: lowerPlusEnv(p.Environment)}) {
			return plus.NoUnlock
		}
		return plus.TransactionAnswer(true, current, s.Purchase.Renewal, settings, s.Candidate == user, s.Candidate != uuid.Nil, now)
	}
	action := answer(state)
	if action == plus.AskApple {
		if h.plusApple == nil || !h.plusApple.Configured() {
			plusRetry(w)
			return
		}
		current, err := h.plusApple.Status(ctx, p.Environment, p.OriginalID)
		if errors.Is(err, appstoreapi.ErrNotFound) {
			// Apple knows no such subscription: nothing unlocks or binds, the facts stay unconfirmed (D365 step 4).
			outcome = "not_found"
			httpx.WriteCodedError(w, r, http.StatusConflict, model.CodePlusPurchaseNotFound, "App Store has no such subscription")
			return
		}
		if err != nil {
			plusRetry(w)
			return
		}
		now = h.plusNow()
		state, err = h.recordPlusStatus(ctx, current, now)
		if err != nil {
			plusRetry(w)
			return
		}
		p = current.Transaction
		action = answer(state)
	}
	if action == plus.Bind {
		state, err = h.st.BindPlusFor(ctx, p, user, func(current store.PlusState) bool { return answer(current) == plus.Bind })
		if err != nil {
			plusRetry(w)
			return
		}
		action = answer(state)
	}
	switch action {
	case plus.NoUnlock:
		outcome = "no_unlock"
	case plus.OtherAccount:
		outcome = "other_account"
		plusOtherAccount(w, r)
		return
	case plus.Unlinked:
		outcome = "unlinked"
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodePlusUnlinked, "purchase has no linked account")
		return
	case plus.Bind:
		outcome = "bound"
	default:
		plusRetry(w)
		return
	}
	h.writePlus(w, r, user, h.plusNow())
}

func lowerPlusEnv(apple string) string {
	if apple == "Sandbox" {
		return "sandbox"
	}
	return "production"
}

func (h *handler) recordPlusStatus(ctx context.Context, s appstoreapi.Status, now time.Time) (store.PlusState, error) {
	return h.st.RecordPlus(ctx, s.Transaction, s.Renewal, store.PlusEvidence{Status: s.State, At: time.UnixMilli(s.Transaction.SignedDate)}, now)
}

var stateNotifications = []string{"SUBSCRIBED", "DID_RENEW", "DID_CHANGE_RENEWAL_STATUS", "DID_CHANGE_RENEWAL_PREF", "DID_FAIL_TO_RENEW", "GRACE_PERIOD_EXPIRED", "EXPIRED", "REFUND", "REFUND_REVERSED", "REVOKE", "RENEWAL_EXTENDED", "OFFER_REDEEMED"}
var ignoredNotifications = []string{"TEST", "CONSUMPTION_REQUEST", "REFUND_DECLINED", "PRICE_INCREASE", "RENEWAL_EXTENSION", "EXTERNAL_PURCHASE_TOKEN", "ONE_TIME_CHARGE", "METADATA_UPDATE", "MIGRATION", "PRICE_CHANGE", "RESCIND_CONSENT", "UNCLAIM_SEATS"}

// rejectPlusNotification counts a refusal after the outer JWS verified (an inner object, Apple's own data) and
// writes the notices kind that alerts. A refusal of the outer JWS is anyone's request: refuseOuterNotification
// counts it only, so a stranger's POST cannot page the operator (B2 review SR3).
func (h *handler) rejectPlusNotification(ctx context.Context, step string) {
	metrics.PlusRejected.WithLabelValues(step).Inc()
	h.log.WarnContext(ctx, "App Store notification rejected", "kind", "plus_notification_rejected", "step", step)
}

func refuseOuterNotification(step string) {
	metrics.PlusRejected.WithLabelValues(step).Inc()
}

func (h *handler) plusWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, plusBodyLimit))
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		refuseOuterNotification("limits")
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	var body struct {
		Signed string `json:"signedPayload"`
	}
	if err != nil || json.Unmarshal(raw, &body) != nil || body.Signed == "" || h.plusVerifier == nil {
		refuseOuterNotification("malformed")
		httpx.WriteError(w, http.StatusBadRequest, "invalid App Store notification")
		return
	}
	now := h.plusNow()
	n, err := h.plusVerifier.Notification(body.Signed, now)
	if err != nil {
		refuseOuterNotification(storekit.Step(err))
		httpx.WriteError(w, http.StatusBadRequest, "invalid App Store notification")
		return
	}
	if _, err := uuid.Parse(n.ID); err != nil {
		h.rejectPlusNotification(ctx, "kind") // Apple signed it: a notification ID that is no UUID is Apple's data
		httpx.WriteError(w, http.StatusBadRequest, "invalid App Store notification")
		return
	}
	if time.UnixMilli(n.SignedDate).Before(now.AddDate(0, 0, -30)) {
		metrics.PlusRejected.WithLabelValues("stale").Inc()
		w.WriteHeader(http.StatusOK)
		return
	}
	kind, outcome := n.Type, "ignored"
	change := slices.Contains(stateNotifications, kind)
	if !change && !slices.Contains(ignoredNotifications, kind) {
		kind = "other"
	}
	var p storekit.Transaction
	var renewal *storekit.Renewal
	if change {
		p, renewal, err = h.plusVerifier.Inner(n, now)
		switch {
		case err != nil:
			h.rejectPlusNotification(ctx, storekit.Step(err))
			outcome = "invalid"
		case p.ID == "":
			h.rejectPlusNotification(ctx, "kind")
			outcome = "invalid"
		default:
			outcome = "applied"
		}
	} else if n.Data != nil && (n.Data.Transaction != "" || n.Data.Renewal != "") {
		// Ignored notifications can concern a purchase already on file.
		p, _, err = h.plusVerifier.Inner(n, now)
		if err != nil {
			p = storekit.Transaction{}
			if kind != "other" {
				h.rejectPlusNotification(ctx, storekit.Step(err))
				outcome = "invalid"
			}
		}
	}
	if h.st == nil {
		plusRetry(w)
		return
	}
	all, err := h.st.Flags(ctx)
	if err != nil {
		plusRetry(w)
		return
	}
	outcome, err = h.st.StorePlusNotification(ctx, n, p, renewal, outcome, now, h.plusEvaluation(all, now), func(tx pgx.Tx, id uuid.UUID) error {
		msg, err := events.PlusChanged(id)
		if err != nil {
			return err
		}
		return outbox.Insert(ctx, tx, "api", msg)
	})
	if err != nil {
		plusRetry(w)
		return
	}
	metrics.PlusNotifications.WithLabelValues(kind, outcome).Inc()
	if outcome != "duplicate" && h.outbox != nil {
		h.outbox.Flush(ctx)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *handler) plusEvaluation(all []model.FeatureFlag, now time.Time) func(uuid.UUID, []model.PlusPurchase, *time.Time) bool {
	return func(user uuid.UUID, p []model.PlusPurchase, g *time.Time) bool {
		return plus.Entitlement(p, g, h.plusSettings(all, user), now).Active
	}
}

func (h *handler) consumePlus(ctx context.Context, id uuid.UUID) error {
	all, err := h.st.Flags(ctx)
	if err != nil {
		return errors.New("read Plus flags")
	}
	now := h.plusNow()
	transition, err := h.st.ProcessPlusNotification(ctx, id, now, h.plusEvaluation(all, now))
	if err != nil {
		return errors.New("process Plus notification")
	}
	if transition != "" {
		metrics.PlusTransitions.WithLabelValues(transition).Inc()
	}
	return nil
}
