package notify

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/timkrebs/ryft/internal/apns"
	"github.com/timkrebs/ryft/internal/logx"
)

const (
	// ProbeToken is the device token the auth probe sends to: 64 hex zeros, a token no device has. APNs checks
	// the provider token before the device token, so its answer tells whether the key works without reaching a
	// device. It is never read from the store.
	ProbeToken = "0000000000000000000000000000000000000000000000000000000000000000"
	// ProbeCategory is the category the probe's "apns refused" line carries.
	ProbeCategory = "auth_probe"
	// ProbeEvery is the least time between two probes of one instance.
	ProbeEvery = time.Hour
	// probeTimeout bounds one environment's request.
	probeTimeout = 10 * time.Second
)

// probePayload is a silent push, the smallest one APNs accepts for a background push type.
var probePayload = []byte(`{"aps":{"content-available":1}}`)

// probeState is the hourly gate of the auth probe.
type probeState struct {
	mu      sync.Mutex
	last    time.Time      // when the last probe started; zero before the first
	startup sync.WaitGroup // the probe StartAPNsAuthProbe runs in the background
}

// claimProbe says whether a probe may start now and, if so, counts it as started and returns when.
func (s *Service) claimProbe() (at time.Time, ok bool) {
	s.probe.mu.Lock()
	defer s.probe.mu.Unlock()
	now := s.Now()
	if !s.probe.last.IsZero() && now.Sub(s.probe.last) < ProbeEvery {
		return time.Time{}, false
	}
	s.probe.last = now
	return now, true
}

// reopenProbe gives back the hour claimed at at, if no later claim replaced it.
func (s *Service) reopenProbe(at time.Time) {
	s.probe.mu.Lock()
	defer s.probe.mu.Unlock()
	if s.probe.last.Equal(at) {
		s.probe.last = time.Time{}
	}
}

// probeClaimed probes both environments for the claim made at at. When no environment gave a conclusive
// answer (every result unknown) the hour is not used up: the next tick probes again.
func (s *Service) probeClaimed(ctx context.Context, at time.Time) {
	if !s.probeAPNs(ctx) {
		s.reopenProbe(at)
	}
}

// StartAPNsAuthProbe probes both environments in the background, so startup never waits on Apple. It
// counts as the first probe of the hour. It does nothing without APNs.
func (s *Service) StartAPNsAuthProbe() {
	if s.apns == nil {
		return
	}
	at, ok := s.claimProbe()
	if !ok {
		return
	}
	s.probe.startup.Add(1)
	go func() {
		defer s.probe.startup.Done()
		s.probeClaimed(context.Background(), at)
	}()
}

// CheckAPNsAuth is the tick's step: it probes unless this instance probed within ProbeEvery, where a probe
// that learned nothing (every environment unknown) does not count. It never fails the tick; the "apns auth"
// lines are the signal. A probe still running from start-up is waited for, so the tick's request keeps its
// CPU until the answers are logged.
func (s *Service) CheckAPNsAuth(ctx context.Context) error {
	// A tick whose budget ran out probes at the next tick, not an hour later.
	if s.apns != nil && ctx.Err() == nil {
		s.probe.startup.Wait()
		if at, ok := s.claimProbe(); ok {
			s.probeClaimed(ctx, at)
		}
	}
	return nil
}

// probeAPNs sends one background push per environment to ProbeToken and logs what the answer says about our
// key. It touches no store and no per-device metric: those count real devices' requests. It reports whether
// any environment gave a conclusive answer (ok or refused).
func (s *Service) probeAPNs(ctx context.Context) (learned bool) {
	ctx = logx.WithoutFields(ctx)
	envs := []string{apns.Sandbox, apns.Production}
	results := make([]apns.Auth, len(envs))
	var wg sync.WaitGroup
	for i, env := range envs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = s.probeEnv(ctx, env)
		}()
	}
	wg.Wait()
	for _, r := range results {
		learned = learned || r != apns.AuthUnknown
	}
	return learned
}

func (s *Service) probeEnv(ctx context.Context, env string) apns.Auth {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	res, err := s.apns.Send(ctx, apns.Notification{Token: ProbeToken, Env: env, PushType: apns.PushBackground,
		Payload: probePayload, Expiration: apns.Immediately})
	auth := apns.AuthOf(res, err)
	// No answer: status 0 and no reason (the transport's error text stays out of the line).
	answer := []any{"env", env, "status", res.Status}
	if res.Reason != "" {
		answer = append(answer, "reason", res.Reason)
	}
	level := slog.LevelWarn
	switch auth {
	case apns.AuthOK:
		level = slog.LevelInfo
	case apns.AuthRefused:
		level = slog.LevelError
	}
	s.Log.Log(ctx, level, "apns auth", append(slices.Clone(answer), "result", string(auth))...)
	if auth == apns.AuthRefused {
		// The line ryft_apns_refusals counts and policy 7 alerts on; no device on it.
		s.Log.WarnContext(ctx, "apns refused", append([]any{"category", ProbeCategory}, answer...)...)
	}
	return auth
}
