package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSyntheticOnly(t *testing.T) {
	raw := []byte(`{"userId":"UPPERID","summaryId":"raw-summary","stage":"LIGHT","free":"has spaces","other":"TOKEN","start":1777777778,"earlier":1777777777,"n":836,"float":-74.25,"flag":true,"none":null,"values":{"300":45,"-600":-11},"items":[12.5,"word",false,null,{"nested":"private"},586]}`)
	keep := map[string]bool{"userId": true, "stage": true, "free": true}
	data, err := synthetic(raw, keep)
	if err != nil {
		t.Fatal("synthetic")
	}
	again, _ := synthetic(raw, keep)
	if !bytes.Equal(again, data) {
		t.Error("nondeterministic")
	}
	for _, s := range []string{"UPPERID", "raw-summary", "has spaces", "TOKEN", "1777777778", "1777777777", "836", "-74.25", `"300"`, `"-600"`, "12.5", "word", "private", "586"} {
		if bytes.Contains(data, []byte(s)) {
			t.Error("original survived")
		}
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&m) != nil || len(m) != 13 || m["stage"] != "LIGHT" || m["flag"] != false || m["none"] != nil || len(m["values"].(map[string]any)) != 2 || len(m["items"].([]any)) != 5 {
		t.Fatal("shape")
	}
	if !strings.HasPrefix(m["userId"].(string), "userId-") || !strings.HasPrefix(m["float"].(json.Number).String(), "-") || !strings.Contains(m["float"].(json.Number).String(), ".") {
		t.Error("type or sign")
	}
	n, err := m["n"].(json.Number).Int64()
	if err != nil || n <= 0 {
		t.Error("integer")
	}
	a, _ := m["earlier"].(json.Number).Int64()
	b, _ := m["start"].(json.Number).Int64()
	if a < 1e9 || b != a+1 {
		t.Error("time order")
	}
}

func TestOutputGuard(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.MkdirAll(shapesDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".", "testdata/shapes", shapesDir + "/..", filepath.Join(root, "elsewhere", "testdata", "shapes")} {
		if out, err := openShapes(dir); err == nil {
			out.Close()
			t.Error("escaped output")
		}
	}
	out, err := openShapes(shapesDir)
	if err != nil {
		t.Fatal(err)
	}
	out.Close()
	if err := os.Remove(shapesDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, shapesDir); err != nil {
		t.Fatal(err)
	}
	if out, err := openShapes(shapesDir); err == nil {
		out.Close()
		t.Fatal("followed directory link")
	}
}

// The observed outer structure (D468) with invented inner shapes: offsets as keys, dates, the validation enum.
func TestSyntheticObservedGarminShapes(t *testing.T) {
	raw := []byte(`{"summaryId":"x-77","userId":"u-88","calendarDate":"2026-12-24","startTimeInSeconds":1766530800,
		"startTimeOffsetInSeconds":3600,"durationInSeconds":27000,"lastNightAvg":41,"lastNight5MinHigh":63,
		"validation":"ENHANCED_FINAL","hrvValues":{"1200":40,"300":38,"-60":12,"600":45},
		"sleepLevelsMap":{"deep":[{"startTimeInSeconds":1766534400,"endTimeInSeconds":1766536200}]},
		"stamps":["2026-12-23T22:10:00.0","2026-12-23T21:00:00Z","2026-12-24T07:00:00+01:00"],
		"timeOffsetSleepSpo2":{}}`)
	data, err := synthetic(raw, map[string]bool{"validation": true})
	if err != nil {
		t.Fatal("synthetic")
	}
	for _, s := range []string{"x-77", "u-88", "2026-12-2", "1766530800", "1766534400", "27000", `"1200"`, `"300"`, `"600"`, `"-60"`, ": 40,", ": 45", ": 63", ": 3600,"} {
		if bytes.Contains(data, []byte(s)) {
			t.Errorf("original %q survived", s)
		}
	}
	var got struct {
		CalendarDate   string
		Validation     string
		HrvValues      map[string]json.Number
		SleepLevelsMap map[string][]map[string]int64
		Stamps         []string
		Spo2           map[string]any `json:"timeOffsetSleepSpo2"`
	}
	if json.Unmarshal(data, &got) != nil || got.Validation != "ENHANCED_FINAL" || len(got.HrvValues) != 4 || got.Spo2 == nil || len(got.Spo2) != 0 {
		t.Fatalf("shape: %s", data)
	}
	if _, err := time.Parse(time.DateOnly, got.CalendarDate); err != nil {
		t.Error("calendarDate layout")
	}
	// Integer keys stay integers, in their order, with their sign.
	var pos, neg []int64
	for k := range got.HrvValues {
		n, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			t.Fatal("key not an integer")
		}
		if n < 0 {
			neg = append(neg, n)
		} else {
			pos = append(pos, n)
		}
	}
	slices.Sort(pos)
	if len(neg) != 1 || len(pos) != 3 || neg[0] >= 0 || -neg[0] >= pos[0] {
		t.Errorf("key order or sign: %v %v", neg, pos)
	}
	deep := got.SleepLevelsMap["deep"]
	if len(deep) != 1 || deep[0]["endTimeInSeconds"] <= deep[0]["startTimeInSeconds"] {
		t.Error("interval order")
	}
	// Layout kept per stamp; instants keep their order (21:00Z < 22:10 local-free < 07:00+01:00).
	if len(got.Stamps) != 3 || !strings.HasSuffix(got.Stamps[1], "Z") || !strings.HasSuffix(got.Stamps[2], "+01:00") || !strings.Contains(got.Stamps[0], ".") {
		t.Fatalf("stamp layout: %v", got.Stamps)
	}
	a, _ := parseStamp(got.Stamps[1])
	b, _ := parseStamp(got.Stamps[0])
	c, _ := parseStamp(got.Stamps[2])
	if !a.Before(b) || !b.Before(c) {
		t.Errorf("stamp order: %v", got.Stamps)
	}
}

func TestDefaultKeepsValidation(t *testing.T) {
	if !strings.Contains(defaultKeep, "validation") {
		t.Fatal("validation not kept by default")
	}
	data, _ := synthetic([]byte(`{"validation":"SOMETHING_NEW","validationNote":"free text"}`), map[string]bool{"validation": true})
	if !bytes.Contains(data, []byte(`"SOMETHING_NEW"`)) || bytes.Contains(data, []byte("free text")) {
		t.Fatalf("enum: %s", data)
	}
}

func TestSyntheticBooleansAndDynamicKeys(t *testing.T) {
	raw := []byte(`{"trueFlag":true,"falseFlag":false,"nested":{"2026-12-20":"private","person@example.invalid":"other","_invalid":"hidden","é":"word","":"blank","key_1":"value","12":"numeric"}}`)
	data, err := synthetic(raw, nil)
	var got struct {
		TrueFlag, FalseFlag *bool
		Nested              map[string]string
	}
	if err != nil || json.Unmarshal(data, &got) != nil || got.TrueFlag == nil || got.FalseFlag == nil || *got.TrueFlag || *got.FalseFlag || len(got.Nested) != 7 || got.Nested["key_1"] == "" {
		t.Fatal("shape or boolean substitution")
	}
	for _, key := range []string{"2026-12-20", "person@example.invalid", "_invalid", "é", `""`, `"12"`} {
		if bytes.Contains(data, []byte(key)) {
			t.Error("dynamic key survived in a name or value")
		}
	}
}
