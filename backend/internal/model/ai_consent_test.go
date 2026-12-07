package model

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// decodeAIConsentPost decodes a body the way the route will: strictly, unknown fields refused.
func decodeAIConsentPost(t *testing.T, body string) AIConsentPost {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	var p AIConsentPost
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return p
}

// A declined decodes whatever its revision is (Codex r2 on #330, finding 3; COACH.md AC4): the wire type never
// refuses a withdrawal before the handler applies the declined rule.
func TestAIConsentPostDeclinedDecodesAnyRevision(t *testing.T) {
	head := `{"choice":"declined","policy_version":"2027-01-15","app_version":"1.3.0 (58)"`
	for name, body := range map[string]string{
		"omitted (the Swift mirror's nil)": head + `}`,
		"null":                             head + `,"revision":null}`,
		"a number":                         head + `,"revision":7}`,
		"an object":                        head + `,"revision":{"a":[1,2]}}`,
		"a spent string":                   head + `,"revision":"Yq3v9TzKmP2w"}`,
		"10,000 characters":                head + `,"revision":"` + strings.Repeat("x", 10000) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := decodeAIConsentPost(t, body)
			if p.Choice != "declined" {
				t.Fatalf("choice = %q", p.Choice)
			}
		})
	}
}

// Only a granted interprets the revision: a JSON string of 1–64 characters without a control character (AC3).
func TestAIConsentPostGrantRevision(t *testing.T) {
	head := `{"choice":"granted","policy_version":"2027-01-15","app_version":"1.3.0 (58)"`
	for _, c := range []struct {
		name, tail, want string
		ok               bool
	}{
		{"a revision", `,"revision":"Yq3v9TzKmP2w"}`, "Yq3v9TzKmP2w", true},
		{"64 characters", `,"revision":"` + strings.Repeat("ä", 64) + `"}`, strings.Repeat("ä", 64), true},
		{"omitted", `}`, "", false},
		{"null", `,"revision":null}`, "", false},
		{"empty", `,"revision":""}`, "", false},
		{"a number", `,"revision":7}`, "", false},
		{"an object", `,"revision":{}}`, "", false},
		{"65 characters", `,"revision":"` + strings.Repeat("x", 65) + `"}`, "", false},
		{"a control character", `,"revision":"Yq3v\u0007"}`, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := decodeAIConsentPost(t, head+c.tail).GrantRevision()
			if got != c.want || ok != c.ok {
				t.Fatalf("GrantRevision() = %q, %v; want %q, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// The server's own encoding agrees with the Swift mirror: no revision, no key.
func TestAIConsentPostOmitsNilRevision(t *testing.T) {
	b, err := json.Marshal(AIConsentPost{Choice: "declined", PolicyVersion: "2027-01-15", AppVersion: "1.3.0 (58)"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("revision")) {
		t.Fatalf("a nil revision is encoded: %s", b)
	}
}

// The purpose (D372): absent and null mean coach, so an existing client keeps its meaning; meal_photo is the second
// purpose; anything else (another string, a number, an object) is not a purpose and the request is 422 (a declined
// included). Every one of them decodes: the purpose is raw JSON, as the revision is, so none is a 400 (D367 r2).
func TestAIConsentPostPurposeOrDefault(t *testing.T) {
	head := `{"choice":"granted","policy_version":"2027-01-15","app_version":"1.3.0 (58)","revision":"Yq3v9TzKmP2w"`
	for _, c := range []struct {
		name, tail, want string
		ok               bool
	}{
		{"absent", `}`, "coach", true},
		{"null", `,"purpose":null}`, "coach", true},
		{"coach", `,"purpose":"coach"}`, "coach", true},
		{"meal_photo", `,"purpose":"meal_photo"}`, "meal_photo", true},
		{"unknown", `,"purpose":"ask"}`, "", false},
		{"empty", `,"purpose":""}`, "", false},
		{"another case", `,"purpose":"Coach"}`, "", false},
		{"a number", `,"purpose":7}`, "", false},
		{"an object", `,"purpose":{"a":1}}`, "", false},
		{"an array", `,"purpose":["coach"]}`, "", false},
		{"a boolean", `,"purpose":true}`, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := decodeAIConsentPost(t, head+c.tail).PurposeOrDefault()
			if got != c.want || ok != c.ok {
				t.Fatalf("PurposeOrDefault() = %q, %v; want %q, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// The server's own encoding agrees with the Swift mirror: no purpose, no key.
func TestAIConsentPostOmitsNilPurpose(t *testing.T) {
	b, err := json.Marshal(AIConsentPost{Choice: "declined", PolicyVersion: "2027-01-15", AppVersion: "1.3.0 (58)"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("purpose")) {
		t.Fatalf("a nil purpose is encoded: %s", b)
	}
}
