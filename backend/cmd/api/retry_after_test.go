package main

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func TestFeedbackRetryAfter(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	const path, body = "/v1/feedback", `{"message":"test feedback"}`
	for range store.FeedbackPerDay {
		b.want(b.call(token, http.MethodPost, path, body), http.StatusNoContent, nil)
	}
	checkRetryAfter(t, b, token, path, body, "at most 10 reports a day")
}

func TestRecomputeRetryAfter(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	const path, body = "/v1/recompute", `{"from":"2026-10-20","to":"2026-10-20"}`
	b.want(b.call(token, http.MethodPost, path, body), http.StatusAccepted, nil)
	if got := checkRetryAfter(t, b, token, path, body, "a recompute was requested less than a minute ago"); got != 60 {
		t.Errorf("Retry-After = %d, want 60", got)
	}
	if got := len(b.bus.ingested); got != 1 {
		t.Errorf("published %d recomputes, want one", got)
	}
}

func checkRetryAfter(t *testing.T, b *bench, token, path, body, message string) int {
	t.Helper()
	rec := b.call(token, http.MethodPost, path, body)
	var response model.APIError
	b.want(rec, http.StatusTooManyRequests, &response)
	header := rec.Header()
	if requestID := header.Get(httpx.RequestIDHeader); response.Error != message || response.Code != nil ||
		requestID == "" || response.RequestID != requestID || header.Get("Content-Type") != "application/json" {
		t.Errorf("%s: incorrect API error: %s", path, rec.Body)
	}
	raw := header.Get("Retry-After")
	seconds, err := strconv.Atoi(raw)
	if err != nil || seconds <= 0 {
		t.Errorf("%s: Retry-After = %q, want positive whole seconds", path, raw)
	}
	return seconds
}
