package httpx

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"

	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
)

func gzipSyncBody(t *testing.T, body []byte, level int) []byte {
	t.Helper()
	var buf bytes.Buffer
	z, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := z.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func syncBodyRequest(body io.Reader, encodings ...string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/v1/sync", body)
	for _, encoding := range encodings {
		r.Header.Add("Content-Encoding", encoding)
	}
	return r
}

func syncDecodeError(t *testing.T, r *http.Request, limit int64, status int, message string) (http.Header, error) {
	t.Helper()
	w := httptest.NewRecorder()
	w.Header().Set(RequestIDHeader, "sync-test")
	var v model.SyncRequest
	err := ReadJSONStripNUL(w, r, &v, limit)
	if err == nil {
		t.Fatal("accepted the body")
	}
	WriteDecodeError(w, err)
	var got model.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != status || got.Error == "" || (message != "" && got.Error != message) || got.RequestID != "sync-test" || got.Code != nil {
		t.Errorf("response: %d %s, want %d with %q and the request ID", w.Code, w.Body, status, message)
	}
	return w.Header(), err
}

func TestSyncBodyEncodings(t *testing.T) {
	// Bytes after the first value are ignored, even when they are not JSON.
	plain := []byte(`{"device_name":"Sample device","samples":[]} ignored`)
	zipped := gzipSyncBody(t, plain, gzip.DefaultCompression)
	want := model.SyncRequest{DeviceName: "Sample device", Samples: []model.Sample{}}
	for _, c := range []struct {
		name     string
		encoding []string
		body     []byte
	}{
		{"absent", nil, plain},
		{"empty", []string{""}, plain},
		{"identity", []string{"identity"}, plain},
		{"gzip", []string{"gzip"}, zipped},
		{"uppercase", []string{"GZIP"}, zipped},
		{"whitespace", []string{" gzip "}, zipped},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got model.SyncRequest
			r := syncBodyRequest(bytes.NewReader(c.body), c.encoding...)
			if err := ReadJSONStripNUL(httptest.NewRecorder(), r, &got, int64(max(len(plain), len(zipped)))); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("decoded %+v, want %+v", got, want)
			}
		})
	}
}

