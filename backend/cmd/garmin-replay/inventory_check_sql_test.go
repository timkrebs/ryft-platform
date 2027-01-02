package main

import (
	"bytes"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The owner's one-off inventory check (scripts/garmin_inventory_check, 2026-12-31): ingest.sql and api.sql run by
// psql as ryft_ingest and ryft_api on synthetic rows for the seven wake days. They must print counts, yes/no and
// closed labels only, assign samples as scoring does, read nothing outside the days, and never print the account,
// a value or a source name. Skips without RYFT_TEST_POSTGRES_URL; without psql it skips locally and fails in CI.

const checkDir = "../../../scripts/garmin_inventory_check"

// runCheckSQL runs file as role in one psql session, the uid line on stdin as check.sh sends it.
func runCheckSQL(t *testing.T, dsn, role, file string, user uuid.UUID) string {
	t.Helper()
	psql, err := exec.LookPath("psql")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("psql is not installed on the CI runner")
		}
		t.Skip("psql is not installed")
	}
	body, err := os.ReadFile(filepath.Join(checkDir, file))
	if err != nil {
		t.Fatal(err)
	}
	var stdin bytes.Buffer
	stdin.WriteString(`\set uid ` + user.String() + "\nSET ROLE " + role + ";\n")
	stdin.Write(body)
	var out bytes.Buffer
	cmd := exec.Command(psql, "-X", "-q", "-w", "-v", "ON_ERROR_STOP=1", "-A", "-F", " | ", dsn, "-f", "-")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = &stdin, &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s as %s: %v\n%s", file, role, err, out.String())
	}
	return out.String()
}

