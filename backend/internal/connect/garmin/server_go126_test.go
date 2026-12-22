//go:build !go1.27

package garmin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Go 1.26, the module minimum, has only the loopback server.
func testServer(t *testing.T, h http.Handler) *httptest.Server {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}
