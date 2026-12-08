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
	"strings"
	"testing"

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

func syncDecodeError(t *testing.T, r *http.Request, limit int64, status int, message string) http.Header {
	t.Helper()
	w := httptest.NewRecorder()
	w.Header().Set(RequestIDHeader, "sync-test")
	var v struct{}
	err := ReadJSONStripNUL(w, r, &v, limit)
	if err == nil {
		t.Fatal("accepted the body")
	}
	WriteDecodeError(w, err)
	var got model.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != status || got.Error != message || got.RequestID != "sync-test" || got.Code != nil {
		t.Errorf("response: %d %s, want %d with %q and the request ID", w.Code, w.Body, status, message)
	}
	return w.Header()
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

type syncUnreadBody struct{ t *testing.T }

func (b syncUnreadBody) Read([]byte) (int, error) {
	b.t.Fatal("read a body with unsupported encoding")
	return 0, io.EOF
}

func TestSyncBodyRejectsUnsupportedEncodings(t *testing.T) {
	for _, encodings := range [][]string{{"br"}, {"deflate"}, {"x-gzip"}, {"gzip, gzip"}, {"gzip", "gzip"}} {
		t.Run(strings.Join(encodings, "/"), func(t *testing.T) {
			r := syncBodyRequest(syncUnreadBody{t}, encodings...)
			h := syncDecodeError(t, r, MaxBodySync, http.StatusUnsupportedMediaType, "unsupported content encoding")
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
				return ReadJSONStripNUL(httptest.NewRecorder(), r, &struct{}{}, limit)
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