func TestSyncBodyMatchesStrictJSON(t *testing.T) {
	const at = "2026-12-08T11:00:00Z"
	const id = "5e0c0a5e-0000-4000-8000-0000000000aa"
	golden := fmt.Sprintf(`{
		"device_id": %[1]q, "device_name": "Test device", "app_version": "1.0", "os_version": "26.1",
		"samples": [{"type":"steps","start":%[2]q,"end":%[2]q,"value":1,"unit":"count","source":"test"}],
		"sleep": [{"start":%[2]q,"end":"2026-12-08T12:00:00Z","stage":"core","source":"test"}],
		"workouts": [{"id":%[1]q,"activity":"running","start":%[2]q,"end":"2026-12-08T12:00:00Z","source":"test","distance_m":120}],
		"deleted": [{"kind":"sleep","id":%[1]q}],
		"cursor": {"stream":"steps","sequence":2,"value":"test-anchor"}
	}`, id, at)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"golden", golden},
		{"null", `{"samples":null,"sleep":null,"workouts":null,"deleted":null}`},
		{"absent", `{"device_name":"test"}`},
		{"top level null", `null`},
		{"top level array", ` []`},
		{"top level string", ` "x"`},
		{"empty body", " \t\r\n"},
		{"empty", `{"samples":[],"sleep":[],"workouts":[],"deleted":[]}`},
		{"folded keys", `{"WORKOUTS":[{"ACTIVITY":"running"}],"DELETED":[{"KIND":"sleep"}]}`},
		{"Unicode fold", `{"WORKOUTſ":[{"activity":"running"}]}`},
		{"NUL in element", `{"workouts":[{"act\u0000ivity":"run\u0000ning"}],"deleted":[{"kind":"sl\u0000eep"}]}`},
		{"unknown sample field", `{"samples":[{"extra":true}]}`},
		{"unknown sleep field", `{"sleep":[{"extra":true}]}`},
		{"unknown workout field", `{"workouts":[{"extra":true}]}`},
		{"unknown deleted field", `{"deleted":[{"extra":true}]}`},
		{"unknown cursor field", `{"cursor":{"extra":true}}`},
		{"unknown envelope field", `{"extra":true}`},
		{"wrong array type", `{"workouts":{"activity":"running"},"deleted":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(strings.ReplaceAll(tc.body, `\u0000`, "")))
			dec.DisallowUnknownFields()
			var want model.SyncRequest
			wantErr := dec.Decode(&want)
			for encoding, wire := range map[string][]byte{
				"identity": []byte(tc.body),
				"gzip":     gzipSyncBody(t, []byte(tc.body), gzip.DefaultCompression),
			} {
				t.Run(encoding, func(t *testing.T) {
					r := syncBodyRequest(bytes.NewReader(wire), encoding)
					var got model.SyncRequest
					err := ReadJSONStripNUL(httptest.NewRecorder(), r, &got, MaxBodySync)
					if wantErr != nil {
						if err == nil || err.Error() != wantErr.Error() {
							t.Fatalf("decode error = %v, want %v", err, wantErr)
						}
					} else if err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("decoded %+v, error %v, want %+v", got, err, want)
					}
				})
			}
		})
	}
}

func TestSyncBodyRejectsDuplicateFields(t *testing.T) {
	for _, tc := range []struct {
		name, field, body string
	}{
		{"samples", "samples", `{"samples":[],"samples":[]}`},
		{"sleep", "sleep", `{"sleep":null,"sleep":[]}`},
		{"workouts", "workouts", `{"workouts":[{"activity":"running"}],"workouts":[]}`},
		{"deleted", "deleted", `{"deleted":[{}],"deleted":null}`},
		{"device_id", "device_id", `{"device_id":null,"device_id":null}`},
		{"cursor", "cursor", `{"cursor":{},"cursor":{}}`},
		{"folded", "samples", `{"samples":[],"Samples":[]}`},
		{"before reading value", "samples", `{"samples":[],"Samples":`},
		{"over-limit workouts", "workouts", `{"workouts":[` + strings.Repeat("{},", model.MaxWorkouts) + `{}],"workouts":[]}`},
		{"duplicate after overflow", "cursor", `{"cursor":{},"samples":[` + strings.Repeat("{},", model.MaxSamples) +
			`{"cursor":[{"samples":[]}]}],"sleep":[{}],"cursor":null}`},
	} {
		plain := []byte(tc.body)
		for encoding, wire := range map[string][]byte{
			"identity": plain,
			"gzip":     gzipSyncBody(t, plain, gzip.DefaultCompression),
		} {
			t.Run(tc.name+"/"+encoding, func(t *testing.T) {
				r := syncBodyRequest(bytes.NewReader(wire), encoding)
				want := fmt.Sprintf("bad json: json: duplicate field %q", tc.field)
				_, err := syncDecodeError(t, r, MaxBodySync, http.StatusBadRequest, want)
				var limitErr *SyncRecordLimitError
				if errors.As(err, &limitErr) {
					t.Fatalf("duplicate field returned a record limit error: %v", err)
				}
			})
		}
	}
}

func TestSyncBodyAcceptsEveryJSONField(t *testing.T) {
	requestType := reflect.TypeFor[model.SyncRequest]()
	for i := 0; i < requestType.NumField(); i++ {
		field := requestType.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		value, err := json.Marshal(reflect.Zero(field.Type).Interface())
		if err != nil {
			t.Fatal(err)
		}
		folded := strings.ToUpper(name)
		if folded == name {
			folded = strings.ToLower(name)
		}
		for _, key := range []string{name, folded} {
			t.Run(key, func(t *testing.T) {
				body := fmt.Sprintf(`{%q:%s}`, key, value)
				r := syncBodyRequest(strings.NewReader(body))
				var got model.SyncRequest
				if err := ReadJSONStripNUL(httptest.NewRecorder(), r, &got, MaxBodySync); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestSyncBodyRejectsUnknownFields(t *testing.T) {
	for _, field := range []string{"envelope", "workouts", "deleted", "samples"} {
		t.Run(field, func(t *testing.T) {
			body := `{"extra":true}`
			if field != "envelope" {
				body = fmt.Sprintf(`{%q:[%s]}`, field, body)
			}
			dec := json.NewDecoder(strings.NewReader(body))
			dec.DisallowUnknownFields()
			err := dec.Decode(&model.SyncRequest{})
			if err == nil {
				t.Fatal("strict JSON decoder accepted the unknown field")
			}
			r := syncBodyRequest(strings.NewReader(body))
			syncDecodeError(t, r, MaxBodySync, http.StatusBadRequest, "bad json: "+err.Error())
		})
	}
}

func TestSyncBodyInvalidJSONIsBadRequest(t *testing.T) {
	for _, tc := range []struct {
		name, body string
	}{
		{"wrong element type", `{"workouts":[{"activity":true}]}`},
		{"malformed object", `{"device_name":"test", []}`},
		{"malformed array", `{"workouts":[{},]}`},
		{"truncated array", `{"deleted":[{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The token walk and whole-value decoder can word these errors
			// differently. Both encodings must still return a JSON 400.
			syncDecodeError(t, syncBodyRequest(strings.NewReader(tc.body)), MaxBodySync, http.StatusBadRequest, "")
			zipped := gzipSyncBody(t, []byte(tc.body), gzip.DefaultCompression)
			syncDecodeError(t, syncBodyRequest(bytes.NewReader(zipped), "gzip"), MaxBodySync, http.StatusBadRequest, "")
		})
	}
}

func TestSyncBodyDanglingCommaAtLimit(t *testing.T) {
	plain := []byte(`{"workouts":[` + strings.Repeat("{},", model.MaxWorkouts) + `]}`)
	for encoding, wire := range map[string][]byte{
		"identity": plain,
		"gzip":     gzipSyncBody(t, plain, gzip.DefaultCompression),
	} {
		t.Run(encoding, func(t *testing.T) {
			r := syncBodyRequest(bytes.NewReader(wire), encoding)
			var got model.SyncRequest
			err := ReadJSONStripNUL(httptest.NewRecorder(), r, &got, MaxBodySync)
			var limitErr *SyncRecordLimitError
			if !errors.As(err, &limitErr) || limitErr.Field != "workouts" || limitErr.Limit != model.MaxWorkouts {
				t.Fatalf("got %v, want the workouts record limit error", err)
			}
		})
	}
}

func TestSyncBodyAllocations(t *testing.T) {
	// Pad the samples array with whitespace to isolate buffering costs from
	// string allocation. Stay just below 8 MiB to avoid a decoder growth step.
	record := strings.Repeat(" ", 2048) + `{"type":"steps","start":"2026-12-08T11:00:00Z","end":"2026-12-08T11:00:00Z","value":1,"unit":"count","source":"test"}`
	const target = (8 << 20) - (64 << 10)
	count := target / (len(record) + 1)
	body := `{"device_id":"5e0c0a5e-0000-4000-8000-0000000000aa","samples":[` + strings.Repeat(record+",", count-1) + record + "]}"
	r := syncBodyRequest(strings.NewReader(body))
	w := httptest.NewRecorder()
	var got model.SyncRequest
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	err := ReadJSONStripNUL(w, r, &got, MaxBodySync)
	runtime.ReadMemStats(&after)
	if err != nil || len(got.Samples) != count {
		t.Fatalf("decoded %d samples, error %v, want %d samples", len(got.Samples), err, count)
	}
	// Allow for decoder buffer growth, slice growth and the decoded samples.
	bound := uint64(5*len(body)/2) + uint64(count)*uint64(reflect.TypeFor[model.Sample]().Size())
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("%d body bytes, %d allocated bytes, bound %d", len(body), allocated, bound)
	if allocated >= bound {
		t.Errorf("allocated %d bytes, want less than %d", allocated, bound)
	}
}

func TestSyncBodyRecordLimitsAcceptBoundary(t *testing.T) {
	page := model.SyncRequest{
		DeviceID: uuid.New(), Samples: make([]model.Sample, model.MaxSamples), Sleep: make([]model.SleepSegment, model.MaxSleep),
		Workouts: make([]model.Workout, model.MaxWorkouts), Deleted: make([]model.DeletedRecord, model.MaxDeleted),
	}
	at := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	bundle := "com.example.health"
	for i := range page.Samples {
		id := uuid.UUID{6: 0x40, 8: 0x80, 14: byte(i >> 8), 15: byte(i)}
		start := at.Add(time.Duration(i) * time.Second)
		page.Samples[i] = model.Sample{
			Type: model.SampleHeartRate, Start: start, End: start, Value: 72, Unit: "bpm", Source: "Test device",
			ID: &id, SourceBundleID: &bundle, WasUserEntered: true,
		}
	}
	for i := range page.Sleep {
		id := uuid.UUID{6: 0x40, 8: 0x80, 13: 1, 14: byte(i >> 8), 15: byte(i)}
		start := at.Add(time.Duration(i) * 5 * time.Minute)
		page.Sleep[i] = model.SleepSegment{
			Start: start, End: start.Add(5 * time.Minute), Stage: model.SleepCore, Source: "Test device",
			ID: &id, SourceBundleID: &bundle,
		}
	}
	plain, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	var want model.SyncRequest
	if err := dec.Decode(&want); err != nil {
		t.Fatal(err)
	}
	for encoding, wire := range map[string][]byte{
		"identity": plain,
		"gzip":     gzipSyncBody(t, plain, gzip.DefaultCompression),
	} {
		t.Run(encoding, func(t *testing.T) {
			r := syncBodyRequest(bytes.NewReader(wire), encoding)
			var got model.SyncRequest
			if err := ReadJSONStripNUL(httptest.NewRecorder(), r, &got, MaxBodySync); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("boundary page differs from strict JSON: decoded %d samples, %d sleep segments, %d workouts, %d deletions",
					len(got.Samples), len(got.Sleep), len(got.Workouts), len(got.Deleted))
			}
		})
	}
}

