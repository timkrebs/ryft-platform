//go:build go1.27

package garmin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Use the in-memory HTTP network, including in sandboxes without loopback.
func testServer(t *testing.T, h http.Handler) *httptest.Server {
	srv := httptest.NewTestServer(t, h)
	srv.Client() // starts the server and sets URL
	return srv
}
