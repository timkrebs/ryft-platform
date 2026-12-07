package aigatewaytest

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

// RecordedResponse scripts one fake provider response. A zero status means 200.
type RecordedResponse struct {
	Status   int
	Body     []byte
	Delay    time.Duration
	Drop     bool
	Received chan struct{}   // Closed once the recorder has read the complete request.
	Hold     <-chan struct{} // If present, release the response by closing this channel.
}

// RecordedRequest holds a request received by the fake provider.
type RecordedRequest struct {
	Method, Path string
	Header       http.Header
	Body         []byte
}

// Recorder is a race-safe TLS fake provider for tests only.
type Recorder struct {
	server    *httptest.Server
	responses []RecordedResponse
	closed    chan struct{}
	closeOnce sync.Once

	mu       sync.Mutex
	requests []RecordedRequest
}

// NewRecorder starts a test TLS provider that consumes the scripted responses
// in arrival order. Requests beyond the script receive HTTP 500.
func NewRecorder(responses ...RecordedResponse) *Recorder {
	r := &Recorder{responses: make([]RecordedResponse, len(responses)), closed: make(chan struct{})}
	for i, response := range responses {
		response.Body = bytes.Clone(response.Body)
		r.responses[i] = response
	}
	r.server = httptest.NewTLSServer(http.HandlerFunc(r.serve))
	return r
}

// Endpoint returns the recorder's address and TLS trust configuration.
func (r *Recorder) Endpoint() (string, *tls.Config) {
	roots := x509.NewCertPool()
	roots.AddCert(r.server.Certificate())
	return r.server.Listener.Addr().String(), &tls.Config{RootCAs: roots}
}

// Count returns the number of complete requests received.
func (r *Recorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

// Requests returns a copy of the complete requests received.
func (r *Recorder) Requests() []RecordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]RecordedRequest, len(r.requests))
	for i, req := range r.requests {
		out[i] = RecordedRequest{Method: req.Method, Path: req.Path, Header: req.Header.Clone(), Body: bytes.Clone(req.Body)}
	}
	return out
}

// Close shuts down the fake provider.
func (r *Recorder) Close() {
	r.closeOnce.Do(func() {
		close(r.closed)
		r.server.Close()
	})
}

func (r *Recorder) serve(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return
	}
	r.mu.Lock()
	index := len(r.requests)
	r.requests = append(r.requests, RecordedRequest{Method: req.Method, Path: req.URL.RequestURI(), Header: req.Header.Clone(), Body: body})
	r.mu.Unlock()

	if index >= len(r.responses) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	response := r.responses[index]
	if response.Received != nil {
		close(response.Received)
	}
	if response.Hold != nil {
		select {
		case <-response.Hold:
		case <-req.Context().Done():
			return
		case <-r.closed:
			return
		}
	}
	if response.Delay > 0 {
		timer := time.NewTimer(response.Delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-req.Context().Done():
			return
		}
	}
	if response.Drop {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = conn.Close()
		}
		return
	}
	status := response.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(response.Body)
}
