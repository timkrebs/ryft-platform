package store

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Codex r1 F1 (#314): coaching uses sex only under a consent version that names that use. The Strain list is a
// different purpose, so no code in this package may read it: a policy that names sex for Strain alone must leave
// coaching's resting energy, workout physiology and energy availability sex-neutral. A source scan, because the Strain
// list is a constant-backed function that a test cannot stub; at 7c477e2 n2r.go passed model.NamesSexInStrain to
// loadCoaching and this fails.
func TestCoachingNeverConsultsTheStrainSexList(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var coaching int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "NamesSexInStrain":
					t.Errorf("%s: the store reads the Strain sex list; coaching has its own (model.NamesSexInCoaching)", fset.Position(sel.Pos()))
				case "NamesSexInCoaching":
					coaching++
				}
			}
			return true
		})
	}
	if coaching == 0 {
		t.Error("nothing wires model.NamesSexInCoaching into the coaching load")
	}
}

// Codex r1 F8 (#314): a frozen forecast shaped before 1.2.0 (by the profile sex) may be served as it was but must not
// seed a new forecast. At 7c477e2 any positive frozen expenditure seeded it.
func TestFrozenTDEEFromAnOlderModelDoesNotSeed(t *testing.T) {
	day := utc("2026-11-20T00:00:00Z")
	for _, tc := range []struct {
		name   string
		frozen map[string]frozenCoachDay
		want   float64
	}{
		{"the current model", map[string]frozenCoachDay{"2026-11-18": {tdee: 2600, version: coachingModelVersion}}, 2600},
		{"1.1.0, sex-shaped", map[string]frozenCoachDay{"2026-11-18": {tdee: 3400, version: "1.1.0"}}, 0},
		{"1.0.0", map[string]frozenCoachDay{"2026-11-18": {tdee: 3400, version: "1.0.0"}}, 0},
		{"no version", map[string]frozenCoachDay{"2026-11-18": {tdee: 3400}}, 0},
		{"an older row under a newer incompatible one", map[string]frozenCoachDay{
			"2026-11-10": {tdee: 2500, version: coachingModelVersion}, "2026-11-18": {tdee: 3400, version: "1.1.0"}}, 2500},
	} {
		if got := latestFrozenTDEE(tc.frozen, day, false); got != tc.want {
			t.Errorf("%s: seed %g, want %g", tc.name, got, tc.want)
		}
	}
}

// The same through loadCoaching and the database: with sparse intake and weight the learned expenditure is carried
// forward unchanged, so a 1.1.0 row of 3400 kcal must leave the account on the prior while a 1.2.0 one seeds it. A
// gap of two days sits in the window, one past it comes from readEarlierFrozenTDEE.
func TestCoachingOlderModelTDEEFallsBackToThePrior(t *testing.T) {
	baseline := coachingBaseSeededBy(t, "", 2)
	if baseline == 3400 {
		t.Fatalf("the prior base %g equals the seed under test", baseline)
	}
	for _, gap := range []int{2, coachingHistoryDays + 1} {
		if got := coachingBaseSeededBy(t, "1.1.0", gap); got != baseline {
			t.Errorf("gap %d: a 1.1.0 row of 3400 gave base %g, want the prior's %g", gap, got, baseline)
		}
		if got := coachingBaseSeededBy(t, coachingModelVersion, gap); got != 3400 {
			t.Errorf("gap %d: a %s row of 3400 gave base %g, want 3400", gap, coachingModelVersion, got)
		}
	}
}

// coachingBaseSeededBy is the adaptive base of the day with one frozen forecast (3400 kcal, model version version;
// none when empty) the given number of days before it.
func coachingBaseSeededBy(t *testing.T, version string, gap int) float64 {
	t.Helper()
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	now := utc("2026-11-20T21:00:00Z")
	day := now.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	if version != "" {
		if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
			(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
			VALUES($1,$2::date-$4::int,'FAT_LOSS_RECOMP',$5,'none','none',3400,3400,.239,7700,'{}',$3)`,
			user, day, now.AddDate(0, 0, -gap), gap, version); err != nil {
			t.Fatal(err)
		}
	}
	var base float64
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		h, err := readN2RHistoryWith(ctx, tx, user, *p, day, day, now, false, "")
		if err != nil {
			return err
		}
		base = h.Coaching.plans[day].Adaptive.Base
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return base
}
