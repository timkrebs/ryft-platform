package store

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// operatorExport is the statement docs/OPERATIONS.md → RYFT Age gives the operator (D336, review S-S3), with its
// placeholder turned into a parameter.
func operatorExport(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/OPERATIONS.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	start := strings.Index(text, "SELECT coalesce(jsonb_agg(jsonb_build_object(")
	if start < 0 {
		t.Fatal("the RYFT Age export is missing from OPERATIONS.md")
	}
	end := strings.Index(text[start:], "\n```")
	if end < 0 {
		t.Fatal("the RYFT Age export has no end")
	}
	query := strings.ReplaceAll(text[start:start+end], "'<user-id>'::uuid", "$1::uuid")
	if strings.Contains(query, "<user-id>") || strings.Contains(query, "inputs_digest") {
		t.Fatalf("the export must take the account as its one parameter and never select the digest: %s", query)
	}
	return query
}

// The operator's export answers in the history shape of docs/API.md: every key of RyftAgeWeek and no other, newest
// week first, rounded like the API, for one account only.
func TestOperatorExportIsTheHistoryShape(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{user, other} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	const components = `[{"input":"steps","value":7000.5,"unit":"steps_per_day","years":-0.4321,"state":"ok","quality":"measured","source":"apple_health","needs":[]}]`
	for _, w := range []struct {
		user          uuid.UUID
		end           string
		low, high     *float64
		age, delta    float64
		chronological int
	}{
		{user, "2026-11-22", ptr(26.04), ptr(28.06), 27.04, -2.96, 30},
		{user, "2026-11-29", nil, nil, 18, -2, 19},
		{other, "2026-11-29", ptr(26.0), ptr(28.0), 27, -3, 30},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO ryft_age_weeks
			(user_id, week_end, window_from, status, chronological_age, age, delta, interval_low, interval_high,
			 confidence, valid_weeks, components, model_version, inputs_digest)
			VALUES ($1,$2::date,$2::date-90,'ok',$3,$4,$5,$6,$7,'high',9,$8::jsonb,'2026.11.3',decode('0a','hex'))`,
			w.user, w.end, w.chronological, w.age, w.delta, w.low, w.high, components); err != nil {
			t.Fatal(err)
		}
	}
	var raw []byte
	if err := pool.QueryRow(ctx, operatorExport(t), user).Scan(&raw); err != nil {
		t.Fatalf("the documented export does not run: %v", err)
	}
	var keys []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) != 2 {
		t.Fatalf("expected the account's two weeks only: %v %s", err, raw)
	}
	for _, row := range keys {
		for i := range reflect.TypeFor[model.RyftAgeWeek]().NumField() {
			tag, _, _ := strings.Cut(reflect.TypeFor[model.RyftAgeWeek]().Field(i).Tag.Get("json"), ",")
			if _, ok := row[tag]; !ok {
				t.Fatalf("the export lacks %q of the history shape", tag)
			}
			delete(row, tag)
		}
		if len(row) != 0 {
			t.Fatalf("the export holds keys outside the history shape: %v", row)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var weeks []model.RyftAgeWeek
	if err := dec.Decode(&weeks); err != nil {
		t.Fatalf("the export does not decode as history: %v", err)
	}
	if weeks[0].WeekEnd != "2026-11-29" || weeks[1].WeekEnd != "2026-11-22" {
		t.Fatalf("newest week first: %s, %s", weeks[0].WeekEnd, weeks[1].WeekEnd)
	}
	if weeks[0].Interval != nil || !weeks[0].FloorApplied || weeks[0].Age != 18 {
		t.Fatalf("a floored week without a range: %+v", weeks[0])
	}
	if weeks[1].Age != 27 || weeks[1].Delta != -3 || weeks[1].Interval == nil || weeks[1].Interval.Low != 26 ||
		weeks[1].Interval.High != 28.1 || weeks[1].Interval.Level != 90 || weeks[1].FloorApplied ||
		weeks[1].WindowFrom != "2026-08-24" || len(weeks[1].Components) != 1 || weeks[1].Components[0].Years != -0.4321 {
		t.Fatalf("rounded as the API rounds, components as stored: %+v", weeks[1])
	}
	// Nothing to export: an empty list, not null.
	if err := pool.QueryRow(ctx, operatorExport(t), uuid.New()).Scan(&raw); err != nil || string(raw) != "[]" {
		t.Fatalf("no weeks must be []: %s %v", raw, err)
	}
}
