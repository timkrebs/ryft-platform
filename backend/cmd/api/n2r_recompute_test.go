package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestParseN2RRecomputeDays(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want int
		ok   bool
	}{
		{"default", nil, 60, true},
		{"minimum (the tuning lookback and today)", []string{"-days", "30"}, 30, true},
		{"shorter than the tuning lookback", []string{"-days", "29"}, 0, false},
		{"maximum", []string{"-days=120"}, 120, true},
		{"zero", []string{"-days", "0"}, 0, false},
		{"negative", []string{"-days=-1"}, 0, false},
		{"over maximum", []string{"-days", "121"}, 0, false},
		{"malformed", []string{"-days", "today"}, 0, false},
		{"missing", []string{"-days"}, 0, false},
		{"unknown flag", []string{"-from"}, 0, false},
		{"unexpected argument", []string{"60"}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseN2RRecomputeDays(tc.args, io.Discard)
			if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
				t.Fatalf("got %d, %v, want %d, success=%t", got, err, tc.want, tc.ok)
			}
		})
	}
}

func TestN2RRecomputeRefreshesRolloutBetweenAccounts(t *testing.T) {
	for _, tc := range []struct {
		name         string
		enableSecond bool
		wantAccounts int
	}{{"clear allow-list", false, 1}, {"extend allow-list", true, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			rig := newNutritionRig(t, useNutritionPilotPolicy)
			users := []uuid.UUID{rig.account(), rig.account()}
			set := func(ids []uuid.UUID) {
				t.Helper()
				if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: ids}); err != nil {
					t.Fatal(err)
				}
			}
			before, after := users, []uuid.UUID(nil)
			if tc.enableSecond {
				before, after = users[:1], users
			}
			set(before)
			for _, user := range users {
				if _, err := rig.pool.Exec(ctx, `INSERT INTO nutrition.n2r_profiles(user_id,body_mass_kg,sex,calibrated_half_life_h)
                    VALUES($1,70,'unspecified',6)`, user); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now()
			result := sweepN2R(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), users, func(ctx context.Context, user uuid.UUID) (int, bool, bool, error) {
				n, enrolled, eligible, err := rig.st.RecomputeN2RNights(ctx, user, 30, now, rig.policy)
				if user == users[0] {
					set(after)
				}
				return n, enrolled, eligible, err
			})
			if result.accounts != tc.wantAccounts || result.failed != 0 || result.noConsent != 0 {
				t.Fatalf("sweep counts: %+v", result)
			}
			for i, user := range users {
				var half *float64
				if err := rig.pool.QueryRow(ctx, `SELECT calibrated_half_life_h FROM nutrition.n2r_profiles WHERE user_id=$1`, user).Scan(&half); err != nil {
					t.Fatal(err)
				}
				excluded := i == 1 && !tc.enableSecond
				if excluded && (half == nil || *half != 6) || !excluded && half != nil {
					t.Fatalf("unexpected calibration after rebuilding account %d (excluded=%t)", i, excluded)
				}
			}
		})
	}
}
