package garmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

func TestSyntheticShapes(t *testing.T) {
	p := New(Config{})
	for key, kind := range map[string]string{"sleeps": "sleep", "hrv": "hrv", "dailies": "daily", "activities": "activity", "deregistrations": "deregistration", "userPermissionsChange": "permissions"} {
		t.Run(kind, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/shapes/" + kind + "-1.json")
			if err != nil {
				t.Fatal(err)
			}
			items, err := SplitPush(kind, fmt.Appendf(nil, `{"%s":[%s]}`, key, raw))
			wantVersion, wantUser := int64(7), "synthetic-user"
			switch kind {
			case connect.KindDeregistration:
				wantVersion = 0
			case connect.KindHRV:
				// The observed structure (D468) carries no change time.
				wantVersion, wantUser = 0, "user-1"
			case connect.KindSleep:
				// No change time either: the final night is ranked final (D468 step 3).
				wantVersion, wantUser = rankFinal<<rankShift, "user-1"
			}
			unversioned := kind != connect.KindPermissions && kind != connect.KindDaily && kind != connect.KindActivity
			if err != nil || len(items) != 1 || items[0].Kind != kind || items[0].Version != wantVersion || items[0].ProviderUserID != wantUser || items[0].Unversioned != unversioned {
				t.Fatal("header")
			}
			rec, err := p.ParseRecord(kind, items[0].Payload)
			if err != nil || rec.UnknownFields != 0 || rec.Dropped != 0 {
				t.Fatal("parse")
			}
			at := time.Unix(1700000000, 0).UTC()
			switch kind {
			case "sleep":
				if len(rec.Sleep) != 5 || rec.NightState != model.RecordFinal || rec.Offset != 3600 || rec.Day != "2023-11-15" {
					t.Fatal("night")
				}
				for i, want := range []struct {
					stage    string
					from, to int
				}{{model.SleepCore, 0, 3600}, {model.SleepDeep, 3600, 7200}, {model.SleepREM, 7200, 10200}, {model.SleepAwake, 10200, 10800}, {model.SleepCore, 10800, 18000}} {
					s := rec.Sleep[i]
					if s.Stage != want.stage || !s.Start.Equal(at.Add(time.Duration(want.from)*time.Second)) || !s.End.Equal(at.Add(time.Duration(want.to)*time.Second)) {
						t.Fatal("stage")
					}
				}
			case "hrv":
				if len(rec.Samples) != 3 || rec.Samples[0].Type != model.SampleHRVRMSSD || rec.Samples[0].Value != 33.5 || rec.Samples[1].Value != 31 || rec.Samples[2].Value != 36 || rec.Samples[2].Start.Sub(at) != 5*time.Minute || rec.Samples[0].Unit != "ms" ||
					!rec.Samples[0].End.Equal(at.Add(8*time.Hour)) || rec.Offset != 3600 || rec.Day != "2023-11-15" {
					t.Fatal("hrv")
				}
			case "daily":
				if len(rec.Samples) != 2 || rec.Samples[0].Type != model.SampleRestingHR || rec.Samples[0].Value != 51 || rec.Samples[1].Type != model.SampleSteps || rec.Samples[1].Value != 1234 || !rec.Samples[1].Start.Equal(at) {
					t.Fatal("daily")
				}
			case "activity":
				if len(rec.Workouts) != 1 || rec.Workouts[0].Activity != "running" || !rec.Workouts[0].Start.Equal(at) || rec.Workouts[0].End.Sub(at) != time.Hour {
					t.Fatal("activity")
				}
			case "permissions":
				if len(rec.Permissions) != 1 || rec.Permissions[0] != health {
					t.Fatal("permissions")
				}
			case "deregistration":
				if len(rec.Samples)+len(rec.Sleep)+len(rec.Workouts) != 0 {
					t.Fatal("notice")
				}
			}
		})
	}
}

