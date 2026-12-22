//go:build !go1.27

package providertest

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Server runs the provider on loopback on Go 1.26, the module minimum.
func Server(t *testing.T, h http.Handler) *httptest.Server {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}
