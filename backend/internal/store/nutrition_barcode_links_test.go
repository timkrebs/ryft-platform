package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// Private barcode links (D477), against the api role (RLS on): nutritionTestStore's st runs as ryft_api, root is the
// superuser that seeds public catalog rows.

const (
	linkCodeMilk = "4012345678901" // EAN-13, GTIN 04012345678901
	linkCodeOat  = "4099999123452" // EAN-13, GTIN 04099999123452
)

func mustGTIN(t *testing.T, code string) string {
	t.Helper()
	gtin, err := nutrition.GTIN(code)
	if err != nil {
		t.Fatalf("fixture code %s: %v", code, err)
	}
	return gtin
}

// seedPublicBarcodeFood adds an active public food carrying code in market.
func seedPublicBarcodeFood(t *testing.T, root *pgxpool.Pool, name, code, market string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO nutrition.foods(id,canonical_name,brand,food_type,quality,markets) VALUES ($1,$2,'Hofmolkerei','branded','source_reported',$3)`,
			[]any{id, name, []string{market}}},
		{`INSERT INTO nutrition.food_sources(id,food_id,provider,external_id,dataset_version,license_identifier)
			VALUES ($1,$1,'ryft',$2,'test','RYFT')`, []any{id, id.String()}},
		{`INSERT INTO nutrition.barcodes(food_id,source_id,original_barcode,gtin,market) VALUES ($1,$1,$2,$3,$4)`,
			[]any{id, code, mustGTIN(t, code), market}},
	} {
		if _, err := root.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func ownLinkFood(t *testing.T, st *Store, user uuid.UUID, name string) uuid.UUID {
	t.Helper()
	f, err := st.CreateCustomFood(context.Background(), user, diaryGrant(t, st, user), model.FoodCustomInput{ClientRequestID: uuid.New(), Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return f.ID
}

func mustLink(t *testing.T, st *Store, user uuid.UUID, code, market string, food uuid.UUID) (model.FoodBarcodeLink, bool) {
	t.Helper()
	l, created, err := st.LinkFoodBarcode(context.Background(), user, diaryGrant(t, st, user),
		model.FoodBarcodeLinkInput{Barcode: code, Market: market, FoodID: food})
	if err != nil {
		t.Fatalf("link %s/%s: %v", market, food, err)
	}
	return l, created
}

func lookupCode(t *testing.T, st *Store, user uuid.UUID, code, market string, own bool) model.FoodBarcodeResult {
	t.Helper()
	out, err := st.LookupFoodBarcode(context.Background(), user, model.FoodBarcodeQuery{Barcode: code, Market: market, IncludeOwn: own})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func linkRows(t *testing.T, root *pgxpool.Pool, user uuid.UUID) int {
	t.Helper()
	var n int
	if err := root.QueryRow(context.Background(), `SELECT count(*) FROM nutrition.barcode_links WHERE user_id=$1`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// legacyBarcodeResult is FoodBarcodeResult as it was before D477: the bytes an old build gets.
type legacyBarcodeResult struct {
	GTIN       string              `json:"gtin"`
	Matches    []model.FoodSummary `json:"matches"`
	Conflicted bool                `json:"conflicted"`
	Truncated  bool                `json:"truncated"`
}

func TestBarcodeLinkPublicAndPrivateForTheSameCode(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	milk := seedPublicBarcodeFood(t, root, "Milch 1,5 %", linkCodeMilk, "DE")
	oat := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	link, created := mustLink(t, st, a, linkCodeMilk, "DE", oat)
	if !created || link.GTIN != "04012345678901" || link.Market != "DE" || link.FoodID != oat || link.ID == uuid.Nil ||
		link.LinkedAt.Location() != time.UTC {
		t.Fatalf("link: %+v created=%t", link, created)
	}
	got := lookupCode(t, st, a, linkCodeMilk, "DE", true)
	if len(got.Matches) != 1 || got.Matches[0].ID != milk || got.Conflicted || got.Truncated {
		t.Fatalf("public side changed by a private link: %+v", got)
	}
	if len(got.OwnMatches) != 1 || got.OwnMatches[0].ID != oat || got.OwnMatches[0].LinkID != link.ID ||
		got.OwnMatches[0].Name != "Haferdrink ungesüßt" || got.OwnMatches[0].Type != "custom" ||
		!got.OwnMatches[0].LinkedAt.Equal(link.LinkedAt) || got.OwnMatches[0].DefaultPortion != nil {
		t.Fatalf("own matches: %+v", got.OwnMatches)
	}
	// include_own false (or absent): the bytes of the old shape, no own_matches key.
	off := lookupCode(t, st, a, linkCodeMilk, "DE", false)
	want := mustJSON(t, legacyBarcodeResult{GTIN: off.GTIN, Matches: off.Matches, Conflicted: off.Conflicted, Truncated: off.Truncated})
	if body := mustJSON(t, off); body != want || off.OwnMatches != nil {
		t.Fatalf("include_own false:\n got %s\nwant %s", body, want)
	}
	if !off.OwnLinked || off.PublicGap() {
		t.Fatal("the own link must be read without include_own too")
	}
}

func TestBarcodeLinkUnknownCode(t *testing.T) {
	st, _, a, _ := nutritionTestStore(t)
	got := lookupCode(t, st, a, "012345678905", "DE", true)
	if body := mustJSON(t, got); body != `{"gtin":"00012345678905","matches":[],"conflicted":false,"truncated":false,"own_matches":[]}` {
		t.Fatalf("unknown code: %s", body)
	}
	if !got.PublicGap() {
		t.Fatal("an unknown code without a link is a public gap")
	}
}

func TestBarcodeLinkInvalidInput(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	grant := diaryGrant(t, st, a)
	for name, in := range map[string]model.FoodBarcodeLinkInput{
		"bad check digit": {Barcode: "4012345678902", Market: "DE", FoodID: food},
		"letters":         {Barcode: "40123456789O1", Market: "DE", FoodID: food},
		"spaces":          {Barcode: "4012345 678901", Market: "DE", FoodID: food},
		"empty barcode":   {Market: "DE", FoodID: food},
		"missing market":  {Barcode: linkCodeMilk, FoodID: food},
		"lower market":    {Barcode: linkCodeMilk, Market: "de", FoodID: food},
		"long market":     {Barcode: linkCodeMilk, Market: "DEU", FoodID: food},
		"nil food":        {Barcode: linkCodeMilk, Market: "DE"},
	} {
		if _, _, err := st.LinkFoodBarcode(context.Background(), a, grant, in); !errors.Is(err, nutrition.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if n := linkRows(t, root, a); n != 0 {
		t.Fatalf("invalid input stored %d links", n)
	}
}

func TestBarcodeLinkFoodMustBeOwnAndActive(t *testing.T) {
	st, root, a, b := nutritionTestStore(t)
	public := seedPublicBarcodeFood(t, root, "Milch 1,5 %", linkCodeMilk, "DE")
	other := ownLinkFood(t, st, b, "B's food")
	inactive := ownLinkFood(t, st, a, "Retired")
	if _, err := root.Exec(context.Background(), `UPDATE nutrition.foods SET status='inactive' WHERE id=$1`, inactive); err != nil {
		t.Fatal(err)
	}
	grant := diaryGrant(t, st, a)
	for name, food := range map[string]uuid.UUID{"public": public, "another account's": other, "unknown": uuid.New(), "inactive": inactive} {
		_, _, err := st.LinkFoodBarcode(context.Background(), a, grant, model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: food})
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s food: %v, want ErrNotFound", name, err)
		}
	}
	if n := linkRows(t, root, a); n != 0 {
		t.Fatalf("stored %d links to foods that are not the caller's", n)
	}
}

func TestBarcodeLinkTruncatedPublicKeepsOwnMatch(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	for i := range 21 {
		seedPublicBarcodeFood(t, root, fmt.Sprintf("Milch %02d", i), linkCodeMilk, "DE")
	}
	oat := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	mustLink(t, st, a, linkCodeMilk, "DE", oat)
	got := lookupCode(t, st, a, linkCodeMilk, "DE", true)
	if len(got.Matches) != 20 || !got.Truncated || !got.Conflicted {
		t.Fatalf("public: %d matches truncated=%t conflicted=%t", len(got.Matches), got.Truncated, got.Conflicted)
	}
	if len(got.OwnMatches) != 1 || got.OwnMatches[0].ID != oat {
		t.Fatalf("own match not reachable behind a truncated public list: %+v", got.OwnMatches)
	}
}

func TestBarcodeLinkLimitPerGTINAndRepeatAtTheLimit(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	var first model.FoodBarcodeLink
	for i := range 20 {
		market := "A" + string(rune('A'+i))
		l, created := mustLink(t, st, a, linkCodeOat, market, food)
		if !created {
			t.Fatalf("link %d not created", i)
		}
		if i == 0 {
			first = l
		}
	}
	_, _, err := st.LinkFoodBarcode(context.Background(), a, diaryGrant(t, st, a),
		model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: food})
	if !errors.Is(err, ErrNutritionConflict) {
		t.Fatalf("21st link on one GTIN: %v, want ErrNutritionConflict", err)
	}
	again, created := mustLink(t, st, a, linkCodeOat, "AA", food)
	if created || again != first {
		t.Fatalf("repeat at the limit: %+v created=%t, want %+v", again, created, first)
	}
	if n := linkRows(t, root, a); n != 20 {
		t.Fatalf("links = %d, want 20", n)
	}
	// own_matches is complete at the limit: the query's market first, then the newest link.
	got := lookupCode(t, st, a, linkCodeOat, "AC", true)
	if len(got.OwnMatches) != 20 || got.OwnMatches[0].Market != "AC" || got.OwnMatches[1].Market != "AT" || got.OwnMatches[19].Market != "AA" {
		t.Fatalf("own match order: first %s, second %s, last %s", got.OwnMatches[0].Market, got.OwnMatches[1].Market, got.OwnMatches[19].Market)
	}
}

// parallelLinks runs one LinkFoodBarcode per input at once and returns how many were created and how many hit a limit.
func parallelLinks(t *testing.T, st *Store, user uuid.UUID, ins []model.FoodBarcodeLinkInput) (created, conflicts int) {
	t.Helper()
	grant := diaryGrant(t, st, user)
	made, errs := make([]bool, len(ins)), make([]error, len(ins))
	var wg sync.WaitGroup
	for i := range ins {
		wg.Go(func() { _, made[i], errs[i] = st.LinkFoodBarcode(context.Background(), user, grant, ins[i]) })
	}
	wg.Wait()
	for i := range ins {
		switch {
		case errs[i] == nil && made[i]:
			created++
		case errors.Is(errs[i], ErrNutritionConflict):
			conflicts++
		default:
			t.Fatalf("link %d: created=%t %v", i, made[i], errs[i])
		}
	}
	return created, conflicts
}

// The limits hold under concurrency: RequireDiaryGrant's per-account lock (lockApply) runs the count and the insert
// of one account's links one transaction after another. Without it every transaction would count 19 (or 999) and
// insert its own key, so more than one would be created.
func TestBarcodeLinkLimitsHoldUnderConcurrency(t *testing.T) {
	st, root, a, b := nutritionTestStore(t)
	ctx := context.Background()
	const n = 8
	t.Run("per GTIN", func(t *testing.T) {
		food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
		if _, err := root.Exec(ctx, `INSERT INTO nutrition.barcode_links(id,user_id,food_id,gtin,market)
			SELECT gen_random_uuid(), $1, $2, $3, 'A' || chr(64+g) FROM generate_series(1, 19) g`, a, food, mustGTIN(t, linkCodeOat)); err != nil {
			t.Fatal(err)
		}
		ins := make([]model.FoodBarcodeLinkInput, n)
		for i := range ins {
			ins[i] = model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "B" + string(rune('A'+i)), FoodID: food}
		}
		created, conflicts := parallelLinks(t, st, a, ins)
		if created != 1 || conflicts != n-1 || linkRows(t, root, a) != 20 {
			t.Fatalf("created %d, conflicts %d, rows %d; want 1, %d, 20", created, conflicts, linkRows(t, root, a), n-1)
		}
	})
	t.Run("per account", func(t *testing.T) {
		food := ownLinkFood(t, st, b, "Haferdrink ungesüßt")
		if _, err := root.Exec(ctx, `INSERT INTO nutrition.barcode_links(id,user_id,food_id,gtin,market)
			SELECT gen_random_uuid(), $1, $2, lpad(g::text, 14, '0'), 'DE' FROM generate_series(1, 999) g`, b, food); err != nil {
			t.Fatal(err)
		}
		ins := make([]model.FoodBarcodeLinkInput, n)
		for i := range ins {
			// Codes 9000000000001… (13 digits with a valid check digit): none of the seeded GTINs.
			ins[i] = model.FoodBarcodeLinkInput{Barcode: withCheckDigit("900000000000" + string(rune('1'+i))), Market: "DE", FoodID: food}
		}
		created, conflicts := parallelLinks(t, st, b, ins)
		if created != 1 || conflicts != n-1 || linkRows(t, root, b) != 1000 {
			t.Fatalf("created %d, conflicts %d, rows %d; want 1, %d, 1000", created, conflicts, linkRows(t, root, b), n-1)
		}
	})
}

// A link whose food is no longer active is not listed, so it takes no slot under the limit of 20.
func TestBarcodeLinkLimitCountsOnlyActiveFoods(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	retired := ownLinkFood(t, st, a, "Retired")
	mustLink(t, st, a, linkCodeOat, "DE", retired)
	if _, err := root.Exec(ctx, `UPDATE nutrition.foods SET status='inactive' WHERE id=$1`, retired); err != nil {
		t.Fatal(err)
	}
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.barcode_links(id,user_id,food_id,gtin,market)
		SELECT gen_random_uuid(), $1, $2, $3, 'A' || chr(64+g) FROM generate_series(1, 19) g`, a, food, mustGTIN(t, linkCodeOat)); err != nil {
		t.Fatal(err)
	}
	if _, created := mustLink(t, st, a, linkCodeOat, "DE", food); !created {
		t.Fatal("the 20th active link was not created: the inactive food's link took a slot")
	}
	_, _, err := st.LinkFoodBarcode(ctx, a, diaryGrant(t, st, a), model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "AT", FoodID: food})
	if !errors.Is(err, ErrNutritionConflict) {
		t.Fatalf("21st active link: %v, want ErrNutritionConflict", err)
	}
	if got := lookupCode(t, st, a, linkCodeOat, "DE", true); len(got.OwnMatches) != 20 {
		t.Fatalf("own matches = %d, want 20 (the inactive food's link hidden)", len(got.OwnMatches))
	}
	// Repeat-before-checks stays: the link on the inactive food answers its stored link.
	if _, created := mustLink(t, st, a, linkCodeOat, "DE", retired); created {
		t.Fatal("a repeat of the inactive food's link must answer the stored one")
	}
}

