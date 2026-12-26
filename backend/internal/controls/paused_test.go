package controls

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// The workers' read (D469): the scope or all pauses it; no reader, no row, another scope and an unknown scope do
// not (review class 7); a failed or slow read is paused with the error, never open (review class 6).
func TestPausedForWorkers(t *testing.T) {
	rows := func(scopes ...string) Pauses {
		return func(context.Context) ([]model.AdminMaintenancePause, error) {
			out := []model.AdminMaintenancePause{}
			for _, s := range scopes {
				out = append(out, model.AdminMaintenancePause{Scope: s, RetryAfterSec: 60})
			}
			return out, nil
		}
	}
	for _, tc := range []struct {
		name    string
		read    Pauses
		paused  bool
		wantErr bool
	}{
		{"no reader", nil, false, false},
		{"no row", rows(), false, false},
		{"another scope", rows(model.ScopeSync, model.ScopePush), false, false},
		{"its scope", rows(model.ScopeScoring), true, false},
		{"all", rows(model.ScopeAll), true, false},
		{"failed read", func(context.Context) ([]model.AdminMaintenancePause, error) { return nil, errors.New("db down") }, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paused, err := Paused(t.Context(), tc.read, model.ScopeScoring)
			if paused != tc.paused || (err != nil) != tc.wantErr {
				t.Fatalf("paused %v err %v", paused, err)
			}
		})
	}
	slow := func(ctx context.Context) ([]model.AdminMaintenancePause, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Minute):
			return nil, nil
		}
	}
	start := time.Now()
	if paused, err := Paused(t.Context(), slow, model.ScopePush); !paused || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Fatalf("a slow read: paused %v err %v after %v", paused, err, time.Since(start))
	}
	if Cause(nil) != CausePaused || Cause(errors.New("x")) != CauseUnknown {
		t.Fatal("Cause")
	}
}
