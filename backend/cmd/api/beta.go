package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/gate"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// gateOpen are the routes an account without beta access may use: enough to
// redeem a code, consent, read what it is, report a problem, and get an app
// token (API.md → Errors). DELETE /v1/me has its own mux and is never gated.
var gateOpen = map[string]bool{
	"GET /v1/me": true, "GET /v1/me/sync": true, "GET /v1/config": true, "GET /v1/model": true, "POST /v1/me/invite": true,
	"POST /v1/me/consent": true, "POST /v1/me/ai-consent": true, "DELETE /v1/me/consent": true, "POST /v1/feedback": true,
	"GET " + nutritionDiaryExportPath: true, "GET " + hydrationExportPath: true,
	"DELETE " + recognitionMemoryPath: true,
	"POST /v1/app-attest/challenge":   true, "POST /v1/app-attest/keys": true, "POST /v1/app-attest/token": true,
	// Reading and erasing the status stay open like the diary export (D332); setting it is a feature.
	"GET /v1/coach/decisions": true,
	"GET /v1/me/status":       true, "DELETE /v1/me/status": true,
}

// DELETE /v1/me/connections/{provider} is open too (isDisconnect): ending a connection is never gated.
//
// betaGate acts on accounts without beta access outside the open routes: on
// refuses them (403 invite_required), warn serves them with X-RYFT-Gate (D87).
// It runs after the user row is loaded.
func betaGate(mode config.Mode, next http.Handler) http.Handler {
	if mode == config.ModeOff {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gateOpen[r.Method+" "+r.URL.Path] || isDisconnect(r) || isRecognitionDelete(r) || gate.Invite(w, r, mode, userOf(r), "api") {
			next.ServeHTTP(w, r)
		}
	})
}

// writeConsentGrantsPaused is the answer of every consent grant while the operator has disabled consent.grants
// (D432): POST /v1/me/consent and a granted POST /v1/me/ai-consent share it so the two cannot drift. Nothing was
// recorded and a withdrawal is never paused. Not a coded error: the app retries a 503 as it is.
func writeConsentGrantsPaused(w http.ResponseWriter, r *http.Request) {
	httpx.MarkExpectedUnavailable(r)
	w.Header().Set("Retry-After", "60")
	httpx.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable, send the request again")
}

