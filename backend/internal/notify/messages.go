package notify

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/model"
)

const site = "https://ryftlab.de"

// Message deliberately has no slot for scores, user text or object links.
type Message struct {
	Category, Day, Lang string
	Expires             time.Time
}

// Payload builds the alert before sendAll binds it to the recipient.
func (m Message) Payload() []byte {
	body := "Open RYFT to see what’s new."
	if m.Lang == "de" {
		body = "Öffne RYFT, um zu sehen, was neu ist."
	}
	ryft := map[string]string{"category": m.Category, "day": m.Day}
	// The app uses the presentation category for hidden previews and the sync tap action.
	presentation := "RYFT_GENERIC"
	if m.Category == model.NotifySyncStale {
		presentation = m.Category
	} else {
		ryft["url"] = site + "/day/" + m.Day
	}
	b, _ := json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert": map[string]string{"title": "RYFT", "body": body},
			"sound": "default", "category": presentation, "thread-id": presentation,
		},
		"ryft": ryft,
	})
	return b
}

// Expiration keeps sensitive event metadata deliver-now-or-never (D327).
func (m Message) Expiration() time.Time {
	if m.Category == model.NotifySyncStale {
		return m.Expires
	}
	return apns.Immediately
}

// SilentPayload wakes the app to refresh day in the background.
func SilentPayload(day string) []byte {
	b, _ := json.Marshal(map[string]any{"aps": map[string]any{"content-available": 1},
		"ryft": map[string]string{"kind": "refresh", "day": day}})
	return b
}

// WithAccount binds an APNs payload to its recipient (D429).
func WithAccount(payload []byte, account uuid.UUID) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(payload, &object); err != nil || object == nil {
		return nil, errors.New("push payload must be a JSON object")
	}
	ryft := make(map[string]json.RawMessage)
	if raw, ok := object["ryft"]; ok {
		if err := json.Unmarshal(raw, &ryft); err != nil || ryft == nil {
			return nil, errors.New("push ryft must be a JSON object")
		}
	}
	ryft["account"] = json.RawMessage(strconv.Quote(account.String()))
	encoded, err := json.Marshal(ryft)
	if err != nil {
		return nil, errors.New("encode push ryft object")
	}
	object["ryft"] = encoded
	stamped, err := json.Marshal(object)
	if err != nil {
		return nil, errors.New("encode push payload")
	}
	return stamped, nil
}

// Language is the catalog language for a stored locale (en unless de).
func Language(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "de") {
		return "de"
	}
	return "en"
}
