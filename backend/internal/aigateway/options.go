package aigateway

import (
	"context"
	"crypto/tls"
	"net"
	"time"
)

// Option configures a gateway test seam.
type Option func(*Gateway)

// WithDialer replaces the TLS dial with an already connected test connection (tests only).
func WithDialer(dial func(context.Context) (net.Conn, error)) Option {
	return func(g *Gateway) {
		g.dial = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }
	}
}

// WithTLSConfig supplies TLS settings such as the fake provider's roots (tests only).
func WithTLSConfig(cfg *tls.Config) Option {
	return func(g *Gateway) { g.tls = cfg }
}

// WithHost overrides the provider address with a loopback host and port (tests only).
func WithHost(host string) Option {
	return func(g *Gateway) { g.host = host }
}

// WithTokenSource replaces the Vertex metadata token source (tests only).
func WithTokenSource(token func(context.Context) (string, error)) Option {
	return func(g *Gateway) { g.token = token }
}

// WithClock replaces the clock used to measure exchange latency (tests only).
func WithClock(now func() time.Time) Option {
	return func(g *Gateway) { g.now = now }
}

// WithTimeout replaces the model timeout while keeping the write bound (tests only).
func WithTimeout(timeout time.Duration) Option {
	return func(g *Gateway) { g.timeout = timeout }
}
