package apns

import (
	"errors"
	"testing"
)

func TestAuthOf(t *testing.T) {
	for _, c := range []struct {
		name string
		res  Result
		err  error
		want Auth
	}{
		{"bad device token: the provider token passed", Result{Status: 400, Reason: "BadDeviceToken"}, nil, AuthOK},
		{"invalid provider token", Result{Status: 403, Reason: "InvalidProviderToken"}, nil, AuthRefused},
		{"expired provider token", Result{Status: 403, Reason: "ExpiredProviderToken"}, nil, AuthRefused},
		{"missing provider token", Result{Status: 403, Reason: "MissingProviderToken"}, nil, AuthRefused},
		{"key for the other environment", Result{Status: 403, Reason: "BadEnvironmentKeyInToken"}, nil, AuthRefused},
		{"unrelated key id", Result{Status: 403, Reason: "UnrelatedKeyIdInToken"}, nil, AuthRefused},
		{"forbidden", Result{Status: 403, Reason: "Forbidden"}, nil, AuthRefused},
		{"403 with a reason we do not know", Result{Status: 403, Reason: "unrecognised"}, nil, AuthRefused},
		{"topic disallowed", Result{Status: 400, Reason: "TopicDisallowed"}, nil, AuthRefused},
		{"bad topic", Result{Status: 400, Reason: "BadTopic"}, nil, AuthRefused},
		{"other 400", Result{Status: 400, Reason: "PayloadEmpty"}, nil, AuthUnknown},
		{"400 without a known reason", Result{Status: 400, Reason: "unrecognised"}, nil, AuthUnknown},
		{"500", Result{Status: 500, Reason: "InternalServerError"}, nil, AuthUnknown},
		{"503", Result{Status: 503, Reason: "ServiceUnavailable"}, nil, AuthUnknown},
		{"429", Result{Status: 429, Reason: "TooManyRequests"}, nil, AuthUnknown},
		{"200 is not what a fake token gets", Result{Status: 200}, nil, AuthUnknown},
		{"410", Result{Status: 410, Reason: "Unregistered"}, nil, AuthUnknown},
		{"transport error", Result{}, errors.New("apns: Post: connection refused"), AuthUnknown},
		{"an error outranks a status", Result{Status: 403, Reason: "InvalidProviderToken"}, errors.New("late"), AuthUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := AuthOf(c.res, c.err); got != c.want {
				t.Errorf("AuthOf(%+v, %v) = %q, want %q", c.res, c.err, got, c.want)
			}
		})
	}
}
