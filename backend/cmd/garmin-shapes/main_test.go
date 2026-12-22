package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