// withCheckDigit appends the GS1 check digit to body.
func withCheckDigit(body string) string {
	sum := 0
	for i := range len(body) {
		d := int(body[len(body)-1-i] - '0')
		if i%2 == 0 {
			d *= 3
		}
		sum += d
	}
	return body + strconv.Itoa((10-sum%10)%10)
}

func TestBarcodeLinkLimitPerAccount(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.barcode_links(id,user_id,food_id,gtin,market)
		SELECT gen_random_uuid(), $1, $2, lpad(g::text, 14, '0'), 'DE' FROM generate_series(1, 999) g`, a, food); err != nil {
		t.Fatal(err)
	}
	if _, created := mustLink(t, st, a, linkCodeOat, "DE", food); !created {
		t.Fatal("the 1000th link was not created")
	}
	_, _, err := st.LinkFoodBarcode(ctx, a, diaryGrant(t, st, a), model.FoodBarcodeLinkInput{Barcode: linkCodeMilk, Market: "DE", FoodID: food})
	if !errors.Is(err, ErrNutritionConflict) {
		t.Fatalf("1001st link: %v, want ErrNutritionConflict", err)
	}
	if _, created := mustLink(t, st, a, linkCodeOat, "DE", food); created {
		t.Fatal("a repeat at the account limit must answer the stored link")
	}
	if n := linkRows(t, root, a); n != 1000 {
		t.Fatalf("links = %d, want 1000", n)
	}
}

func TestBarcodeLinkRepeatAndReplayAfterTimeout(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	in := model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: food}
	// A request whose deadline passed before it reached the database stores nothing.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := st.LinkFoodBarcode(gone, a, diaryGrant(t, st, a), in); err == nil {
		t.Fatal("a cancelled request reported success")
	}
	if n := linkRows(t, root, a); n != 0 {
		t.Fatalf("a cancelled request stored %d links", n)
	}
	first, created := mustLink(t, st, a, in.Barcode, in.Market, food)
	if !created {
		t.Fatal("first link not created")
	}
	// The answer was lost; the same request again after the first committed.
	again, created := mustLink(t, st, a, in.Barcode, in.Market, food)
	if created || again != first {
		t.Fatalf("replay: %+v created=%t, want %+v", again, created, first)
	}
	// The original barcode string is not what is stored: another form of the same GTIN is the same link.
	same, created := mustLink(t, st, a, "0"+in.Barcode, in.Market, food)
	if created || same.ID != first.ID {
		t.Fatalf("GTIN-14 form of the same code: %+v created=%t", same, created)
	}
	if n := linkRows(t, root, a); n != 1 {
		t.Fatalf("links = %d, want 1", n)
	}
}

func TestBarcodeLinkParallelRequestsStoreOneFoodAndOneLink(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	grant := diaryGrant(t, st, a)
	custom := model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Haferdrink ungesüßt"}
	const n = 8
	foods, errs := make([]uuid.UUID, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			f, err := st.CreateCustomFood(ctx, a, grant, custom)
			foods[i], errs[i] = f.ID, err
		})
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || foods[i] != foods[0] {
			t.Fatalf("custom food %d: %s %v, want %s", i, foods[i], errs[i], foods[0])
		}
	}
	var stored int
	if err := root.QueryRow(ctx, `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`, a).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("foods = %d, want 1 (%v)", stored, err)
	}
	links, made := make([]model.FoodBarcodeLink, n), make([]bool, n)
	in := model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: foods[0]}
	for i := range n {
		wg.Go(func() {
			links[i], made[i], errs[i] = st.LinkFoodBarcode(ctx, a, grant, in)
		})
	}
	wg.Wait()
	created := 0
	for i := range n {
		if errs[i] != nil || links[i] != links[0] {
			t.Fatalf("link %d: %+v %v, want %+v", i, links[i], errs[i], links[0])
		}
		if made[i] {
			created++
		}
	}
	if created != 1 || linkRows(t, root, a) != 1 {
		t.Fatalf("created %d times, %d rows; want one", created, linkRows(t, root, a))
	}
}

func TestBarcodeLinkPartialSuccessResumes(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	custom := model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Haferdrink ungesüßt"}
	stored, err := st.CreateCustomFood(ctx, a, diaryGrant(t, st, a), custom)
	if err != nil {
		t.Fatal(err)
	}
	// The link answer was lost (or refused). Resume: the same custom request, then the link.
	again, err := st.CreateCustomFood(ctx, a, diaryGrant(t, st, a), custom)
	if err != nil || again.ID != stored.ID {
		t.Fatalf("custom replay: %s %v, want %s", again.ID, err, stored.ID)
	}
	if _, created := mustLink(t, st, a, linkCodeOat, "DE", again.ID); !created {
		t.Fatal("resumed link not created")
	}
	var foods int
	if err := root.QueryRow(ctx, `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`, a).Scan(&foods); err != nil || foods != 1 {
		t.Fatalf("foods = %d (%v), want 1", foods, err)
	}
	if n := linkRows(t, root, a); n != 1 {
		t.Fatalf("links = %d, want 1", n)
	}
}

func TestBarcodeLinkUnlinkKeepsTheFood(t *testing.T) {
	st, _, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	link, _ := mustLink(t, st, a, linkCodeOat, "DE", food)
	for range 2 {
		if err := st.UnlinkFoodBarcode(ctx, a, link.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := lookupCode(t, st, a, linkCodeOat, "DE", true); len(got.OwnMatches) != 0 || got.OwnLinked {
		t.Fatalf("unlinked code still listed: %+v", got)
	}
	if _, err := st.Food(ctx, a, food); err != nil {
		t.Fatalf("unlink removed the food: %v", err)
	}
	if err := st.UnlinkFoodBarcode(ctx, a, uuid.New()); err != nil {
		t.Fatalf("unknown link ID: %v", err)
	}
}

func TestBarcodeLinkFoodAndAccountDeletionRemoveLinks(t *testing.T) {
	st, root, a, b := nutritionTestStore(t)
	ctx := context.Background()
	gone := ownLinkFood(t, st, a, "Gone")
	kept := ownLinkFood(t, st, a, "Kept")
	mustLink(t, st, a, linkCodeOat, "DE", gone)
	keptLink, _ := mustLink(t, st, a, linkCodeOat, "AT", kept)
	if _, err := root.Exec(ctx, `DELETE FROM nutrition.foods WHERE id=$1`, gone); err != nil {
		t.Fatal(err)
	}
	got := lookupCode(t, st, a, linkCodeOat, "DE", true)
	if len(got.OwnMatches) != 1 || got.OwnMatches[0].LinkID != keptLink.ID || linkRows(t, root, a) != 1 {
		t.Fatalf("food deletion: %+v, %d rows", got.OwnMatches, linkRows(t, root, a))
	}
	mustLink(t, st, b, linkCodeOat, "DE", ownLinkFood(t, st, b, "B's"))
	if err := st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}
	if n := linkRows(t, root, a); n != 0 {
		t.Fatalf("account deletion left %d links", n)
	}
	if n := linkRows(t, root, b); n != 1 {
		t.Fatalf("another account's links = %d, want 1", n)
	}
}

func TestBarcodeLinkExport(t *testing.T) {
	st, root, a, b := nutritionTestStore(t)
	ctx := context.Background()
	oat := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	first, _ := mustLink(t, st, a, linkCodeOat, "DE", oat)
	if has, err := st.HasNutritionData(ctx, a); err != nil || !has {
		t.Fatalf("HasNutritionData with a link: %t %v", has, err)
	}
	second, _ := mustLink(t, st, a, linkCodeMilk, "AT", oat)
	if _, err := root.Exec(ctx, `UPDATE nutrition.barcode_links SET created_at=created_at+interval '1 minute' WHERE id=$1`, second.ID); err != nil {
		t.Fatal(err)
	}
	page, err := st.ExportNutritionMeals(ctx, a, uuid.Nil, 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.BarcodeLinks) != 2 || page.BarcodeLinks[0].ID != first.ID || page.BarcodeLinks[1].ID != second.ID ||
		page.BarcodeLinks[0].FoodName != "Haferdrink ungesüßt" || page.BarcodeLinks[0].GTIN != "04099999123452" ||
		page.BarcodeLinks[0].Market != "DE" || page.BarcodeLinks[0].FoodID != oat || !page.BarcodeLinks[0].LinkedAt.Equal(first.LinkedAt) {
		t.Fatalf("export: %+v", page.BarcodeLinks)
	}
	empty, err := st.ExportNutritionMeals(ctx, b, uuid.Nil, 25)
	if err != nil || empty.BarcodeLinks == nil || len(empty.BarcodeLinks) != 0 {
		t.Fatalf("another account's export: %+v %v", empty.BarcodeLinks, err)
	}
	if err := st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}
	erased, err := st.ExportNutritionMeals(ctx, a, uuid.Nil, 25)
	if err != nil || len(erased.BarcodeLinks) != 0 {
		t.Fatalf("erased account exports links: %+v %v", erased.BarcodeLinks, err)
	}
}

func TestBarcodeLinkTwoAccountsAndAnAccountSwitch(t *testing.T) {
	st, root, a, b := nutritionTestStore(t)
	ctx := context.Background()
	unknownForB := mustJSON(t, lookupCode(t, st, b, linkCodeOat, "DE", true))
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	link, _ := mustLink(t, st, a, linkCodeOat, "DE", food)
	// Switch to B on the same store: A's link is invisible and unreachable.
	if got := mustJSON(t, lookupCode(t, st, b, linkCodeOat, "DE", true)); got != unknownForB {
		t.Fatalf("B's lookup of A's code:\n got %s\nwant %s", got, unknownForB)
	}
	if got := lookupCode(t, st, b, linkCodeOat, "DE", false); !got.PublicGap() {
		t.Fatal("A's private link ended B's gap")
	}
	in := model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: food}
	_, _, toA := st.LinkFoodBarcode(ctx, b, diaryGrant(t, st, b), in)
	in.FoodID = uuid.New()
	_, _, toRandom := st.LinkFoodBarcode(ctx, b, diaryGrant(t, st, b), in)
	if !errors.Is(toA, ErrNotFound) || !errors.Is(toRandom, ErrNotFound) || toA.Error() != toRandom.Error() {
		t.Fatalf("B's link to A's food: %v; to an unknown food: %v", toA, toRandom)
	}
	if err := st.UnlinkFoodBarcode(ctx, b, link.ID); err != nil {
		t.Fatal(err)
	}
	if got := lookupCode(t, st, a, linkCodeOat, "DE", true); len(got.OwnMatches) != 1 || got.OwnMatches[0].LinkID != link.ID {
		t.Fatalf("B's DELETE removed A's link: %+v", got.OwnMatches)
	}
	page, err := st.ExportNutritionMeals(ctx, b, uuid.Nil, 25)
	if err != nil || len(page.BarcodeLinks) != 0 {
		t.Fatalf("B's export: %+v %v", page.BarcodeLinks, err)
	}
	// And back to A: still exactly its own link.
	if got := lookupCode(t, st, a, linkCodeOat, "", true); len(got.OwnMatches) != 1 || linkRows(t, root, b) != 0 {
		t.Fatalf("A after the switch: %+v", got.OwnMatches)
	}
}

func TestBarcodeLinkWithdrawalBeforeTheWrite(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	grant := diaryGrant(t, st, a) // what the request read with the account
	if err := st.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	_, _, err := st.LinkFoodBarcode(ctx, a, grant, model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: food})
	if !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("link after withdrawal: %v, want ErrConsentRequired", err)
	}
	if _, _, err := st.LinkFoodBarcode(ctx, a, nil, model.FoodBarcodeLinkInput{Barcode: linkCodeOat, Market: "DE", FoodID: food}); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("link without a grant: %v", err)
	}
	if n := linkRows(t, root, a); n != 0 {
		t.Fatalf("withdrawn account stored %d links", n)
	}
}

func TestBarcodeLinkLookupSavesNoMeal(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := context.Background()
	seedPublicBarcodeFood(t, root, "Milch 1,5 %", linkCodeMilk, "DE")
	mustLink(t, st, a, linkCodeMilk, "DE", ownLinkFood(t, st, a, "Haferdrink ungesüßt"))
	count := func() int {
		var n int
		if err := root.QueryRow(ctx, `SELECT (SELECT count(*) FROM nutrition.meals WHERE user_id=$1)
			+ (SELECT count(*) FROM nutrition.meal_items i JOIN nutrition.meals m ON m.id=i.meal_id WHERE m.user_id=$1)`, a).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	for _, own := range []bool{false, true} {
		lookupCode(t, st, a, linkCodeMilk, "DE", own)
	}
	if after := count(); after != before {
		t.Fatalf("a lookup saved meals: %d → %d", before, after)
	}
}

func TestBarcodeLinkLaterPublicImportListsBoth(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	oat := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	link, _ := mustLink(t, st, a, linkCodeOat, "DE", oat)
	if got := lookupCode(t, st, a, linkCodeOat, "DE", true); len(got.Matches) != 0 || len(got.OwnMatches) != 1 || got.PublicGap() {
		t.Fatalf("before the import: %+v", got)
	}
	public := seedPublicBarcodeFood(t, root, "Haferdrink Original", linkCodeOat, "DE")
	got := lookupCode(t, st, a, linkCodeOat, "DE", true)
	if len(got.Matches) != 1 || got.Matches[0].ID != public || got.Conflicted || got.Truncated {
		t.Fatalf("public side after the import: %+v", got)
	}
	if len(got.OwnMatches) != 1 || got.OwnMatches[0].LinkID != link.ID || got.OwnMatches[0].ID != oat ||
		!got.OwnMatches[0].LinkedAt.Equal(link.LinkedAt) {
		t.Fatalf("the import touched the link: %+v", got.OwnMatches)
	}
	var public14 int
	if err := root.QueryRow(context.Background(), `SELECT count(*) FROM nutrition.barcodes WHERE gtin=$1`, link.GTIN).Scan(&public14); err != nil || public14 != 1 {
		t.Fatalf("nutrition.barcodes rows = %d (%v): a private link must never be written there", public14, err)
	}
}

func TestBarcodeLinkPublicGap(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	food := ownLinkFood(t, st, a, "Haferdrink ungesüßt")
	if got := lookupCode(t, st, a, linkCodeOat, "DE", false); !got.PublicGap() {
		t.Fatal("no public match and no link: a gap")
	}
	mustLink(t, st, a, linkCodeOat, "AT", food) // another market: the link still counts for every market
	for _, own := range []bool{false, true} {
		if got := lookupCode(t, st, a, linkCodeOat, "DE", own); got.PublicGap() {
			t.Fatalf("include_own=%t: an own link is not a public gap", own)
		}
	}
	seedPublicBarcodeFood(t, root, "Milch 1,5 %", linkCodeMilk, "DE")
	if got := lookupCode(t, st, a, linkCodeMilk, "DE", false); got.PublicGap() {
		t.Fatal("a public match is not a gap")
	}
}
