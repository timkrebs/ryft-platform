package garmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// Identity response, provisional until the owner's recorded shapes (D454).
type identityAnswer struct {
	UserID string `json:"userId"`
}

// Permission response and notice, provisional until the owner's recorded shapes (D454).
// A missing change time has version zero. Without an ordering token only arrival order is known.
type permissionsAnswer struct {
	identityAnswer
	Permissions []string `json:"permissions"`
	Changed     int64    `json:"changeTimeInSeconds"`
}

// Refresh lifetime and token response, provisional until the owner's recorded shapes (D454).
type tokenAnswer struct {
	Access         string `json:"access_token"`
	Refresh        string `json:"refresh_token"`
	Type           string `json:"token_type"`
	Expires        int64  `json:"expires_in"`
	RefreshExpires *int64 `json:"refresh_token_expires_in"`
	Error          string `json:"error"`
}

// Permission names and kind mapping, provisional until the owner's recorded shapes (D454).
const (
	health   = "HEALTH_EXPORT"
	activity = "ACTIVITY_EXPORT"
)

var permissionFor = map[string]string{
	model.KindEnergy: health, model.KindHR: health, model.KindHRV: health, model.KindSleep: health, model.KindSteps: health,
	model.KindWorkout: activity,
}

// Required is the permission needed for sleep and HRV.
func (*Provider) Required() []string { return []string{health} }

// Covers checks the grant for this kind. Notices never need data access.
func (*Provider) Covers(kind string, permissions []string) bool {
	if kind == connect.KindPermissions || kind == connect.KindDeregistration {
		return true
	}
	need, ok := permissionFor[kind]
	return ok && slices.Contains(permissions, need)
}

func validID(s string) bool {
	return len(s) > 0 && len(s) <= 128 && utf8.ValidString(s) && !strings.ContainsRune(s, utf8.RuneError) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func readPermissions(raw []byte) (permissionsAnswer, error) {
	var a permissionsAnswer
	if !utf8.Valid(raw) || json.Unmarshal(raw, &a) != nil || a.Permissions == nil || len(a.Permissions) > model.MaxProviderPermissions || a.Changed < 0 {
		return permissionsAnswer{}, connect.ErrBadRecord
	}
	for _, p := range a.Permissions {
		if p == "" || len(p) > 64 || strings.IndexFunc(p, func(r rune) bool { return r < ' ' || r > '~' }) >= 0 {
			return permissionsAnswer{}, connect.ErrBadRecord
		}
	}
	return a, nil
}

// PermissionsItem keys notices by provider account, independent of delivery or permission list.
func PermissionsItem(raw json.RawMessage) (connect.PushItem, error) {
	a, err := readPermissions(raw)
	if err != nil || !validID(a.UserID) {
		return connect.PushItem{}, connect.ErrBadRecord
	}
	return connect.PushItem{Kind: connect.KindPermissions, ProviderUserID: a.UserID, RecordID: fmt.Sprintf("%x", connect.Hash(a.UserID)), Version: a.Changed, Payload: raw}, nil
}

// Optional scope, provisional until the owner's recorded shapes (D454).
func (p *Provider) setScope(q url.Values) {
	q.Del("scope")
	if p.cfg.Scope != "" {
		q.Set("scope", p.cfg.Scope)
	}
}

// Form credentials, provisional until the owner's recorded shapes (D454).
func (p *Provider) authenticate(form url.Values) {
	form.Set("client_id", p.cfg.ClientID)
	form.Set("client_secret", p.cfg.ClientSecret)
}

// Grant refusal names, provisional until the owner's recorded shapes (D454).
func tokenRefusal(status int, code string) error {
	if status == http.StatusBadRequest || status == http.StatusUnauthorized {
		switch code {
		case "invalid_grant", "invalid_code", "invalid_refresh_token":
			return connect.ErrInvalidGrant
		case "access_denied":
			return connect.ErrDenied
		}
	}
	return nil
}

// Already removed, provisional until the owner's recorded shapes (D454).
func registrationResult(status int) error {
	switch status {
	case http.StatusNotFound, http.StatusGone:
		return connect.ErrGone
	case http.StatusUnauthorized:
		return connect.ErrInvalidGrant
	}
	if status/100 == 2 {
		return nil
	}
	return errors.New("garmin: deregistration failed")
}
