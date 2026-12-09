package notify

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/model"
)

func TestGuardrailWithdrawalDuringAPNsPreparation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		attempt   int32
		wantPosts int32
	}{
		{"send", 1, 0},
		{"resend", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
			svc, st, _ := quietNightRig(&now)
			var posts atomic.Int32
			client := testGuardrailAPNs(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if posts.Add(1) == 1 && tc.attempt == 2 {
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"reason":"ExpiredProviderToken"}`)
				}
			}))
			svc.apns = client
			var attempts atomic.Int32
			ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
				GetConn: func(string) {
					if attempts.Add(1) == tc.attempt {
						st.user.Consent = nil
					}
				},
			})
			all, err := st.Flags(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.guardrailDelivery(ctx, model.ScoredEvent{UserID: st.user.ID, Day: "2027-01-18"}, all); err != nil {
				t.Fatal(err)
			}
			if attempts.Load() != tc.attempt || posts.Load() != tc.wantPosts {
				t.Fatalf("connection attempts %d, requests received %d, want %d and %d",
					attempts.Load(), posts.Load(), tc.attempt, tc.wantPosts)
			}
		})
	}
}

func TestGuardrailReleasesGrantAfterWriteBeforeAPNsResponse(t *testing.T) {
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	svc, st, _ := quietNightRig(&now)
	lock := &recordedGuardrailPermit{coachPushData: st, acquired: make(chan struct{}), released: make(chan struct{})}
	svc.CoachStore = lock
	svc.apns = testGuardrailAPNs(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-lock.acquired:
		default:
			t.Error("APNs received a request without the grant lock")
		}
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-lock.released:
		case <-time.After(time.Second):
			t.Error("grant lock was held while waiting for the APNs response")
		}
		w.WriteHeader(http.StatusOK)
	}))
	all, err := st.Flags(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.guardrailDelivery(t.Context(), model.ScoredEvent{UserID: st.user.ID, Day: "2027-01-18"}, all); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lock.released:
	default:
		t.Fatal("the guardrail never obtained and released the grant lock")
	}
}

type recordedGuardrailPermit struct {
	*coachPushData
	acquired, released chan struct{}
}

func (s *recordedGuardrailPermit) LockHealthGrant(ctx context.Context, user uuid.UUID, grant *model.Consent) (func(), error) {
	release, err := s.coachPushData.LockHealthGrant(ctx, user, grant)
	if err != nil {
		return nil, err
	}
	close(s.acquired)
	return func() {
		release()
		close(s.released)
	}, nil
}

func testGuardrailAPNs(t *testing.T, handler http.Handler) *apns.Client {
	t.Helper()
	listener := &pushPipeListener{incoming: make(chan net.Conn), closed: make(chan struct{})}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	transport := server.Client().Transport.(*http.Transport)
	transport.DialContext = listener.dial
	server.Client().Timeout = 2 * time.Second
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	client, err := apns.New(apns.Config{KeyID: "ABCDE12345", TeamID: "TEAMID1234", Topic: "test",
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		URLs:       map[string]string{apns.Sandbox: server.URL, apns.Production: server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// pushPipeListener runs the real TLS and HTTP/2 transport without opening a socket.
type pushPipeListener struct {
	incoming chan net.Conn
	closed   chan struct{}
	once     sync.Once
}

func (l *pushPipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.incoming:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pushPipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pushPipeListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

func (l *pushPipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.incoming <- server:
		return client, nil
	case <-ctx.Done():
		_ = client.Close()
		_ = server.Close()
		return nil, ctx.Err()
	}
}
