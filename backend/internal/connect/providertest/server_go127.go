//go:build go1.27

package providertest

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Server runs the provider on the in-memory HTTP network, including in sandboxes without loopback.
func Server(t *testing.T, h http.Handler) *httptest.Server {
	srv := httptest.NewTestServer(t, h)
	srv.Client() // starts the server and sets URL
	return srv
}