func TestSyncBodySampleAndSleepLimitAllocations(t *testing.T) {
	for _, tc := range []struct {
		field string
		limit int
		size  uintptr
	}{
		{"samples", model.MaxSamples, reflect.TypeFor[model.Sample]().Size()},
		{"sleep", model.MaxSleep, reflect.TypeFor[model.SleepSegment]().Size()},
	} {
		justOverLimit := tc.limit + 1
		for _, n := range []int{justOverLimit, 16 * tc.limit} {
			plain := []byte(fmt.Sprintf(`{%q:[%s{}]}`, tc.field, strings.Repeat("{},", n-1)))
			for encoding, wire := range map[string][]byte{
				"identity": plain,
				"gzip":     gzipSyncBody(t, plain, gzip.DefaultCompression),
			} {
				t.Run(fmt.Sprintf("%s/%d/%s", tc.field, n, encoding), func(t *testing.T) {
					r := syncBodyRequest(bytes.NewReader(wire), encoding)
					w := httptest.NewRecorder()
					var got model.SyncRequest
					var before, after runtime.MemStats
					runtime.GC()
					runtime.ReadMemStats(&before)
					err := ReadJSONStripNUL(w, r, &got, MaxBodySync)
					runtime.ReadMemStats(&after)
					var limitErr *SyncRecordLimitError
					if !errors.As(err, &limitErr) || limitErr.Field != tc.field || limitErr.Limit != tc.limit {
						t.Fatalf("got %v, want the %s limit error for %d records", err, tc.field, tc.limit)
					}
					// Allow slice growth and decoder overhead, with the same bound at
					// one over the limit and far beyond it. The large input's full
					// slice alone would cost twice this bound.
					bound := 8 * uint64(tc.limit) * uint64(tc.size)
					allocated := after.TotalAlloc - before.TotalAlloc
					// The race runtime allocates per decoded value. The gate's plain
					// go test ./... checks the bound when discarding excess records.
					if raceEnabled && n > justOverLimit {
						t.Logf("allocated %d bytes with race instrumentation", allocated)
					} else if allocated >= bound {
						t.Errorf("allocated %d bytes, want less than %d", allocated, bound)
					}
				})
			}
		}
	}
}

