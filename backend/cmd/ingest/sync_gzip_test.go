package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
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
	post := func(body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/sync?note=private-query-marker", bytes.NewReader(body))
		r.Header.Set("Content-Encoding", "gzip")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if w := post(zipped); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "device_id is required") {
		t.Fatalf("gzip reaches the normal validation: %d %s", w.Code, w.Body)
	}
	zipped[len(zipped)-8] ^= 1
	if w := post(zipped); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "bad gzip body") {
		t.Fatalf("corrupt gzip fails before validation: %d %s", w.Code, w.Body)
	}
	w := post(gzipSyncPage(t, `{"workouts":[{"private-field-marker":true}]}`))
	var got model.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusBadRequest || err != nil ||
		got.Error != `bad json: json: unknown field "private-field-marker"` {
		t.Fatalf("unknown workout field: %d %s", w.Code, w.Body)
	}
	lines := checkSyncLog(t, buf.String(), slices.Concat(syncTexts, []string{"private-query-marker", "private-field-marker"}), syncNumbers)
	assertStatuses(t, lines["http"], 422, 400, 400)
	if len(lines) != 1 {
		t.Errorf("expected only access logs, got %v", lines)
	}
}

// endlessSyncRecords keeps sending minimal records without closing the array.
type endlessSyncRecords struct{ offset int }

func (r *endlessSyncRecords) Read(p []byte) (int, error) {
	const record = "{},"
	for i := range p {
		p[i] = record[r.offset]
		r.offset = (r.offset + 1) % len(record)
	}
	return len(p), nil
}

type countedSyncBody struct {
	io.Reader
	n int
}

func (b *countedSyncBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.n += n
	return n, err
}

func TestSyncRefusesExcessRecordsWhileReading(t *testing.T) {
	for _, tc := range []struct {
		field string
		limit int
	}{{"workouts", model.MaxWorkouts}, {"deleted", model.MaxDeleted}} {
		t.Run(tc.field, func(t *testing.T) {
			// More than enough for the minimal records and gzip read-ahead.
			const readBound = 256 << 10
			prefix := fmt.Sprintf(`{"device_id":%q,"device_name":"private-body-marker",%q:[`, uuid.New(), tc.field)
			atLimit := prefix + strings.Repeat("{},", tc.limit)
			page := atLimit + "{}]}"
			// The large extra record proves the decoder stops at its start.
			field := "source"
			if tc.field == "deleted" {
				field = "kind"
			}
			largeExtra := atLimit + fmt.Sprintf(`{%q:%q}]}`, field, strings.Repeat(" ", 2*readBound))
			var zipped bytes.Buffer
			z, err := gzip.NewWriterLevel(&zipped, gzip.NoCompression)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(z, largeExtra); err != nil {
				t.Fatal(err)
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				name, encoding string
				body           io.Reader
			}{
				{"one over", "", strings.NewReader(page)},
				{"endless", "identity", io.MultiReader(strings.NewReader(prefix), &endlessSyncRecords{})},
				{"gzip one over", "gzip", bytes.NewReader(gzipSyncPage(t, page))},
				{"gzip with large extra record", "gzip", &zipped},
			} {
				t.Run(c.name, func(t *testing.T) {
					srv, logs := syncServer(t, nil, nil, model.User{ID: uuid.New(), TZ: "UTC"})
					body := &countedSyncBody{Reader: c.body}
					r := httptest.NewRequest(http.MethodPost, "/v1/sync", body)
					r.Header.Set("Content-Encoding", c.encoding)
					w := httptest.NewRecorder()
					srv.ServeHTTP(w, r)
					var got model.APIError
					err := json.Unmarshal(w.Body.Bytes(), &got)
					want := fmt.Sprintf("%s: at most %d entries per request", tc.field, tc.limit)
					if w.Code != http.StatusUnprocessableEntity || err != nil || got.Error != want ||
						got.RequestID == "" || got.RequestID != w.Header().Get(httpx.RequestIDHeader) || got.Code != nil {
						t.Errorf("response: %d %s, want 422 with %q and the request ID", w.Code, w.Body, want)
					}
					if body.n > readBound {
						t.Errorf("read %d wire bytes, want at most %d", body.n, readBound)
					}
					lines := checkSyncLog(t, logs.String(), []string{"private-body-marker"}, nil)
					assertStatuses(t, lines["http"], 422)
					if len(lines) != 1 {
						t.Errorf("expected only access logs, got %v", lines)
					}
				})
			}
		})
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