func (h *handler) postConsent(w http.ResponseWriter, r *http.Request) {
	var p model.ConsentPost
	if err := httpx.ReadJSON(w, r, &p, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	if p.PolicyVersion != h.beta.PrivacyPolicyVersion {
		metrics.Consents.WithLabelValues("stale").Inc()
		httpx.WriteError(w, 422, "policy_version must be the current one ("+h.beta.PrivacyPolicyVersion+")")
		return
	}
	if p.AppVersion != nil && len(*p.AppVersion) > 64 {
		httpx.WriteError(w, 422, "app_version has at most 64 characters")
		return
	}
	u := userOf(r)
	// D442: with a pending erasure the grant waits two seconds at most for the account's locks (see deleteConsent).
	err := h.st.GrantConsentSeenWithin(r.Context(), u.ID, p.PolicyVersion, p.AppVersion, u.ConsentRev, h.consentLockWait(r.Context(), u.ID))
	if errors.Is(err, store.ErrConsentBusy) {
		writeErasurePending(w, r)
		return
	}
	if errors.Is(err, store.ErrErasurePending) {
		// D442: the erasure after the last withdrawal has not finished (it failed inline and waits for the tick). A
		// grant never brings erased data back, so it finishes first and the grant is asked once more, with the same
		// revision: the erasure does not move it. If the erasure cannot finish, nothing is recorded and the app asks again.
		if h.eraseInline(r, u.ID, "grant") != nil {
			writeErasurePending(w, r)
			return
		}
		// The second attempt runs on a context of its own: the erasure may have used the request's 15 s.
		again, cancel := httpx.Detach(r.Context(), grantRetryBudget)
		err = h.st.GrantConsentSeen(again, u.ID, p.PolicyVersion, p.AppVersion, u.ConsentRev)
		cancel()
		if errors.Is(err, store.ErrErasurePending) {
			writeErasurePending(w, r)
			return
		}
	}
	if errors.Is(err, store.ErrConsentGrantsPaused) {
		writeConsentGrantsPaused(w, r)
		return
	}
	if errors.Is(err, store.ErrConsentChanged) {
		// Another grant or a withdrawal committed after this request read the account (D319): nothing is recorded
		// and the newer state stays. Not a 204: the consent the user agreed to is not in force. The app shows an
		// error on the consent step (any status but 422), and agreeing again is a new request that reads the account.
		metrics.Consents.WithLabelValues("superseded").Inc()
		h.log.InfoContext(r.Context(), "consent superseded", "policy_version", p.PolicyVersion)
		httpx.WriteCodedError(w, r, http.StatusConflict, model.CodeConsentChanged,
			"the account's consent changed while this request was on its way: read GET /v1/me and agree again if consent is still needed")
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	metrics.Consents.WithLabelValues("granted").Inc()
	h.log.InfoContext(r.Context(), "consent granted", "policy_version", p.PolicyVersion)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) deleteConsent(w http.ResponseWriter, r *http.Request) {
	user := userOf(r).ID
	// D442: while the account has a pending erasure, one may be running and hold its apply lock; a withdrawal that waits
	// for it holds a database connection, and repeated ones could take the instance's four. So it waits two seconds at
	// most and then asks the app to send it again (503, nothing recorded). It is not skipped: its revision bump is needed
	// (D319). A first withdrawal, with no pending job, waits as long as it takes, as before.
	if err := h.st.RevokeConsentWithin(r.Context(), user, h.consentLockWait(r.Context(), user)); err != nil {
		if errors.Is(err, store.ErrConsentBusy) {
			writeErasurePending(w, r)
			return
		}
		httpx.Fail(w, r, err)
		return
	}
	metrics.Consents.WithLabelValues("revoked").Inc()
	h.log.InfoContext(r.Context(), "consent revoked")
	// D442: a withdrawal that has a job (the store sets it from the serving policy or the withdrawn consent's own
	// version, so this does not depend on the version this instance serves) erases the account's health data. The
	// withdrawal is committed; the erasure runs here, before the answer, so the user usually finds the data gone. A failure
	// is logged and counted (runHealthErasure) and the api's tick retries it: the answer stays 204, because the withdrawal
	// stands whatever happens to the erasure. A repeated DELETE also finishes a job that failed before.
	h.eraseAfterWithdrawal(r, user)
	w.WriteHeader(http.StatusNoContent)
}

// inviteEmails answers which email Supabase holds for an account and has confirmed: what a code bound to an
// email is compared with. "" when the account has none or it is not confirmed; an error when Supabase
// cannot be asked.
type inviteEmails interface {
	VerifiedEmail(ctx context.Context, id uuid.UUID) (string, error)
}

// VerifiedEmail is the account's email from the Supabase admin API, only when Supabase has confirmed it
// (email_confirmed_at). Not the token's email claim (a copy, possibly older), not users.email (a copy of that
// claim) and not user_metadata (the user writes it). Without the admin client (apikey mode, or no
// SUPABASE_SERVICE_ROLE_KEY) it answers "": a bound code then never redeems.
func (a *accounts) VerifiedEmail(ctx context.Context, id uuid.UUID) (string, error) {
	if a == nil || a.admin == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := a.admin.GetUser(ctx, id)
	switch {
	case errors.Is(err, auth.ErrNoAuthUser):
		return "", nil
	case err != nil:
		return "", err
	case info.EmailConfirmedAt == nil:
		return "", nil
	case !store.PrintableASCII(info.Email):
		// An address with a space, a control character or a non-ASCII byte is never the stored form: refused
		// as it is, not trimmed into a match.
		return "", nil
	}
	return info.Email, nil
}

// redeemInvite is POST /v1/me/invite (D159). One 422 for every refusal. An account that has access gets 204 first
// and nothing is looked up or spent. Supabase is asked only for a code that exists, is open and is bound, and
// outside any transaction (no row lock is held across the call); if it cannot answer, 503 (the tester sends
// the same request again).
func (h *handler) redeemInvite(w http.ResponseWriter, r *http.Request) {
	var p model.InvitePost
	if err := httpx.ReadJSON(w, r, &p, httpx.MaxBodyDefault); err != nil {
		httpx.WriteDecodeError(w, err)
		return
	}
	u := userOf(r)
	var verified string
	if !u.BetaAccess {
		_, bound, err := h.st.BoundInviteEmail(r.Context(), p.Code)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		if bound {
			switch h.bindingState(r.Context()) {
			case bindOK:
				if verified, err = h.verifiedEmail(r.Context(), u.ID); err != nil {
					// The error is the Supabase client's (a status and GoTrue's error_code, or the transport's
					// cause; never the URL, which holds the user id) and is for the operator's logs only.
					h.log.WarnContext(r.Context(), "invite email lookup failed", "err", err)
					h.cannotCheck(w)
					return
				}
			case bindUnknown:
				// The project's sign-up settings cannot be read: not known whether a "confirmed" address is one.
				h.cannotCheck(w)
				return
			default:
				// Confirm email is off, or the api cannot ask Supabase: no address counts as confirmed, so the
				// statement below refuses the bound code with the one 422.
			}
		}
	}
	used, err := h.st.RedeemInvite(r.Context(), u.ID, p.Code, verified)
	switch {
	case errors.Is(err, store.ErrInvalidCode):
		metrics.InviteRedemptions.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, 422, "invalid or used code")
		return
	case err != nil:
		httpx.Fail(w, r, err)
		return
	case used:
		metrics.InviteRedemptions.WithLabelValues("ok").Inc()
		h.log.InfoContext(r.Context(), "invite redeemed")
	default:
		metrics.InviteRedemptions.WithLabelValues("already").Inc()
	}
	w.WriteHeader(http.StatusNoContent)
}

// cannotCheck is the 503 for a bound code whose account's email cannot be checked now.
func (h *handler) cannotCheck(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusServiceUnavailable, "the invite could not be checked right now")
}

