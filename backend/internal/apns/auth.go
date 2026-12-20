package apns

import "net/http"

// Auth is what an APNs answer says about our provider credentials (the key, its
// id and the team), judged without a real device.
type Auth string

const (
	// AuthOK says APNs accepted the provider token. It checks that before the device
	// token, so even a refusal of the device proves the key works.
	AuthOK Auth = "ok"
	// AuthRefused says APNs refused the key, or that the key may not serve our topic.
	AuthRefused Auth = "refused"
	// AuthUnknown says the answer settles nothing: no answer, APNs busy or down,
	// or an answer that is none of the above.
	AuthUnknown Auth = "unknown"
)

// AuthOf classifies the answer to a request sent to a device token that cannot
// exist (the auth probe). A 400 BadDeviceToken means the provider token passed; any
// 403 is a provider-token refusal; a 400 TopicDisallowed or BadTopic says the key
// does not serve the topic. A transport error, 429, 5xx, 200 and everything else
// is unknown.
func AuthOf(r Result, err error) Auth {
	if err != nil {
		return AuthUnknown
	}
	switch {
	case r.Status == http.StatusBadRequest && r.Reason == "BadDeviceToken":
		return AuthOK
	case r.Status == http.StatusForbidden,
		r.Status == http.StatusBadRequest && (r.Reason == "TopicDisallowed" || r.Reason == "BadTopic"):
		return AuthRefused
	}
	return AuthUnknown
}