// D468 step 3, review items 2 and 4: a sleep summary is ranked by its validation (final 2, anything else 1) above
// its change time (0 when absent): version = rank<<rankShift | change time, so the inbox keeps a final copy against
// a later provisional one with or without change times. hrv stays as before (its change time, or 0).
func TestSleepRankWithoutChangeTime(t *testing.T) {
	const head = `"userId":"synthetic","summaryId":"one"`
	final, provisional := int64(rankFinal)<<rankShift, int64(rankProvisional)<<rankShift
	for _, tc := range []struct {
		kind, extra string
		version     int64
		unversioned bool
	}{
		{"sleep", `,"validation":"ENHANCED_FINAL"`, final, true},
		{"sleep", `,"validation":"AUTO_FINAL"`, final, true},
		{"sleep", `,"validation":"ENHANCED_TENTATIVE"`, provisional, true},
		{"sleep", `,"validation":"enhanced_final"`, provisional, true},
		{"sleep", ``, provisional, true},
		{"sleep", `,"validation":null`, provisional, true},
		{"sleep", `,"validation":7`, provisional, true},
		{"sleep", `,"validation":{"state":"ENHANCED_FINAL"}`, provisional, true},
		{"sleep", `,"validation":"ENHANCED_FINAL","changeTimeInSeconds":1700000000`, final | 1700000000, false},
		{"sleep", `,"validation":"ENHANCED_TENTATIVE","changeTimeInSeconds":0`, provisional, false},
		{"sleep", `,"validation":"ENHANCED_TENTATIVE","changeTimeInSeconds":1700000000`, provisional | 1700000000, false},
		{"hrv", `,"validation":"ENHANCED_FINAL"`, 0, true},
		{"hrv", `,"changeTimeInSeconds":9`, 9, false},
	} {
		key := map[string]string{"sleep": "sleeps", "hrv": "hrv"}[tc.kind]
		items, err := SplitPush(tc.kind, []byte(`{"`+key+`":[{`+head+tc.extra+`}]}`))
		if err != nil || len(items) != 1 || items[0].Kind != tc.kind || items[0].Version != tc.version || items[0].Unversioned != tc.unversioned {
			t.Errorf("%s %s: %+v %v", tc.kind, tc.extra, items, err)
		}
	}
}

// Review item 4: copies with and without a change time order by rank first. The inbox keeps a copy whose version is
// at least the stored one (store.StoreInbox), so "replaces" is second >= first.
func TestSleepVersionOrdersMixedCopies(t *testing.T) {
	version := func(extra string) int64 {
		t.Helper()
		items, err := SplitPush(connect.KindSleep, []byte(`{"sleeps":[{"userId":"synthetic","summaryId":"one"`+extra+`}]}`))
		if err != nil || len(items) != 1 {
			t.Fatalf("split %s: %v", extra, err)
		}
		return items[0].Version
	}
	for _, tc := range []struct {
		name, first, second string
		replaces            bool
	}{
		{"provisional with a change time, then final without", `,"validation":"ENHANCED_TENTATIVE","changeTimeInSeconds":1700000000`, `,"validation":"ENHANCED_FINAL"`, true},
		{"final with a change time, then provisional without", `,"validation":"ENHANCED_FINAL","changeTimeInSeconds":1700000000`, `,"validation":"ENHANCED_TENTATIVE"`, false},
		{"final, then final with a later change time", `,"validation":"ENHANCED_FINAL","changeTimeInSeconds":1700000000`, `,"validation":"AUTO_FINAL","changeTimeInSeconds":1700000100`, true},
		{"final, then final with an earlier change time", `,"validation":"ENHANCED_FINAL","changeTimeInSeconds":1700000100`, `,"validation":"AUTO_FINAL","changeTimeInSeconds":1700000000`, false},
		{"two finals, equal change time: the last arrival", `,"validation":"ENHANCED_FINAL","changeTimeInSeconds":1700000000`, `,"validation":"AUTO_FINAL","changeTimeInSeconds":1700000000`, true},
		{"two finals without a change time: the last arrival", `,"validation":"ENHANCED_FINAL"`, `,"validation":"AUTO_FINAL"`, true},
	} {
		if got := version(tc.second) >= version(tc.first); got != tc.replaces {
			t.Errorf("%s: replaces %v, want %v", tc.name, got, tc.replaces)
		}
	}
}

