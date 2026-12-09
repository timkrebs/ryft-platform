package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
)

// captureDefaultLog swaps the process's default logger for a JSON one that writes to the returned buffer and
// restores the logger and the log package's output afterwards. The default logger is process-wide: no test in this
// package calls t.Parallel, so nothing else logs while one of these runs.
func captureDefaultLog(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev, output, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	return buf
}

// A failed brief read logs what failed (the operation and one class from a closed set), never the error's text:
// a Postgres message can quote the stored value it rejected, and the brief reads health values (D361).
func TestCoachBriefUnavailableLogsNoErrorText(t *testing.T) {
	sentinel := "sentinel-" + uuid.NewString()
	database := func(code string) *pgconn.PgError {
		return &pgconn.PgError{Severity: "ERROR", Code: code, Message: `invalid input syntax for type numeric: "` + sentinel + `"`,
			Detail: sentinel, Hint: sentinel, Where: sentinel, SchemaName: sentinel, TableName: sentinel, ColumnName: sentinel,
			DataTypeName: sentinel, ConstraintName: sentinel}
	}
	for _, tt := range []struct {
		name       string
		err        error
		key, value string
	}{
		{"database error", fmt.Errorf("read yesterday: %w", database("22P02")), "sqlstate", "22P02"},
		{"database error with a code of another shape", database("22p02"), "class", "other"},
		{"plain error", errors.New(sentinel), "class", "other"},
		{"timeout", fmt.Errorf("%s: %w", sentinel, context.DeadlineExceeded), "class", "timeout"},
		{"canceled", fmt.Errorf("%s: %w", sentinel, context.Canceled), "class", "canceled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDefaultLog(t)
			w := httptest.NewRecorder()
			coachBriefUnavailable(w, httptest.NewRequest(http.MethodGet, coachBriefPath, nil), tt.err)
			if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "5" {
				t.Fatalf("answer: %d %v", w.Code, w.Header())
			}
			if strings.Contains(w.Body.String(), sentinel) || strings.Contains(logs.String(), sentinel) {
				t.Fatalf("the error's text reached the body or the log:\n%s\n%s", w.Body, logs)
			}
			var line map[string]any
			if err := json.Unmarshal([]byte(logs.String()), &line); err != nil {
				t.Fatalf("one log line expected: %v: %s", err, logs)
			}
			for key := range line {
				switch key {
				case "time", "level", "msg", "op", tt.key:
				default:
					t.Fatalf("log attribute %q: %s", key, logs)
				}
			}
			if line["msg"] != "coach brief read failed" || line["op"] != "coach_brief_read" || line[tt.key] != tt.value {
				t.Fatalf("log line: %s", logs)
			}
		})
	}
}

// The same through the route: a diary item whose stored energy is text Postgres cannot cast makes yesterday's
// diary read fail with the database's own message, which quotes that text.
func TestCoachBriefReadFailureLogsNoStoredValue(t *testing.T) {
	logs := captureDefaultLog(t)
	rig := newRecoveryRig(t, useNutritionPilotPolicy, func(h *handler) { h.beta.Consent = config.ModeOff })
	u := rig.user()
	ctx := t.Context()
	for _, key := range []string{model.FlagTodayRecommendation, model.FlagNutrition} {
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{u}}); err != nil {
			t.Fatal(err)
		}
	}
	sentinel := "sentinel-" + uuid.NewString()
	nutrients, err := json.Marshal(map[string]any{"energy_kcal": map[string]any{"amount": sentinel, "unit": "kcal"}})
	if err != nil {
		t.Fatal(err)
	}
	yesterday := rig.now.AddDate(0, 0, -1)
	request, meal, item := uuid.New(), uuid.New(), uuid.New()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO nutrition.meal_requests(user_id,request_id) VALUES ($1,$2)`, []any{u, request}},
		{`INSERT INTO nutrition.meals(id,user_id,client_request_id,request_hash,consumed_at,timezone,local_date,meal_type,input_method,name,notes)
			VALUES ($1,$2,$3,decode(repeat('00',32),'hex'),$4,'UTC',$5::date,'lunch','manual_entry','','')`,
			[]any{meal, u, request, yesterday, yesterday.Format(time.DateOnly)}},
		{`INSERT INTO nutrition.meal_items(id,meal_id,user_id,position,food_name,brand,quantity,unit,nutrients,sources,calculation_version,created_at)
			VALUES ($1,$2,$3,0,'item','',100,'g',$4::jsonb,'[]'::jsonb,1,$5)`, []any{item, meal, u, string(nutrients), yesterday}},
	} {
		if _, err := rig.pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}

	resp := rig.do(u, http.MethodGet, coachBriefPath, nil)
	if resp.Code != http.StatusServiceUnavailable || resp.Header().Get("Retry-After") != "5" {
		t.Fatalf("failed read: %d %v %s", resp.Code, resp.Header(), resp.Body)
	}
	for name, text := range map[string]string{"body": resp.Body.String(), "default log": logs.String(), "request log": rig.logs.String()} {
		if strings.Contains(text, sentinel) {
			t.Fatalf("the stored value reached the %s: %s", name, text)
		}
	}
	if !strings.Contains(logs.String(), `"sqlstate":"22P02"`) {
		t.Fatalf("the failure was not the cast of the stored text: %s", logs)
	}
}
