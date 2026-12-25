package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/store"
)

const shapesDir = "internal/connect/garmin/testdata/shapes"

func main() {
	// Never print flags, paths, database errors or payloads.
	if run(os.Args[1:]) != nil {
		os.Exit(1)
	}
}

var errInvalid = errors.New("invalid shape request")

func run(args []string) error {
	flags := flag.NewFlagSet("garmin-shapes", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	account := flags.String("user", "", "one account UUID")
	keys := flags.String("keep", defaultKeep, "comma-separated enum keys")
	dir := flags.String("out", shapesDir, "fixture directory")
	failed := flags.Bool("failed", false, "only items that failed with error parse")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return errInvalid
	}
	user, err := uuid.Parse(*account)
	url := os.Getenv("DATABASE_URL")
	if err != nil || user == uuid.Nil || url == "" {
		return errInvalid
	}
	out, err := openShapes(*dir)
	if err != nil {
		return err
	}
	defer out.Close()
	keep := map[string]bool{}
	for k := range strings.SplitSeq(*keys, ",") {
		if k = strings.TrimSpace(k); k != "" {
			keep[k] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, err := db.Connect(ctx, url, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	// The payload role reads health data: every read runs in one READ ONLY transaction, rolled back, never
	// committed (D468). It works through a pooler in transaction mode, which drops startup parameters.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	err = readShapes(ctx, tx, user, *failed, keep, out)
	if errors.Is(err, store.ErrNotReadOnly) {
		fmt.Fprintln(os.Stderr, "garmin-shapes: needs a read-only transaction")
	}
	return err
}

// readShapes writes the synthetic fixtures of user's items, read in tx (which store.GarminShapes checks is read only).
func readShapes(ctx context.Context, tx pgx.Tx, user uuid.UUID, failed bool, keep map[string]bool, out *os.Root) error {
	counts := map[string]int{}
	total := 0
	prefix := ""
	if failed {
		prefix = "failed-"
	}
	err := store.GarminShapes(ctx, tx, user, failed, func(kind string, raw []byte) error {
		if !connect.KnownKind(kind) {
			return errInvalid
		}
		data, err := synthetic(raw, keep)
		if err != nil {
			return err
		}
		counts[kind]++
		name := fmt.Sprintf("%s%s-%d.json", prefix, kind, counts[kind])
		// Replace the directory entry, never follow an existing file's link or truncate a hard link.
		tmp := "." + name + ".tmp"
		f, err := out.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer func() { _ = out.Remove(tmp) }()
		_, err = f.Write(data)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return errInvalid
		}
		if err = out.Rename(tmp, name); err != nil {
			return err
		}
		total++
		fmt.Println(name)
		return nil
	})
	if err == nil {
		fmt.Println(total)
	}
	return err
}

// Run from backend/. Resolve symlinks before opening a confined directory handle.
func openShapes(dir string) (*os.Root, error) {
	want, err := filepath.Abs(shapesDir)
	if err != nil {
		return nil, err
	}
	got, err := filepath.Abs(dir)
	if err != nil || got != want {
		return nil, errInvalid
	}
	base, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(got)
	if err != nil || real != filepath.Join(base, shapesDir) {
		return nil, errInvalid
	}
	return os.OpenRoot(real)
}

var enum = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,39}$`)
var identifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// UseNumber keeps integers distinct from fractions, including integers larger than a float can hold.
// Assign synthetic seconds in chronological order even when a map sorts the end before the start.
func synthetic(raw []byte, keep map[string]bool) ([]byte, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&value) != nil {
		return nil, errInvalid
	}
	s := substitutions{keep: keep, used: map[string]bool{}, epochs: map[int64]int64{}, dates: map[string]string{}, numKeys: map[string]string{}}
	s.collect(value)
	next := int64(1600000000)
	for _, sec := range slices.Sorted(maps.Keys(s.epochs)) {
		for s.used[strconv.FormatInt(next, 10)] {
			next++
		}
		s.epochs[sec] = next
		next++
	}
	// Dates and date-times keep their layout and their order, one synthetic day apart.
	stamps := slices.SortedFunc(maps.Keys(s.dates), func(a, b string) int {
		ta, _ := parseStamp(a)
		tb, _ := parseStamp(b)
		if c := ta.Compare(tb); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	day := 0
	for _, raw := range stamps {
		for {
			out := formatStamp(raw, time.Unix(1600000000, 0).UTC().AddDate(0, 0, day))
			day++
			if !s.used[out] {
				s.dates[raw] = out
				break
			}
		}
	}
	// Integer keys (offsets in a map) stay integers with their sign and their order.
	keys := slices.SortedFunc(maps.Keys(s.numKeys), func(a, b string) int {
		x, _ := strconv.ParseInt(a, 10, 64)
		y, _ := strconv.ParseInt(b, 10, 64)
		return cmpAbs(x, y)
	})
	for _, k := range keys {
		s.numKeys[k] = s.number(k)
	}
	data, err := json.MarshalIndent(s.replace("", value), "", "  ")
	return append(data, '\n'), err
}

const defaultKeep = "stage,nightState,validation"

var numericKey = regexp.MustCompile(`^-?[0-9]{1,18}$`)
var stamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.([0-9]{1,9}))?(Z|[+-][0-9]{2}:[0-9]{2})?)?$`)

