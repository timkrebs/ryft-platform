package store

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

const (
	gapFlag   = "nutrition.catalog_gaps"
	gapNaming = "2027-01-15" // the first text that names the counting, in these tests
)

// gapRolePool is the test database as one service role: the functions' grants are what is tested.
func gapRolePool(t *testing.T, base *pgxpool.Pool, role string) *pgxpool.Pool {
	t.Helper()
	cfg := base.Config()
	cfg.MaxConns = 2
	register := cfg.AfterConnect
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		if register != nil {
			if err := register(ctx, c); err != nil {
				return err
			}
		}
		_, err := c.Exec(ctx, "SET ROLE "+pgx.Identifier{role}.Sanitize())
		return err
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type gapRig struct {
	t        *testing.T
	root     *Store // the owner: fixtures and the flag
	pool     *pgxpool.Pool
	api, etl *Store
	key      *nutrition.GapKey
	used     map[int]bool // registers taken by rig.accounts, so the counts below are exact
}

func newGapRig(t *testing.T) *gapRig {
	t.Helper()
	root, pool := testStore(t)
	key, err := nutrition.NewGapKey(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return &gapRig{t: t, root: root, pool: pool, api: New(gapRolePool(t, pool, "ryft_api")),
		etl: New(gapRolePool(t, pool, "ryft_nutrition_etl")), key: key, used: map[int]bool{}}
}

// account is a new account with a grant of policy ("" for none), in a register no other rig account holds.
func (r *gapRig) account(policy string) uuid.UUID {
	r.t.Helper()
	for {
		id := uuid.New()
		reg, _ := r.key.Slot(id)
		if r.used[reg] {
			continue
		}
		r.used[reg] = true
		if _, err := r.root.EnsureUser(r.t.Context(), Identity{ID: id}); err != nil {
			r.t.Fatal(err)
		}
		if policy != "" {
			if err := r.root.GrantConsent(r.t.Context(), id, policy, nil); err != nil {
				r.t.Fatal(err)
			}
		}
		return id
	}
}

func (r *gapRig) flag(enabled bool, pct int, allow ...uuid.UUID) {
	r.t.Helper()
	if _, _, err := r.root.PutFlag(r.t.Context(), model.FeatureFlag{Key: gapFlag, Enabled: enabled, RolloutPct: pct, AllowUserIDs: allow}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *gapRig) gapWith(key *nutrition.GapKey, user uuid.UUID, gtin string) CatalogGap {
	reg, rank := key.Slot(user)
	return CatalogGap{User: user, GTIN: gtin, KeyID: key.ID(), Register: reg, Rank: rank, MinPolicyVersion: gapNaming}
}

func (r *gapRig) count(user uuid.UUID, gtin string) string {
	r.t.Helper()
	out, err := r.api.CountCatalogGap(r.t.Context(), r.gapWith(r.key, user, gtin))
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

// registers is the stored sketch of gtin this month, nil without a row.
func (r *gapRig) registers(gtin string) []byte {
	r.t.Helper()
	var regs []byte
	err := r.pool.QueryRow(r.t.Context(), `SELECT registers FROM nutrition.catalog_gaps WHERE gtin=$1 AND key_id=$2`, gtin, r.key.ID()).Scan(&regs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return regs
}

func (r *gapRig) rows() int {
	r.t.Helper()
	return count(r.t, r.pool, `SELECT count(*) FROM nutrition.catalog_gaps`)
}

func nonZero(regs []byte) int {
	n := 0
	for _, b := range regs {
		if b != 0 {
			n++
		}
	}
	return n
}

// The switch (flags class): absent, disabled, or a partial rollout is off and writes nothing; on (rollout 100) counts;
// an allow-list counts nobody (migrate_catalog_gaps_test pins every combination). Turning it off writes nothing more and deletes nothing.
func TestCatalogGapSwitch(t *testing.T) {
	r := newGapRig(t)
	a, b := r.account(gapNaming), r.account(gapNaming)
	const gtin = "04006040197012"
	if got := r.count(a, gtin); got != CatalogGapOff || r.rows() != 0 {
		t.Fatalf("absent flag: %s, %d rows", got, r.rows())
	}
	r.flag(false, 100)
	if got := r.count(a, gtin); got != CatalogGapOff || r.rows() != 0 {
		t.Fatalf("disabled flag: %s, %d rows", got, r.rows())
	}
	r.flag(true, 50)
	if got := r.count(a, gtin); got != CatalogGapOff || r.rows() != 0 {
		t.Fatalf("a partial rollout is off: %s, %d rows", got, r.rows())
	}
	r.flag(true, 0, b)
	if got := r.count(b, gtin); got != CatalogGapOff || r.rows() != 0 {
		t.Fatalf("an allow-list counts nobody, not even its account: %s, %d rows", got, r.rows())
	}
	r.flag(true, 100)
	if got := r.count(a, gtin); got != CatalogGapCounted || nonZero(r.registers(gtin)) != 1 {
		t.Fatalf("on: %s", got)
	}
	if got := r.count(b, gtin); got != CatalogGapCounted || nonZero(r.registers(gtin)) != 2 {
		t.Fatalf("on, a second account: %s", got)
	}
	before := r.registers(gtin)
	r.flag(false, 100)
	if got := r.count(r.account(gapNaming), gtin); got != CatalogGapOff {
		t.Errorf("turned off: %s", got)
	}
	if !bytes.Equal(r.registers(gtin), before) || r.rows() != 1 {
		t.Error("turning the switch off changed or deleted the sketch")
	}
}

// Consent: only an account whose consent in force is of the naming version or later is counted, checked in the
// counting statement; a withdrawal stops it at once; an empty or malformed naming version counts nobody.
func TestCatalogGapConsent(t *testing.T) {
	r := newGapRig(t)
	r.flag(true, 100)
	named, later, older, none := r.account(gapNaming), r.account("2027-03-01"), r.account("2026-12-17"), r.account("")
	const gtin = "04006040197012"
	for _, tc := range []struct {
		user uuid.UUID
		want string
	}{{older, CatalogGapNoConsent}, {none, CatalogGapNoConsent}, {named, CatalogGapCounted}, {later, CatalogGapCounted}} {
		if got := r.count(tc.user, gtin); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.user, got, tc.want)
		}
	}
	if n := nonZero(r.registers(gtin)); n != 2 {
		t.Fatalf("%d accounts in the sketch, want the two with consent", n)
	}
	for _, min := range []string{"", "latest", "2027-1-15"} {
		g := r.gapWith(r.key, named, "00012345678905")
		g.MinPolicyVersion = min
		if got, err := r.api.CountCatalogGap(t.Context(), g); err != nil || got != CatalogGapNoConsent {
			t.Errorf("naming version %q: %s %v", min, got, err)
		}
	}
	if err := r.root.RevokeConsent(t.Context(), named); err != nil {
		t.Fatal(err)
	}
	before := r.registers(gtin)
	if got := r.count(named, "00012345678905"); got != CatalogGapNoConsent {
		t.Errorf("after the withdrawal: %s", got)
	}
	if got := r.count(named, gtin); got != CatalogGapNoConsent || !bytes.Equal(r.registers(gtin), before) {
		t.Errorf("after the withdrawal the sketch moved: %s", got)
	}
	if r.registers("00012345678905") != nil {
		t.Error("a withdrawn account made a row")
	}
	// A new grant of an older text does not bring it back.
	if err := r.root.GrantConsent(t.Context(), named, "2026-12-17", nil); err != nil {
		t.Fatal(err)
	}
	if got := r.count(named, gtin); got != CatalogGapNoConsent {
		t.Errorf("a grant of an older text: %s", got)
	}
}

// Account switch: two accounts are two, the same account twice (any session, any device: only the account is read)
// is one. The row holds four columns and none of them is the account.
func TestCatalogGapCountsAccountsNotLookups(t *testing.T) {
	r := newGapRig(t)
	r.flag(true, 100)
	a, b := r.account(gapNaming), r.account(gapNaming)
	const gtin = "04006040197012"
	for _, u := range []uuid.UUID{a, a, a, b, b} {
		if got := r.count(u, gtin); got != CatalogGapCounted {
			t.Fatal(got)
		}
	}
	regs := r.registers(gtin)
	if n := nonZero(regs); n != 2 {
		t.Fatalf("%d registers set, want 2 (two accounts)", n)
	}
	for _, u := range []uuid.UUID{a, b} {
		reg, rank := r.key.Slot(u)
		if int(regs[reg]) != rank {
			t.Errorf("register %d holds %d, want rank %d", reg, regs[reg], rank)
		}
	}
	var cols []string
	var thisMonth bool
	if err := r.pool.QueryRow(t.Context(), `SELECT
		(SELECT array_agg(column_name::text ORDER BY ordinal_position) FROM information_schema.columns
		 WHERE table_schema='nutrition' AND table_name='catalog_gaps'),
		(SELECT bool_and(month = date_trunc('month', now() AT TIME ZONE 'UTC')::date) FROM nutrition.catalog_gaps)`).
		Scan(&cols, &thisMonth); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cols, []string{"gtin", "month", "key_id", "registers"}) {
		t.Errorf("columns %v: no account, time, device, address or query", cols)
	}
	if !thisMonth {
		t.Error("a row is not keyed by this calendar month")
	}
	if r.rows() != 1 {
		t.Errorf("%d rows for one GTIN and month", r.rows())
	}
}

// Retention: the current month and the two before stay, older months go; the report never reads beyond the window
// even before a purge ran. The api can purge and count but read nothing; the ETL role can read the report only.
func TestCatalogGapRetentionAndRoles(t *testing.T) {
	r := newGapRig(t)
	ctx := t.Context()
	full := bytes.Repeat([]byte{3}, nutrition.GapRegisters) // about 1,400 accounts
	for i, back := range []int{0, 2, 3, 7} {
		if _, err := r.pool.Exec(ctx, `INSERT INTO nutrition.catalog_gaps (gtin, month, key_id, registers)
			VALUES ($1, (date_trunc('month', now() AT TIME ZONE 'UTC') - make_interval(months => $2))::date, $3, $4)`,
			"0400604019701"+string(rune('0'+i)), back, r.key.ID(), full); err != nil {
			t.Fatal(err)
		}
	}
	gaps, err := r.etl.CatalogGaps(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, g := range gaps {
		listed = append(listed, g.GTIN)
		if g.Accounts != "500+" || g.MonthsSeen != 1 {
			t.Errorf("%+v", g)
		}
	}
	if !slices.Equal(listed, []string{"04006040197010", "04006040197011"}) {
		t.Errorf("listed %v, want the two months inside the window", listed)
	}
	n, err := r.api.PurgeCatalogGaps(ctx)
	if err != nil || n != 2 {
		t.Fatalf("purged %d, %v; want the two months outside the window", n, err)
	}
	if n, err := r.api.PurgeCatalogGaps(ctx); err != nil || n != 0 {
		t.Errorf("a second purge: %d %v", n, err)
	}
	if r.rows() != 2 {
		t.Errorf("%d rows left", r.rows())
	}

	denied := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = r.api.CatalogGaps(ctx, 5)
	denied("the api reads the report", err)
	_, err = r.api.pool.Exec(ctx, `SELECT count(*) FROM nutrition.catalog_gaps`)
	denied("the api reads the table", err)
	_, err = r.etl.pool.Exec(ctx, `SELECT count(*) FROM nutrition.catalog_gaps`)
	denied("the ETL role reads the table", err)
	_, err = r.etl.CountCatalogGap(ctx, r.gapWith(r.key, uuid.New(), "04006040197012"))
	denied("the ETL role counts", err)
	_, err = r.etl.PurgeCatalogGaps(ctx)
	denied("the ETL role purges", err)
}

// k-anonymity: a GTIN is listed only from k estimated accounts, as a bucket; four accounts never are; k below 5 is
// refused; sketches of two keys are never merged (a rotation under-counts, it never adds the same account twice).
func TestCatalogGapReportKeepsK(t *testing.T) {
	r := newGapRig(t)
	r.flag(true, 100)
	ctx := t.Context()
	const five, four, split = "04006040197012", "00012345678905", "05449000000996"
	other, err := nutrition.NewGapKey(bytes.Repeat([]byte{0x43}, 32))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		u := r.account(gapNaming)
		r.count(u, five)
		if i < 4 {
			r.count(u, four)
		}
		// Three accounts under each key: six counts, but no key's sketch reaches five.
		key := r.key
		if i >= 3 {
			key = other
		}
		if out, err := r.api.CountCatalogGap(ctx, r.gapWith(key, u, split)); err != nil || out != CatalogGapCounted {
			t.Fatal(out, err)
		}
	}
	extra := r.account(gapNaming)
	if out, err := r.api.CountCatalogGap(ctx, r.gapWith(other, extra, split)); err != nil || out != CatalogGapCounted {
		t.Fatal(out, err)
	}
	gaps, err := r.etl.CatalogGaps(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(gaps) != 1 || gaps[0] != (CatalogGapRow{GTIN: five, Accounts: "5-9", MonthsSeen: 1}) {
		t.Errorf("gap list %+v, want only %s as 5-9", gaps, five)
	}
	if gaps, err := r.etl.CatalogGaps(ctx, 6); err != nil || len(gaps) != 0 {
		t.Errorf("k=6: %+v %v", gaps, err)
	}
	for _, k := range []int{4, 1, 0, -1} {
		if _, err := r.etl.CatalogGaps(ctx, k); err == nil {
			t.Errorf("k=%d was taken", k)
		}
	}
}

// The function checks its input: no out-of-range slot, malformed GTIN or key id reaches the table.
func TestCatalogGapRefusesMalformedInput(t *testing.T) {
	r := newGapRig(t)
	r.flag(true, 100)
	u := r.account(gapNaming)
	good := r.gapWith(r.key, u, "04006040197012")
	for name, change := range map[string]func(*CatalogGap){
		"gtin of 13":   func(g *CatalogGap) { g.GTIN = "4006040197012" },
		"gtin letters": func(g *CatalogGap) { g.GTIN = "0400604019701x" },
		"key id":       func(g *CatalogGap) { g.KeyID = []byte{1, 2, 3} },
		"register":     func(g *CatalogGap) { g.Register = 256 },
		"rank 0":       func(g *CatalogGap) { g.Rank = 0 },
		"rank 58":      func(g *CatalogGap) { g.Rank = 58 },
	} {
		g := good
		change(&g)
		if _, err := r.api.CountCatalogGap(t.Context(), g); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if r.rows() != 0 {
		t.Errorf("%d rows from malformed input", r.rows())
	}
}
