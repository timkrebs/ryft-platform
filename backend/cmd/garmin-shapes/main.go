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
	keys := flags.String("keep", "", "comma-separated enum keys")
	dir := flags.String("out", shapesDir, "fixture directory")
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
	counts := map[string]int{}
	total := 0
	err = store.New(pool).GarminShapes(ctx, user, func(kind string, raw []byte) error {
		if !connect.KnownKind(kind) {
			return errInvalid
		}
		data, err := synthetic(raw, keep)
		if err != nil {
			return err
		}
		counts[kind]++
		name := fmt.Sprintf("%s-%d.json", kind, counts[kind])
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
var numeric = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// UseNumber keeps integers distinct from fractions, including integers larger than a float can hold.
// Assign synthetic seconds in chronological order even when a map sorts the end before the start.
func synthetic(raw []byte, keep map[string]bool) ([]byte, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&value) != nil {
		return nil, errInvalid
	}
	s := substitutions{keep: keep, used: map[string]bool{}, epochs: map[int64]int64{}}
	s.collect(value)
	next := int64(1600000000)
	for _, sec := range slices.Sorted(maps.Keys(s.epochs)) {
		for s.used[strconv.FormatInt(next, 10)] {
			next++
		}
		s.epochs[sec] = next
		next++
	}
	data, err := json.MarshalIndent(s.replace("", value), "", "  ")
	return append(data, '\n'), err
}

type substitutions struct {
	keep, used map[string]bool
	epochs     map[int64]int64
	seq        int
}

func (s *substitutions) collect(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			s.used[k] = true
			s.collect(item)
		}
	case []any:
		for _, item := range x {
			s.collect(item)
		}
	case string:
		s.used[x] = true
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
			if numeric.MatchString(k) {
				name = s.number(k)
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
		return !x
	case string:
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