func cmpAbs(x, y int64) int {
	ax, ay := x, y
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	switch {
	case ax < ay:
		return -1
	case ax > ay:
		return 1
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

func parseStamp(raw string) (time.Time, bool) {
	m := stamp.FindStringSubmatch(raw)
	if m == nil {
		return time.Time{}, false
	}
	if m[1] == "" {
		t, err := time.Parse(time.DateOnly, raw)
		return t, err == nil
	}
	if m[4] != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		return t, err == nil
	}
	t, err := time.Parse("2006-01-02T15:04:05.999999999", raw)
	return t, err == nil
}

// formatStamp writes t in raw's layout: date only, fraction digits, Z or a numeric offset (+01:00).
func formatStamp(raw string, t time.Time) string {
	m := stamp.FindStringSubmatch(raw)
	if m[1] == "" {
		return t.Format(time.DateOnly)
	}
	layout := "2006-01-02T15:04:05"
	if m[3] != "" {
		layout += "." + strings.Repeat("0", len(m[3]))
	}
	switch {
	case m[4] == "Z":
		layout += "Z"
	case m[4] != "":
		layout += "-07:00"
		t = t.In(time.FixedZone("", 3600))
	}
	return t.Format(layout)
}

type substitutions struct {
	keep, used map[string]bool
	epochs     map[int64]int64
	dates      map[string]string
	numKeys    map[string]string
	seq        int
}

func (s *substitutions) collect(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			s.used[k] = true
			if numericKey.MatchString(k) {
				s.numKeys[k] = ""
			}
			s.collect(item)
		}
	case []any:
		for _, item := range x {
			s.collect(item)
		}
	case string:
		s.used[x] = true
		if _, ok := parseStamp(x); ok {
			s.dates[x] = ""
		}
	case json.Number:
		s.used[x.String()] = true
		if n, err := x.Int64(); err == nil && n >= 1e9 && n <= 4e9 {
			s.epochs[n] = 0
		}
	}
}

func (s *substitutions) number(raw string) string {
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign = "-"
	}
	suffix := ""
	if strings.ContainsAny(raw, ".eE") {
		suffix = ".5"
	}
	for {
		s.seq++
		n := sign + strconv.Itoa(10000+s.seq) + suffix
		if !s.used[n] {
			return n
		}
	}
}

func (s *substitutions) replace(key string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for _, k := range slices.Sorted(maps.Keys(x)) {
			name := k
			if n, ok := s.numKeys[k]; ok {
				name = n
			} else if !identifier.MatchString(k) {
				name = s.number("")
			}
			out[name] = s.replace(name, x[k])
		}
		return out
	case []any:
		x = x[:min(5, len(x))]
		for i, item := range x {
			x[i] = s.replace(key, item)
		}
		return x
	case json.Number:
		if n, err := x.Int64(); err == nil && s.epochs[n] != 0 {
			return s.epochs[n]
		}
		return json.Number(s.number(x.String()))
	case bool:
		return false
	case string:
		if d, ok := s.dates[x]; ok {
			return d
		}
		if s.keep[key] && !strings.HasSuffix(strings.ToLower(key), "id") && enum.MatchString(x) {
			return x
		}
		for {
			s.seq++
			value := key + "-" + strconv.Itoa(s.seq)
			if !s.used[value] {
				return value
			}
		}
	default:
		return nil
	}
}