func TestGarminSplitBoundsAndIdentity(t *testing.T) {
	const row = `{"userId":"synthetic","summaryId":"one"}`
	envelope := func(item string) []byte { return []byte(`{"hrv":[` + item + `]}`) }
	for _, body := range [][]byte{nil, []byte(`{"sleeps":[]}`), []byte(`{"hrv":null}`), envelope(""), envelope(strings.Repeat(row+",", connect.MaxItems) + row), envelope(row[:len(row)-1] + `,"padding":"` + strings.Repeat("x", connect.MaxItemBytes) + `"}`)} {
		if _, err := SplitPush("hrv", body); err == nil {
			t.Error("accepted malformed or excessive delivery")
		}
	}
	items, err := SplitPush("hrv", envelope(row+","+strings.Replace(row, "one", strings.Repeat("x", 200), 1)))
	if err != nil || len(items) != 2 || items[0].RecordID != fmt.Sprintf("%x", connect.Hash("synthetic"))[:16]+":one" || items[0].Version != 0 || len(items[1].RecordID) != 81 {
		t.Fatal("record key")
	}
}
func TestGarminUnknownFields(t *testing.T) {
	m := map[string]any{"startTimeInSeconds": 1700000000, "steps": 0}
	for i := range 25 {
		m[fmt.Sprintf("extra%d", i)] = "private"
	}
	raw, _ := json.Marshal(m)
	r, err := New(Config{}).ParseRecord("daily", raw)
	if err != nil || r.UnknownFields != 25 || len(r.UnknownNames) != 20 || len(r.Samples) != 1 {
		t.Fatal("unknown fields")
	}
	for _, k := range []string{"sleep", "daily", "hrv", "activity", "permissions"} {
		if _, err := New(Config{}).ParseRecord(k, []byte("{}")); !errors.Is(err, connect.ErrBadRecord) {
			t.Error(k)
		}
	}
}

func TestGarminEnvelopeSelection(t *testing.T) {
	const row = `{"userId":"synthetic","summaryId":"one"}`
	for _, body := range []string{
		`{"sleeps":[` + row + `]}`, `{"hrv":[]}`, `{"hrv":[` + row + `],"hrv":[` + row + `]}`, `{"hrv":[` + row + `]}{}`,
	} {
		if _, err := SplitPush("hrv", []byte(body)); !errors.Is(err, connect.ErrBadPush) {
			t.Error("wrong envelope accepted")
		}
	}
	mixed := []byte(`{"other":[` + row + `],"hrv":[` + row + `,{"kind":"activity","userId":"synthetic","summaryId":"two"}]}`)
	items, err := SplitPush("hrv", mixed)
	if err != nil || len(items) != 3 {
		t.Fatal("mixed delivery")
	}
	good := 0
	for _, item := range items {
		if item.Kind == connect.KindHRV {
			good++
		} else if item.Kind != "" {
			t.Error("wrong kind passed")
		}
	}
	if good != 1 {
		t.Error("unexpected item count")
	}
}

func TestPermissionDeliveryFields(t *testing.T) {
	const row = `{"userId":"one","summaryId":"item","permissions":["FUTURE_EXPORT"],"changeTimeInSeconds":42}`
	if _, err := SplitPush(connect.KindPermissions, []byte(`{"permissions":[`+row+`]}`)); !errors.Is(err, connect.ErrBadPush) {
		t.Error("old envelope admitted")
	}
	for _, missing := range []string{"", "userId", "summaryId", "permissions", "changeTimeInSeconds"} {
		var item map[string]any
		if err := json.Unmarshal([]byte(row), &item); err != nil {
			t.Fatal(err)
		}
		delete(item, missing)
		body, _ := json.Marshal(map[string]any{"userPermissionsChange": []any{item}})
		items, err := SplitPush(connect.KindPermissions, body)
		if err != nil || len(items) != 1 || (items[0].Kind == connect.KindPermissions) != (missing == "") {
			t.Errorf("wrong admission with missing field %q", missing)
		}
	}
}

func TestPermissionNoticeAccountAndVersion(t *testing.T) {
	const body = `{"userPermissionsChange":[
 {"userId":"one","summaryId":"shared","permissions":[],"changeTimeInSeconds":22},
 {"userId":"two","summaryId":"shared","permissions":["HEALTH_EXPORT"],"changeTimeInSeconds":22},
 {"userId":"one","summaryId":"older","permissions":["ACTIVITY_EXPORT"],"changeTimeInSeconds":11}]}`
	items, err := SplitPush(connect.KindPermissions, []byte(body))
	if err != nil || len(items) != 3 || items[0].RecordID == "" || items[0].RecordID == items[1].RecordID || items[0].RecordID != items[2].RecordID ||
		items[0].Version != 22 || items[2].Version != 11 {
		t.Fatal("lost account isolation or ordering across summaries")
	}
}
