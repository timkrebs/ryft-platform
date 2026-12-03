package main

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/appstoreapi"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/plus"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
)

var plusReasons = []string{"founder", "tester", "support", "press", "other"}

func validPlusGrant(until, now time.Time, reason string, note *string) bool {
	return until.After(now) && !until.After(now.Add(730*24*time.Hour)) && slices.Contains(plusReasons, reason) &&
		(note == nil || utf8.RuneCountInString(*note) <= 200 && !strings.ContainsRune(*note, 0))
}

func (a admin) plusTarget(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	user, ok := a.resolve(w, r, "id")
	if ok {
		auditTarget(r, user)
	}
	return user, ok
}

func (a admin) plusGrant(w http.ResponseWriter, r *http.Request) {
	a.writePlusGrant(w, r, true)
}

func (a admin) plusRevoke(w http.ResponseWriter, r *http.Request) {
	a.writePlusGrant(w, r, false)
}

func (a admin) writePlusGrant(w http.ResponseWriter, r *http.Request, grant bool) {
	user, ok := a.plusTarget(w, r)
	if !ok {
		return
	}
	now := a.h.plusNow()
	var until *time.Time
	var note *string
	var reason string
	if grant {
		var body struct {
			Until  string  `json:"until"`
			Reason string  `json:"reason"`
			Note   *string `json:"note"`
		}
		if !readPlusJSON(w, r, &body) {
			return
		}
		end, err := time.Parse(time.RFC3339, body.Until)
		if err != nil || !validPlusGrant(end, now, body.Reason, body.Note) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid Plus grant")
			return
		}
		until, note, reason = &end, body.Note, body.Reason
		auditDetail(r, "until", end.UTC())
	} else {
		var body struct {
			Reason string `json:"reason"`
		}
		if !readPlusJSON(w, r, &body) {
			return
		}
		reason = body.Reason
		if !slices.Contains(plusReasons, reason) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid Plus grant reason")
			return
		}
	}
	auditDetail(r, "reason", reason)
	actor, _ := adminActorFrom(r.Context())
	who := store.PlusActor{Kind: actor.kind(), Key: actor.fingerprint}
	if actor.isUser() {
		who.User = &actor.user
	}
	if err := a.h.st.WritePlusGrant(r.Context(), user, until, reason, note, who, now); err != nil {
		plusRetry(w)
		return
	}
	if grant {
		a.h.writePlus(w, r, user, now)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a admin) plusUnbind(w http.ResponseWriter, r *http.Request) {
	user, ok := a.plusTarget(w, r)
	if !ok {
		return
	}
	// The audit outlives the account, so it names no transaction reference, only the outcome (D365).
	err := a.h.st.UnbindPlus(r.Context(), user, r.PathValue("original_transaction_id"), a.h.plusNow())
	switch {
	case errors.Is(err, store.ErrNotFound):
		auditDetail(r, "outcome", "not_found")
		httpx.NotFound(w, r)
	case err != nil:
		plusRetry(w)
	default:
		auditDetail(r, "outcome", "unbound")
		w.WriteHeader(http.StatusNoContent)
	}
}

var appleOrderID = regexp.MustCompile(`^[A-Z0-9]{6,32}$`)

