package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func gzipSyncPage(t *testing.T, body string) []byte {
	t.Helper()
	var zipped bytes.Buffer
	z := gzip.NewWriter(&zipped)
	if _, err := io.WriteString(z, body); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return zipped.Bytes()
}

func TestSyncGzipValidationAndFailureLogs(t *testing.T) {
	srv, buf := syncServer(t, nil, nil, model.User{ID: uuid.New(), TZ: "UTC"})
	zipped := gzipSyncPage(t, syncBody("", "", true))
	post := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/sync?note=private-query-marker", bytes.NewReader(zipped))
		r.Header.Set("Content-Encoding", "gzip")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if w := post(); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "device_id is required") {
		t.Fatalf("gzip reaches the normal validation: %d %s", w.Code, w.Body)
	}
	zipped[len(zipped)-8] ^= 1
	if w := post(); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "bad gzip body") {
		t.Fatalf("corrupt gzip fails before validation: %d %s", w.Code, w.Body)
	}
	lines := checkSyncLog(t, buf.String(), slices.Concat(syncTexts, []string{"private-query-marker"}), syncNumbers)
	assertStatuses(t, lines["http"], 422, 400)
	if len(lines) != 1 {
		t.Errorf("expected only access logs, got %v", lines)
	}
}

func TestSyncGzipStoresSamePageAndPlainReplayIsIdempotent(t *testing.T) {
	e := newDelEnv(t)
	if _, _, err := e.st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagSyncGzip, RolloutPct: 100}); err != nil {
		t.Fatal(err)
	}
	plainUser := e.newUser()
	plainServer := e.serverFor(plainUser)
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	const source = "synthetic sync source"
	const value = 17.25
	body := part{samples: []map[string]any{recSample(model.SampleSteps, at, value, source, nil)}}.body()
	zipped := gzipSyncPage(t, body)
	send := func(srv http.Handler, input io.Reader, encoding string) model.SyncResponse {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/v1/sync?note=private-query-marker", input)
		if encoding != "" {
			r.Header.Set("Content-Encoding", encoding)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		var out model.SyncResponse
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("sync (%q): %d %s", encoding, w.Code, w.Body)
		}
		return out
	}
	stored := func(user model.User) []model.Sample {
		t.Helper()
		rows, err := e.st.SamplesBetween(context.Background(), user.ID, model.SampleSteps, at.Add(-time.Minute), at.Add(time.Minute))
		if err != nil || len(rows) != 1 || rows[0].Source != source || rows[0].Value != value {
			t.Fatalf("stored samples: %+v, error %v", rows, err)
		}
		return rows
	}
	compressed := send(e.srv, bytes.NewReader(zipped), "gzip")
	plain := send(plainServer, strings.NewReader(body), "")
	if compressed.Accepted.Samples != 1 || !reflect.DeepEqual(compressed, plain) {
		t.Fatalf("initial sync responses: gzip %+v, plain %+v", compressed, plain)
	}
	before := stored(e.user)
	if want := stored(plainUser); !reflect.DeepEqual(before, want) {
		t.Errorf("stored samples: gzip %+v, plain %+v", before, want)
	}
	replay := send(e.srv, strings.NewReader(body), "")
	if replay.Accepted.Samples != 0 || replay.Ignored.Samples.Duplicate != 1 || !reflect.DeepEqual(stored(e.user), before) {
		t.Errorf("plain replay after gzip: %+v", replay)
	}
	lines := checkSyncLog(t, e.buf.String(), []string{source, "private-query-marker"}, []float64{value})
	assertStatuses(t, lines["http"], 200, 200)
}