func (h *handler) verifiedEmail(ctx context.Context, id uuid.UUID) (string, error) {
	if h.emails == nil {
		return "", nil
	}
	return h.emails.VerifiedEmail(ctx, id)
}

// purgeInviteEmailsAfter is how long after a code can no longer be redeemed its bound email and its note are kept
// (D161; docs/API.md → Invites for a person; the privacy text names it once U3 is decided).
const purgeInviteEmailsAfter = 30 * 24 * time.Hour

// purgeSeries makes both series of ryft_invite_email_purge_total exist at 0, so increase() sees the first pass
// of an instance's life.
func purgeSeries() {
	metrics.InviteEmailPurges.WithLabelValues("ok")
	metrics.InviteEmailPurges.WithLabelValues("error")
}

// purgeInviteEmails is one pass of the job that clears the emails and notes of codes that have not been
// redeemable for 30 days: the tick's "invite email purge" step (D219). Idempotent, so whichever instance gets the tick runs
// it; a failed pass is counted, logged under the line the runbook names and returned for the tick, and the
// next tick tries again. A pass that clears nothing is normal and silent.
func purgeInviteEmails(ctx context.Context, st *store.Store, log *slog.Logger) error {
	n, err := st.PurgeInviteEmails(ctx, purgeInviteEmailsAfter)
	if err != nil {
		metrics.InviteEmailPurges.WithLabelValues("error").Inc()
		log.WarnContext(ctx, "invite email purge failed", "err", err)
		return err
	}
	metrics.InviteEmailPurges.WithLabelValues("ok").Inc()
	if n > 0 {
		log.InfoContext(ctx, "invite emails purged", "n", n)
	}
	return nil
}

// ---- admin: invite codes --------------------------------------------------------

// inviteStatus is the closed status of a code, the first that applies: revoked, used, expired, open.
func inviteStatus(i model.BetaInvite, now time.Time) string {
	switch {
	case i.RevokedAt != nil:
		return model.InviteRevoked
	case i.Uses >= i.MaxUses:
		return model.InviteUsed
	case i.ExpiresAt != nil && !i.ExpiresAt.After(now):
		return model.InviteExpired
	}
	return model.InviteOpen
}

// inviteView fills what the store does not (D160): status, link, and the emails as the caller asked for them
// (masked unless emails; the create answer passes true for the address the caller just sent). The store's
// slice is not shared with the caller.
func (a admin) inviteView(i model.BetaInvite, emails bool, now time.Time) model.BetaInvite {
	i.Status = inviteStatus(i, now)
	i.Link = strings.TrimRight(cmp.Or(a.h.webURL, config.DefaultPublicWebURL), "/") + "/invite/" + i.Code
	if i.Email != nil {
		i.Email = shown(*i.Email, emails)
	}
	uses := make([]model.InviteUse, 0, len(i.UsesBy))
	for _, u := range i.UsesBy {
		if u.Email != nil {
			u.PrivateRelay = isRelay(*u.Email)
			u.Email = shown(*u.Email, emails)
		}
		uses = append(uses, u)
	}
	i.UsesBy = uses
	return i
}

// createdBy is what beta_invite_codes.created_by stores for the caller of a create: "key:3fa1c2d9" or
// "user:<uuid>".
func createdBy(r *http.Request) string {
	act, ok := adminActorFrom(r.Context())
	switch {
	case ok && !act.isKey():
		return model.ActorUser + ":" + act.user.String()
	case ok:
		return model.ActorKey + ":" + act.fingerprint
	}
	return model.ActorKey // unreachable behind adminAuth; the column's default form
}