func TestInventoryCheckSQLOnPostgres(t *testing.T) {
	r := newRig(t)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no zone data")
	}
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, berlin) }
	for _, u := range []uuid.UUID{r.user, r.other} {
		r.exec(t, `UPDATE users SET tz='Europe/Berlin' WHERE id=$1`, u)
	}
	gSleep := func(user uuid.UUID, start, end time.Time, stage string) {
		r.exec(t, `INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source,origin,vendor,record_id)
			VALUES ($1,$2,$3,$4,'ryft-direct-garmin','direct','garmin',$5)`, user, start, end, stage, "sleep:s"+uuid.NewString()[:8])
	}
	aSleep := func(start, end time.Time, stage string) {
		r.exec(t, `INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source) VALUES ($1,$2,$3,$4,'Apple Watch')`,
			r.user, start, end, stage)
	}
	gSample := func(user uuid.UUID, typ string, start, end time.Time, v float64) {
		r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor,record_id)
			VALUES ($1,$2,$3,$4,$5,'ms','ryft-direct-garmin','direct','garmin',$6)`, user, typ, start, end, v, "hrv:h"+uuid.NewString()[:8])
	}
	aSample := func(typ string, start time.Time, v float64) {
		r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source) VALUES ($1,$2,$3,$3,$4,'ms','Apple Watch')`,
			r.user, typ, start, v)
	}

	// 24: Garmin only. Night 23:00-07:00, the summary over it, three 5-minute points, respiration and SpO2.
	gSleep(r.user, at(23, 23, 0), at(24, 7, 0), "asleep")
	gSample(r.user, "hrv_rmssd", at(23, 23, 0), at(24, 7, 0), 73.21)
	for _, h := range []int{1, 2, 3} {
		gSample(r.user, "hrv_rmssd", at(24, h, 0), at(24, h, 0), 61.7)
	}
	gSample(r.user, "respiratory_rate", at(24, 2, 0), at(24, 2, 0), 14.3)
	gSample(r.user, "spo2", at(24, 2, 0), at(24, 2, 0), 95.1)
	aSample("hrv_sdnn", at(23, 19, 0), 48.9) // before the first window: never read
	// 25: Apple Health SDNN only. Night 23:30-06:30.
	aSleep(at(24, 23, 30), at(25, 6, 30), "asleep")
	aSample("hrv_sdnn", at(25, 2, 0), 48.9)
	aSample("hrv_sdnn", at(25, 4, 0), 48.9)
	aSample("respiratory_rate", at(25, 3, 0), 14.3)
	aSample("spo2", at(25, 3, 0), 95.1)
	// 26: both. Apple's night (8 h asleep) beats Garmin's (7 h 40): the window is Apple's, 22:00-09:00.
	aSleep(at(25, 23, 0), at(26, 7, 0), "asleep")
	gSleep(r.user, at(25, 23, 10), at(26, 6, 50), "asleep")
	gSample(r.user, "hrv_rmssd", at(25, 23, 10), at(26, 6, 50), 55.55)
	gSample(r.user, "hrv_rmssd", at(26, 1, 30), at(26, 1, 30), 61.7)
	gSample(r.user, "hrv_rmssd", at(26, 2, 30), at(26, 2, 30), 61.7)
	aSample("hrv_sdnn", at(26, 3, 0), 48.9)
	// 27: the summary starts at 22:30, before the window (00:00-09:00) of a night 01:00-07:00; it ends on the 27th.
	gSleep(r.user, at(27, 1, 0), at(27, 7, 0), "asleep")
	gSample(r.user, "hrv_rmssd", at(26, 22, 30), at(27, 7, 0), 73.21)
	gSample(r.user, "hrv_rmssd", at(26, 23, 0), at(26, 23, 0), 61.7) // the 27th's span, outside its window
	gSample(r.user, "hrv_rmssd", at(27, 3, 0), at(27, 3, 0), 61.7)
	// 28: no sleep at all: the fallback window 20:00-13:00 holds the summary and an SDNN at 21:00.
	gSample(r.user, "hrv_rmssd", at(27, 23, 0), at(28, 6, 0), 73.21)
	aSample("hrv_sdnn", at(27, 21, 0), 48.9)
	// 29: 5-minute points only, across midnight, no summary.
	gSleep(r.user, at(28, 23, 0), at(29, 6, 0), "asleep")
	for _, h := range []int{0, 1, 2, 3} {
		gSample(r.user, "hrv_rmssd", at(29, h, 0), at(29, h, 0), 61.7)
	}
	// 30: unclear: two sources with in-bed data only (scoring ranks them by an in-bed union): no window guessed.
	aSleep(at(29, 23, 0), at(30, 7, 0), "inbed")
	gSleep(r.user, at(29, 23, 30), at(30, 6, 30), "inbed")
	gSample(r.user, "hrv_rmssd", at(29, 23, 30), at(30, 6, 30), 73.21)
	// Outside the days and another account: never read.
	gSample(r.user, "hrv_rmssd", at(30, 23, 0), at(31, 7, 0), 73.21)
	gSleep(r.other, at(25, 23, 0), at(26, 7, 0), "asleep")
	gSample(r.other, "hrv_rmssd", at(25, 23, 0), at(26, 7, 0), 73.21)

	inbox := func(user uuid.UUID, kind, record, state, code string, received time.Time) {
		var errCode *string
		if code != "" {
			errCode = &code
		}
		sum := sha256.Sum256([]byte(record))
		r.exec(t, `INSERT INTO provider_inbox (provider,kind,record_id,user_id,payload_sha256,state,error,processed_at,received_at,attempts)
			VALUES ('garmin',$1,$2,$3,$4,$5::text,$6::text,CASE WHEN $5::text IN ('processed','failed','dropped') THEN $7::timestamptz END,$7,1)`,
			kind, record, user, sum[:], state, errCode, received)
	}
	inbox(r.user, "hrv", "r1", "processed", "", at(24, 8, 0))
	inbox(r.user, "sleep", "r2", "processed", "", at(24, 8, 5))
	inbox(r.user, "hrv", "r3", "failed", "parse", at(26, 9, 0))
	inbox(r.user, "hrv", "r4", "held", "", at(27, 8, 0))
	inbox(r.user, "sleep", "r5", "processed", "", at(31, 8, 0)) // after the days
	inbox(r.other, "hrv", "r6", "processed", "", at(24, 8, 0))  // another account

	r.exec(t, `INSERT INTO daily_scores (user_id,day,model_version,hrv_ms,hrv_metric,recovery) VALUES
		($1,'2026-12-24','2026.12.4',NULL,NULL,NULL),
		($1,'2026-12-25','2026.12.4',51.234,NULL,60),
		($1,'2026-12-26','2026.12.5',44.5,'rmssd',58),
		($2,'2026-12-27','2026.12.5',44.5,'rmssd',58)`, r.user, r.other)

	ingest := runCheckSQL(t, r.dsn, "ryft_ingest", "ingest.sql", r.user)
	api := runCheckSQL(t, r.dsn, "ryft_api", "api.sql", r.user)
	out := ingest + api

	for _, want := range []string{
		"read_only\non\n",
		// wake_day | source | window | night_source | rmssd | rmssd_n | summary_n | summary_in_win_n | rmssd_points_n |
		// sdnn | sdnn_n | resp_n | spo2_n | win_rmssd_points_n | win_sdnn_n | win_resp_n | win_spo2_n
		"2026-12-24 | apple-health | sleep | garmin-direct | no | 0 | n/a | n/a | 0 | no | 0 | 0 | 0 | 0 | 0 | 0 | 0\n",
		"2026-12-24 | garmin-direct | sleep | garmin-direct | yes | 4 | 1 | 1 | 3 | no | 0 | 1 | 1 | 3 | 0 | 1 | 1\n",
		"2026-12-25 | apple-health | sleep | apple-health | no | 0 | n/a | n/a | 0 | yes | 2 | 1 | 1 | 0 | 2 | 1 | 1\n",
		"2026-12-25 | garmin-direct | sleep | apple-health | no | 0 | 0 | 0 | 0 | no | 0 | 0 | 0 | 0 | 0 | 0 | 0\n",
		"2026-12-26 | apple-health | sleep | apple-health | no | 0 | n/a | n/a | 0 | yes | 1 | 0 | 0 | 0 | 1 | 0 | 0\n",
		"2026-12-26 | garmin-direct | sleep | apple-health | yes | 3 | 1 | 1 | 2 | no | 0 | 0 | 0 | 2 | 0 | 0 | 0\n",
		"2026-12-27 | garmin-direct | sleep | garmin-direct | yes | 3 | 1 | 0 | 2 | no | 0 | 0 | 0 | 1 | 0 | 0 | 0\n",
		"2026-12-28 | apple-health | fallback | none | no | 0 | n/a | n/a | 0 | yes | 1 | 0 | 0 | 0 | 1 | 0 | 0\n",
		"2026-12-28 | garmin-direct | fallback | none | yes | 1 | 1 | 1 | 0 | no | 0 | 0 | 0 | 0 | 0 | 0 | 0\n",
		"2026-12-29 | garmin-direct | sleep | garmin-direct | yes | 4 | 0 | 0 | 4 | no | 0 | 0 | 0 | 4 | 0 | 0 | 0\n",
		"2026-12-30 | apple-health | unknown | unknown | no | 0 | n/a | n/a | 0 | no | 0 | 0 | 0 | unknown | unknown | unknown | unknown\n",
		"2026-12-30 | garmin-direct | unknown | unknown | yes | 1 | 1 | unknown | 0 | no | 0 | 0 | 0 | unknown | unknown | unknown | unknown\n",
		// arrival_day | kind | received_n | pending_n | held_n | processed_n | dropped_n | failed_parse_n | failed_expired_n | failed_other_n
		"2026-12-24 | hrv | 1 | 0 | 0 | 1 | 0 | 0 | 0 | 0\n",
		"2026-12-24 | sleep | 1 | 0 | 0 | 1 | 0 | 0 | 0 | 0\n",
		"2026-12-26 | hrv | 1 | 0 | 0 | 0 | 0 | 1 | 0 | 0\n",
		"2026-12-27 | hrv | 1 | 0 | 1 | 0 | 0 | 0 | 0 | 0\n",
		"2026-12-30 | sleep | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0\n",
		// wake_day | score_row | model | hrv_ms | hrv_metric_db | recovery
		"2026-12-24 | yes | 2026.12.4 | no | none | no\n",
		"2026-12-25 | yes | 2026.12.4 | yes | none | yes\n",
		"2026-12-26 | yes | 2026.12.5 | yes | rmssd | yes\n",
		"2026-12-27 | no | - | no | - | no\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// Exactly the seven days: 14 night rows, 14 delivery rows, 7 score rows, and no other date.
	if got := len(regexp.MustCompile(`(?m)^2026-12-\d\d \| (apple-health|garmin-direct) \|`).FindAllString(ingest, -1)); got != 14 {
		t.Errorf("%d night rows, want 14", got)
	}
	if got := len(regexp.MustCompile(`(?m)^2026-12-\d\d \| (hrv|sleep) \|`).FindAllString(ingest, -1)); got != 14 {
		t.Errorf("%d delivery rows, want 14", got)
	}
	if got := len(regexp.MustCompile(`(?m)^2026-12-\d\d \| (yes|no) \|`).FindAllString(api, -1)); got != 7 {
		t.Errorf("%d score rows, want 7", got)
	}
	if regexp.MustCompile(`2026-12-(2[0-3]|31)`).MatchString(out) {
		t.Errorf("a date outside 24-30 Dec printed:\n%s", out)
	}
	// Never the account, a value or a source name.
	for _, secret := range []string{r.user.String(), r.other.String(), "73.2", "61.7", "55.5", "48.9", "51.2", "44.5",
		"14.3", "95.1", "Apple Watch", "ryft-direct"} {
		if strings.Contains(out, secret) {
			t.Errorf("printed %q:\n%s", secret, out)
		}
	}
}