type syncUnreadBody struct{ t *testing.T }

func (b syncUnreadBody) Read([]byte) (int, error) {
	b.t.Fatal("read a body with unsupported encoding")
	return 0, io.EOF
}

func TestSyncBodyRejectsUnsupportedEncodings(t *testing.T) {
	for _, encodings := range [][]string{{"br"}, {"deflate"}, {"x-gzip"}, {"gzip, gzip"}, {"gzip", "gzip"}} {
		t.Run(strings.Join(encodings, "/"), func(t *testing.T) {
			r := syncBodyRequest(syncUnreadBody{t}, encodings...)
			h, _ := syncDecodeError(t, r, MaxBodySync, http.StatusUnsupportedMediaType, "unsupported content encoding")
			if h.Get("Accept-Encoding") != "gzip" {
				t.Errorf("Accept-Encoding = %q, want gzip", h.Get("Accept-Encoding"))
			}
		})
	}
}

func TestSyncBodyDecodedLimit(t *testing.T) {
	for _, limit := range []int{1024, MaxBodySync} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			// A complete JSON value before the zero bytes makes the drain hit the limit.
			plain := make([]byte, limit+1)
			copy(plain, "{}")
			zipped := gzipSyncBody(t, plain, gzip.BestCompression)
			if len(zipped) >= limit/4 {
				t.Fatalf("test needs a small wire body, got %d bytes", len(zipped))
			}
			r := syncBodyRequest(bytes.NewReader(zipped), "gzip")
			syncDecodeError(t, r, int64(limit), http.StatusRequestEntityTooLarge, fmt.Sprintf("request body over %d bytes", limit))
		})
	}
}