// A code for one email expires: 14 days when the caller names no time, and never more than 90 days away.
const (
	boundInviteDefaultExpiry = 14 * 24 * time.Hour
	boundInviteMaxExpiry     = 90 * 24 * time.Hour
)

func (a admin) createInvite(w http.ResponseWriter, r *http.Request) {
	var in model.BetaInviteInput
	if err := httpx.ReadJSON(w, r, &in, httpx.MaxBodyDefault); err != nil {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteDecodeError(w, err)
		return
	}
	maxUses := 1
	if in.MaxUses != nil {
		maxUses = *in.MaxUses
	}
	var email *string
	if in.Email != nil {
		e, ok := store.ParseInviteEmail(*in.Email)
		if !ok {
			metrics.AdminRequests.WithLabelValues("invalid").Inc()
			httpx.WriteError(w, 422, "email is not a valid address")
			return
		}
		email = &e
	}
	now := time.Now()
	msg := ""
	switch {
	case maxUses < 1 || maxUses > 1000:
		msg = "max_uses must be 1-1000"
	case len(in.Note) > 200:
		msg = "note has at most 200 characters"
	case in.ExpiresAt != nil && !in.ExpiresAt.After(now):
		msg = "expires_at must be in the future"
	case email != nil && maxUses != 1:
		msg = "a code for one email has max_uses 1"
	case email != nil && in.ExpiresAt != nil && in.ExpiresAt.After(now.Add(boundInviteMaxExpiry)):
		msg = "expires_at is at most 90 days away for a code for one email"
	}
	if msg == "" && email != nil {
		// A bound code is only made while it can be redeemed safely (D159).
		if state := a.h.bindingState(r.Context()); state != bindOK {
			msg = bindingMessage(state)
		}
	}
	if msg != "" {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, 422, msg)
		return
	}
	expiresAt := in.ExpiresAt
	if email != nil && expiresAt == nil {
		// The address of someone who may never sign up is not kept without an end: a bound code expires.
		e := now.Add(boundInviteDefaultExpiry).UTC().Truncate(time.Second)
		expiresAt = &e
	}
	inv, err := a.h.st.CreateInvite(r.Context(), store.NewInvite{Note: strings.TrimSpace(in.Note), MaxUses: maxUses,
		ExpiresAt: expiresAt, Email: email, CreatedBy: createdBy(r)})
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	// The code goes into the audit row (the database only, for the operator); never the address.
	auditDetail(r, "code", inv.Code)
	// Not the note or the address: they may name the person the code is for.
	a.info(r, "invite created", "max_uses", inv.MaxUses, "bound", email != nil)
	// The caller just sent the address: it is shown as stored, not masked.
	httpx.WriteJSON(w, 201, a.inviteView(inv, true, time.Now()))
}

// invites is GET /v1/admin/invites[?emails=1]: every code, with who redeemed it. Emails are masked unless
// asked for, whichever bearer asks; the call is audited with whether they were.
func (a admin) invites(w http.ResponseWriter, r *http.Request) {
	emails := r.URL.Query().Get("emails") == "1"
	list, err := a.h.st.Invites(r.Context())
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	now := time.Now()
	for k := range list {
		list[k] = a.inviteView(list[k], emails, now)
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	auditDetail(r, "emails", emails)
	a.info(r, "admin invites read", "emails", emails, "n", len(list))
	httpx.WriteJSON(w, 200, list)
}

// revokeInvite is DELETE /v1/admin/invites/{code}: the code stays listed and redeems nothing any more.
// 204 also when it was revoked already; 404 for a code that does not exist.
func (a admin) revokeInvite(w http.ResponseWriter, r *http.Request) {
	// The access line logs the path, and this path ends in the code: log the pattern instead (D160).
	if ri := httpx.Info(r.Context()); ri != nil {
		ri.LogPath = "/v1/admin/invites/{code}"
	}
	err := a.h.st.RevokeInvite(r.Context(), r.PathValue("code"))
	if errors.Is(err, store.ErrNotFound) {
		metrics.AdminRequests.WithLabelValues("invalid").Inc()
		httpx.WriteError(w, 404, "no such code")
		return
	}
	if err != nil {
		metrics.AdminRequests.WithLabelValues("error").Inc()
		httpx.Fail(w, r, err)
		return
	}
	metrics.AdminRequests.WithLabelValues("ok").Inc()
	auditDetail(r, "code", store.ShowInvite(store.NormalizeInvite(r.PathValue("code"))))
	a.info(r, "invite revoked")
	w.WriteHeader(http.StatusNoContent)
}