func (a admin) plusLink(w http.ResponseWriter, r *http.Request) {
	user, ok := a.plusTarget(w, r)
	if !ok {
		return
	}
	h := a.h
	if h.plusApple == nil || !h.plusApple.Configured() {
		httpx.WriteError(w, http.StatusNotImplemented, "App Store order lookup is not configured")
		return
	}
	var body struct {
		OrderID string `json:"order_id"`
	}
	if !readPlusJSON(w, r, &body) {
		return
	}
	if !appleOrderID.MatchString(body.OrderID) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid App Store order ID")
		return
	}
	ctx, now := r.Context(), h.plusNow()
	items, err := h.plusApple.Lookup(ctx, body.OrderID)
	if errors.Is(err, appstoreapi.ErrNotFound) || (err == nil && len(items) == 0) {
		httpx.NotFound(w, r)
		return
	}
	if err != nil {
		plusLinkUnavailable(w)
		return
	}
	var statuses []appstoreapi.Status
	var ids []string
	for _, p := range items {
		if p.Ownership != "PURCHASED" || slices.Contains(ids, p.OriginalID) {
			continue
		}
		status, err := h.plusApple.Status(ctx, "Production", p.OriginalID)
		if errors.Is(err, appstoreapi.ErrNotFound) {
			continue // Apple holds no subscription for it: not a Plus purchase to link; none left is 404 (B2 review CR9)
		}
		if err != nil {
			plusLinkUnavailable(w)
			return
		}
		if status.Transaction.Ownership != "PURCHASED" {
			continue
		}
		statuses = append(statuses, status)
		ids = append(ids, p.OriginalID)
	}
	if len(ids) == 0 {
		httpx.NotFound(w, r)
		return
	}
	auditDetail(r, "purchases", len(ids))
	// Resolve every verified status before any write to Apple.
	for _, status := range statuses {
		if _, err = h.recordPlusStatus(ctx, status, now); err != nil {
			plusRetry(w)
			return
		}
	}
	transactions := make([]storekit.Transaction, 0, len(statuses))
	for _, status := range statuses {
		transactions = append(transactions, status.Transaction)
	}
	actor, _ := adminActorFrom(ctx)
	pendingAudit := store.AuditEntry{Action: "POST /v1/admin/users/{id}/plus/link", TargetUser: &user, Status: http.StatusAccepted,
		KeyFingerprint: actor.fingerprint, RequestID: requestID(r), Details: map[string]any{"outcome": "pending", "purchases": len(ids)}}
	resumes, err := h.st.BeginPlusLinks(ctx, user, transactions, pendingAudit, now)
	if errors.Is(err, store.ErrPlusOwner) {
		auditDetail(r, "outcome", "refused")
		plusOtherAccount(w, r)
		return
	}
	if err != nil {
		plusRetry(w)
		return
	}
	auditDetail(r, "outcome", "pending")
	token, err := h.st.PlusToken(ctx, user)
	if err != nil {
		plusRetry(w)
		return
	}
	for i, status := range statuses {
		p := status.Transaction
		if !resumes[i] {
			err = h.plusApple.SetToken(ctx, p.Environment, p.OriginalID, token.String())
			if errors.Is(err, appstoreapi.ErrRefused) {
				if finishErr := h.st.FinishPlusLink(ctx, user, p, false, h.plusNow(), nil); finishErr != nil {
					plusRetry(w)
					return
				}
				auditDetail(r, "outcome", "failed")
			}
			if err != nil {
				plusLinkUnavailable(w)
				return
			}
		}
		err = h.st.FinishPlusLink(ctx, user, p, true, h.plusNow(), nil) // anchored on Apple's transaction the begin checked
		if errors.Is(err, store.ErrPlusOwner) {
			auditDetail(r, "outcome", "failed")
			plusLinkUnavailable(w)
			return
		}
		if err != nil {
			plusRetry(w)
			return
		}
	}
	auditDetail(r, "outcome", "done")
	h.writePlus(w, r, user, h.plusNow())
}

func plusLinkUnavailable(w http.ResponseWriter) {
	httpx.WriteError(w, http.StatusBadGateway, "App Store link could not be completed")
}

type plusAdminPurchase struct {
	ID          string     `json:"original_transaction_id"`
	Product     string     `json:"product"`
	Environment string     `json:"environment"`
	Ownership   string     `json:"ownership"`
	Status      string     `json:"status"`
	Expires     *time.Time `json:"expires_at"`
	WillRenew   bool       `json:"will_renew"`
	Revoked     *time.Time `json:"revoked_at"`
	Updated     time.Time  `json:"updated_at"`
}

func (a admin) plusRead(w http.ResponseWriter, r *http.Request) {
	user, ok := a.plusTarget(w, r)
	if !ok {
		return
	}
	h, ctx := a.h, r.Context()
	all, err := h.st.Flags(ctx)
	if err != nil {
		plusRetry(w)
		return
	}
	facts, grant, err := h.st.PlusFacts(ctx, user)
	if err != nil {
		plusRetry(w)
		return
	}
	grants, links, notices, err := h.st.PlusAdminHistory(ctx, user)
	if err != nil {
		plusRetry(w)
		return
	}
	now, settings := h.plusNow(), h.plusSettings(all, user)
	purchases := make([]plusAdminPurchase, 0, len(facts))
	for _, p := range facts {
		x := plus.Current(p.Periods)
		renewal := plus.RenewalFor(x, p.Renewal) // renewal info of an earlier period says nothing about this one
		status := plus.Status(x, renewal, settings, now)
		if p.TokenConflicts {
			status = "not_counted"
		}
		end := x.ExpiresAt
		if status == "grace" {
			end = renewal.GraceEnd
		}
		purchases = append(purchases, plusAdminPurchase{p.ID, x.Product, x.Environment, x.Ownership, status, end,
			renewal.WillRenew || (status == "active" && renewal.SignedAt.IsZero() && x.ExpiresAt != nil), x.RevokedAt, x.SignedAt})
	}
	httpx.WriteJSON(w, 200, struct {
		Plus          model.Plus          `json:"plus"`
		Grants        []store.PlusGrant   `json:"grants"`
		Purchases     []plusAdminPurchase `json:"purchases"`
		Links         []store.PlusLink    `json:"links"`
		Notifications []store.PlusNotice  `json:"notifications"`
	}{plus.Entitlement(facts, grant, settings, now), grants, purchases, links, notices})
}
