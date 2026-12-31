package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// The owner runs it once against production with DATABASE_URL for ryft_ingest (docs/OPERATIONS.md → Garmin: replay
// the two failed rows). It prints counts and kinds only: never the account, a record id, a payload, a value, a date,
// a flag or a database error. -inventory (inventory.go) adds states, yes/no and dates, still never the rest; with
// SCORES_DATABASE_URL for ryft_api it also reads daily_scores, presence and labels only.

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

const usage = "garmin-replay: -user <uuid>, one of -check -apply -effect -inventory -from D -to D; DATABASE_URL" +
	" (-inventory: SCORES_DATABASE_URL optional)"

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	flags := flag.NewFlagSet("garmin-replay", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	account := flags.String("user", "", "one account UUID")
	check := flags.Bool("check", false, "count the failed/parse rows, read only")
	apply := flags.Bool("apply", false, "move exactly those two rows back to pending")
	effect := flags.Bool("effect", false, "count what the rows would change, read only")
	inventory := flags.Bool("inventory", false, "states and yes/no per signal, source and wake day, read only")
	from := flags.String("from", "", "the inventory's first wake day, YYYY-MM-DD")
	to := flags.String("to", "", "the inventory's last wake day, YYYY-MM-DD")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	modes := 0
	for _, on := range []bool{*check, *apply, *effect, *inventory} {
		if on {
			modes++
		}
	}
	// -from and -to belong to -inventory: both with it (in order, at most store.MaxInventoryDays), neither without.
	window := !*inventory && *from == "" && *to == ""
	if *inventory {
		_, err := store.InventoryRange(*from, *to)
		window = err == nil
	}
	user, err := uuid.Parse(*account)
	url := getenv("DATABASE_URL")
	if err != nil || user == uuid.Nil || url == "" || modes != 1 || !window {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, err := db.Connect(ctx, url, 1)
	if err != nil {
		fmt.Fprintln(stderr, "garmin-replay: no connection, nothing changed")
		return exitDatabase
	}
	defer pool.Close()
	st := store.New(pool)
	switch {
	case *check:
		return doCheck(ctx, st, user, stdout, stderr)
	case *apply:
		return doApply(ctx, st, user, stdout, stderr)
	case *inventory:
		return doInventory(ctx, st, user, *from, *to, getenv("SCORES_DATABASE_URL"), stdout, stderr)
	}
	return doEffect(ctx, st, user, stdout, stderr)
}

// The exit codes (docs/OPERATIONS.md): 0 done, 1 nothing changed (the counts say why; -inventory: no such
// account), 2 usage, 3 the database step failed (nothing changed: the transaction rolled back; run -check again).
const exitDatabase = 3

func failed(stderr io.Writer, err error) int {
	if errors.Is(err, store.ErrNotReadOnly) {
		fmt.Fprintln(stderr, "garmin-replay: needs a read-only transaction")
	} else {
		fmt.Fprintln(stderr, "garmin-replay: the database step failed, nothing changed")
	}
	return exitDatabase
}

func doCheck(ctx context.Context, st *store.Store, user uuid.UUID, stdout, stderr io.Writer) int {
	state, err := st.GarminReplayCheck(ctx, user)
	if err != nil {
		return failed(stderr, err)
	}
	// SRE R4: the account's held sleep rows from before the deploy (version 0), a count only.
	fmt.Fprintf(stdout, "%s; held from before the deploy: %d\n", stateLine(state), state.Unranked)
	if !state.Ready() {
		return 1
	}
	return 0
}

func doApply(ctx context.Context, st *store.Store, user uuid.UUID, stdout, stderr io.Writer) int {
	state, moved, err := st.GarminReplayApply(ctx, user)
	if err != nil {
		return failed(stderr, err)
	}
	if !moved {
		fmt.Fprintln(stdout, stateLine(state)+"; nothing changed")
		return 1
	}
	fmt.Fprintf(stdout, "%d rows pending again: %s; the next tick republishes them\n", total(state.Counts), kinds(state.Counts))
	return 0
}

// stateLine is rows' line with the whole hours left before the earliest row expires (rounded down, no date), and
// "too late" under store.ReplayMinLeft: "2 rows: hrv 1, sleep 1; expires in 70 h".
func stateLine(st store.ReplayState) string {
	s := rows(st.Counts)
	if total(st.Counts) > 0 {
		hours := max(int64(st.Left/time.Hour), 0)
		s += fmt.Sprintf("; expires in %d h", hours)
		if st.Left < store.ReplayMinLeft {
			s += fmt.Sprintf("; too late, under %d h left", int(store.ReplayMinLeft/time.Hour))
		}
	}
	if st.Blocked {
		s += "; account blocked"
	}
	return s
}

// nightRule is scoring's own night: its window and its pick of one source (store cannot import scoring).
var nightRule = store.NightRule{Window: scoring.NightWindow, Pick: scoring.DedupSleepSources}

func doEffect(ctx context.Context, st *store.Store, user uuid.UUID, stdout, stderr io.Writer) int {
	p := garmin.New(garmin.Config{})
	e, err := st.GarminReplayEffect(ctx, user, func(kind string, raw []byte) (connect.Records, error) {
		return p.ParseRecord(kind, raw)
	}, nightRule)
	if err != nil {
		return failed(stderr, err)
	}
	fmt.Fprintln(stdout, effectLine(e))
	return 0
}

func total(counts map[string]int) int {
	n := 0
	for _, c := range counts {
		n += c
	}
	return n
}

// kinds is "hrv 1, sleep 1": the kinds sorted, each with its count.
func kinds(counts map[string]int) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, fmt.Sprintf("%s %d", label(k), counts[k]))
	}
	return strings.Join(parts, ", ")
}

// label keeps the output to known kinds: anything else prints as "other".
func label(kind string) string {
	if connect.KnownKind(kind) {
		return kind
	}
	return "other"
}

// rows is "2 rows: hrv 1, sleep 1", or "0 rows".
func rows(counts map[string]int) string {
	n := total(counts)
	unit := "rows"
	if n == 1 {
		unit = "row"
	}
	if n == 0 {
		return "0 rows"
	}
	return fmt.Sprintf("%d %s: %s", n, unit, kinds(counts))
}

func effectLine(e store.GarminEffect) string {
	// Days queued for a rescore, not days whose score changes: scoring keeps the night with the most minutes asleep
	// (never a sum), and Garmin's RMSSD moves no score yet (effect.md, D468 step 3).
	s := fmt.Sprintf("rows: held %d (sleep %d, hrv %d), failed-parse %d; days queued for a rescore: %d; of them with an Apple Health night: %d; "+
		"with an Apple Health HRV: %d; nights %d (new %d, would win %d); replaces a stored Garmin record: %d; stale: %d; "+
		"days whose night changes: %d; hrv stored, not scored before step 4: %d; nights final %d, provisional %d",
		e.HeldSleep+e.HeldHRV, e.HeldSleep, e.HeldHRV, e.FailedParse, e.Days, e.WithNight, e.WithHRV,
		e.Nights, e.New, e.Wins, e.Replaces, e.Stale, e.NightChanges, e.HRVStored, e.Final, e.Provisional)
	if e.Unparsed > 0 {
		s += fmt.Sprintf("; not parsed %d", e.Unparsed)
	}
	return s
}