// The files only read, inside a READ ONLY transaction they roll back, and check.sh never puts the account on a
// command line (it reaches psql on stdin).
func TestInventoryCheckFilesReadOnly(t *testing.T) {
	write := regexp.MustCompile(`(?i)\b(insert|update|delete|merge|truncate|create|alter|drop|grant|revoke|copy|call|do)\b`)
	for _, file := range []string{"ingest.sql", "api.sql"} {
		raw, err := os.ReadFile(filepath.Join(checkDir, file))
		if err != nil {
			t.Fatal(err)
		}
		var code []string
		for _, line := range strings.Split(string(raw), "\n") {
			if i := strings.Index(line, "--"); i >= 0 {
				line = line[:i]
			}
			if !strings.HasPrefix(strings.TrimSpace(line), `\echo`) {
				code = append(code, line)
			}
		}
		body := strings.Join(code, "\n")
		if m := write.FindString(body); m != "" {
			t.Errorf("%s: %q outside a comment", file, m)
		}
		if !strings.Contains(body, "BEGIN TRANSACTION READ ONLY;") || !strings.HasSuffix(strings.TrimSpace(body), "ROLLBACK;") {
			t.Errorf("%s: not one READ ONLY transaction ending in ROLLBACK", file)
		}
	}
	sh, err := os.ReadFile(filepath.Join(checkDir, "check.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(sh), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.Contains(line, "uid=") || (strings.Contains(line, "$pilot") && !strings.Contains(line, "printf") &&
			!strings.Contains(line, "=~") && !strings.Contains(line, "read ")) {
			t.Errorf("check.sh passes the account outside psql's stdin: %q", strings.TrimSpace(line))
		}
	}
}