func TestSyncBodyDecodedLimitReadsAtMostOneExtraByte(t *testing.T) {
	const limit = 1024
	zipped := gzipSyncBody(t, make([]byte, 8*limit), gzip.BestCompression)
	z, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	decoded := &syncByteCounter{r: z}
	body := limitGzipBody(httptest.NewRecorder(), io.NopCloser(decoded), limit)
	n, err := io.Copy(io.Discard, body)
	var tooLarge *http.MaxBytesError
	if n != limit || !errors.As(err, &tooLarge) || tooLarge.Limit != limit || decoded.n != limit+1 {
		t.Errorf("returned %d bytes and %v after reading %d bytes, want %d followed by a size error", n, err, decoded.n, limit)
	}
}

func TestSyncBodyWireLimit(t *testing.T) {
	plain := []byte(`{}` + strings.Repeat(" ", 40))
	zipped := gzipSyncBody(t, plain, gzip.NoCompression)
	limit := int64(len(zipped) - 1)
	if int64(len(plain)) >= limit {
		t.Fatal("test must exceed only the wire limit")
	}
	r := syncBodyRequest(bytes.NewReader(zipped), "gzip")
	syncDecodeError(t, r, limit, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body over %d bytes", limit))

	r = syncBodyRequest(bytes.NewReader(plain))
	limit = int64(len(plain) - 1)
	syncDecodeError(t, r, limit, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body over %d bytes", limit))
}

func TestSyncBodyCorruptGzip(t *testing.T) {
	good := gzipSyncBody(t, []byte("{}"), gzip.DefaultCompression)
	crc := bytes.Clone(good)
	crc[len(crc)-8] ^= 1
	size := bytes.Clone(good)
	size[len(size)-4] ^= 1
	flate := bytes.Clone(good)
	flate[10] |= 0x06 // reserved deflate block type
	for _, c := range []struct {
		name    string
		body    []byte
		message string
	}{
		{"header", []byte("invalid gzip"), "gzip: invalid header"},
		{"truncated", good[:len(good)-1], "unexpected EOF"},
		{"flate", flate, "flate: corrupt input before offset 1"},
		{"crc", crc, "gzip: invalid checksum"},
		{"size", size, "gzip: invalid checksum"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := syncBodyRequest(bytes.NewReader(c.body), "gzip")
			syncDecodeError(t, r, MaxBodySync, http.StatusBadRequest, "bad gzip body: "+c.message)
		})
	}
}

func TestSyncBodyGzipStripsNUL(t *testing.T) {
	plain := []byte(`{"device_\u0000name":"Sample\u0000 device"}`)
	r := syncBodyRequest(bytes.NewReader(gzipSyncBody(t, plain, gzip.DefaultCompression)), "gzip")
	var got model.SyncRequest
	if err := ReadJSONStripNUL(httptest.NewRecorder(), r, &got, MaxBodySync); err != nil || got.DeviceName != "Sample device" {
		t.Errorf("decoded device name %q, error %v", got.DeviceName, err)
	}
}

func TestSyncBodyMetrics(t *testing.T) {
	const route = "POST /v1/wearables/healthkit/sync"
	plain := []byte("{}more bytes after JSON")
	zipped := gzipSyncBody(t, plain, gzip.DefaultCompression)
	for encoding, wire := range map[string][]byte{"identity": plain, "gzip": zipped} {
		t.Run(encoding, func(t *testing.T) {
			count := metrics.SyncBodies.WithLabelValues(route, encoding)
			wireBytes := metrics.SyncBodyBytes.WithLabelValues(route, encoding, "wire").(prometheus.Histogram)
			decodedBytes := metrics.SyncBodyBytes.WithLabelValues(route, encoding, "decoded").(prometheus.Histogram)
			t.Cleanup(func() {
				metrics.SyncBodies.DeleteLabelValues(route, encoding)
				metrics.SyncBodyBytes.DeleteLabelValues(route, encoding, "wire")
				metrics.SyncBodyBytes.DeleteLabelValues(route, encoding, "decoded")
			})
			before := testutil.ToFloat64(count)
			read := func(limit int64) error {
				r := syncBodyRequest(bytes.NewReader(wire), encoding)
				r = r.WithContext(logx.WithFields(r.Context(), &logx.Fields{Route: route}))
				return ReadJSONStripNUL(httptest.NewRecorder(), r, &model.SyncRequest{}, limit)
			}
			if err := read(MaxBodySync); err != nil {
				t.Fatal(err)
			}
			if err := read(1); err == nil {
				t.Fatal("oversized body succeeded")
			}
			if got := testutil.ToFloat64(count) - before; got != 1 {
				t.Errorf("counted %v bodies, want 1", got)
			}
			for _, c := range []struct {
				name string
				hist prometheus.Histogram
				want int
			}{{"wire", wireBytes, len(wire)}, {"decoded", decodedBytes, len(plain)}} {
				var m dto.Metric
				if err := c.hist.Write(&m); err != nil {
					t.Fatal(err)
				}
				if h := m.GetHistogram(); h.GetSampleCount() != 1 || h.GetSampleSum() != float64(c.want) {
					t.Errorf("%s: %d observations totaling %v bytes, want 1 observation of %d", c.name, h.GetSampleCount(), h.GetSampleSum(), c.want)
				}
			}
		})
	}
}
