package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
)

// Private barcode links through the api handler (D477; docs/API.md → Nutrition → Private barcodes). The rig's pool is
// the superuser: the store tests (internal/store/nutrition_barcode_links_test.go) cover the api role and RLS.

const (
	apiCodeMilk = "4012345678901" // GTIN 04012345678901
	apiCodeOat  = "4099999123452" // GTIN 04099999123452
	apiGTINOat  = "04099999123452"
	linksPath   = nutritionPrefix + "/foods/barcode/links"
	lookupPath  = nutritionPrefix + "/foods/barcode"
)

func seedPublicFood(t *testing.T, rig *nutritionRig, name, code, gtin, market string, kcalPer100 float64) uuid.UUID {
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
			[]any{id, code, gtin, market}},
		{`INSERT INTO nutrition.nutrient_values(food_id,source_id,code,amount,reference_amount,reference_unit,method,quality)
			VALUES ($1,$1,'energy_kcal',$2,100,'ml','reported','source_reported')`, []any{id, kcalPer100}},
	} {
		if _, err := rig.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// linkRig is a nutrition rig with the diary flag on for the given accounts.
func linkRig(t *testing.T, accounts int) (*nutritionRig, []uuid.UUID) {
	t.Helper()
	rig := newNutritionRig(t)
	users := make([]uuid.UUID, accounts)
	for i := range users {
		users[i] = rig.account()
	}
	setDiaryFlag(t, rig, true, users...)
	return rig, users
}

func setDiaryFlag(t *testing.T, rig *nutritionRig, on bool, users ...uuid.UUID) {
	t.Helper()
	if _, _, err := rig.st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: on, AllowUserIDs: users}); err != nil {
		t.Fatal(err)
	}
}

func (rig *nutritionRig) expect(user uuid.UUID, method, path string, body any, want int) *httptest.ResponseRecorder {
	rig.t.Helper()
	r := rig.do(user, method, path, body)
	if r.Code != want {
		rig.t.Fatalf("%s %s: %d %s, want %d", method, path, r.Code, r.Body, want)
	}
	return r
}

func decodeInto[T any](t *testing.T, r *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v", r.Body, err)
	}
	return out
}

func (rig *nutritionRig) customFood(user uuid.UUID, body map[string]any) model.FoodDetail {
	rig.t.Helper()
	return decodeInto[model.FoodDetail](rig.t, rig.expect(user, http.MethodPost, nutritionPrefix+"/foods/custom", body, http.StatusOK))
}

func linkCount(t *testing.T, rig *nutritionRig, user uuid.UUID) int {
	t.Helper()
	var n int
	if err := rig.pool.QueryRow(context.Background(), `SELECT count(*) FROM nutrition.barcode_links WHERE user_id=$1`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// apiErrorText is an error body without its request ID: two refusals compare equal when only that differs.
func apiErrorText(t *testing.T, r *httptest.ResponseRecorder) string {
	t.Helper()
	e := decodeInto[model.APIError](t, r)
	code := ""
	if e.Code != nil {
		code = *e.Code
	}
	return e.Error + "|" + code
}

func TestBarcodeLinkRoutes(t *testing.T) {
	rig, users := linkRig(t, 2)
	a, b := users[0], users[1]
	food := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"})
	in := model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: food.ID}

	first := rig.expect(a, http.MethodPost, linksPath, in, http.StatusCreated)
	link := decodeInto[model.FoodBarcodeLink](t, first)
	if first.Header().Get(model.HeaderAlreadyStored) != "" || first.Header().Get("Cache-Control") != "no-store" ||
		link.GTIN != apiGTINOat || link.FoodID != food.ID || link.Market != "DE" {
		t.Fatalf("created: %v %s", first.Header(), first.Body)
	}
	repeat := rig.expect(a, http.MethodPost, linksPath, in, http.StatusOK)
	if repeat.Header().Get(model.HeaderAlreadyStored) != "true" || !bytes.Equal(repeat.Body.Bytes(), first.Body.Bytes()) {
		t.Fatalf("repeat: %v %s, want the first body %s", repeat.Header(), repeat.Body, first.Body)
	}

	// 422: barcode, market, food_id; 400: the strict body.
	for name, body := range map[string]any{
		"bad check digit": model.FoodBarcodeLinkInput{Barcode: "4099999123453", Market: "DE", FoodID: food.ID},
		"empty market":    model.FoodBarcodeLinkInput{Barcode: apiCodeOat, FoodID: food.ID},
		"lower market":    model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "de", FoodID: food.ID},
		"missing food":    `{"barcode":"` + apiCodeOat + `","market":"DE"}`,
		"nil food":        model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE"},
	} {
		r := rig.do(a, http.MethodPost, linksPath, body)
		if r.Code != http.StatusUnprocessableEntity || apiErrorText(t, r) != "invalid nutrition input|" {
			t.Errorf("%s: %d %s, want 422", name, r.Code, r.Body)
		}
	}
	for name, body := range map[string]string{
		"not json":      `{"barcode":`,
		"two values":    `{} {}`,
		"unknown field": `{"barcode":"` + apiCodeOat + `","market":"DE","food_id":"` + food.ID.String() + `","user_id":"` + b.String() + `"}`,
		"food not uuid": `{"barcode":"` + apiCodeOat + `","market":"DE","food_id":"x"}`,
	} {
		if r := rig.do(a, http.MethodPost, linksPath, body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, r.Code, r.Body)
		}
	}

	// Another account: A's food is an unknown food, A's link ID an unknown ID, A's code an unknown code.
	toA := rig.expect(b, http.MethodPost, linksPath, in, http.StatusNotFound)
	toRandom := rig.expect(b, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: uuid.New()}, http.StatusNotFound)
	if apiErrorText(t, toA) != apiErrorText(t, toRandom) || apiErrorText(t, toA) != "not found|" {
		t.Fatalf("B's link to A's food %s differs from an unknown food %s", toA.Body, toRandom.Body)
	}
	rig.expect(b, http.MethodDelete, linksPath+"/"+link.ID.String(), nil, http.StatusNoContent)
	own := decodeInto[model.FoodBarcodeResult](t, rig.expect(a, http.MethodPost, lookupPath, model.FoodBarcodeQuery{Barcode: apiCodeOat, Market: "DE", IncludeOwn: true}, http.StatusOK))
	if len(own.OwnMatches) != 1 || own.OwnMatches[0].LinkID != link.ID {
		t.Fatalf("B's DELETE removed A's link: %+v", own)
	}

	// Malformed IDs are 404 like the favourite's DELETE; a valid one is 204, every time.
	for _, id := range []string{"not-a-uuid", uuid.Nil.String()} {
		rig.expect(a, http.MethodDelete, linksPath+"/"+id, nil, http.StatusNotFound)
	}
	for range 2 {
		rig.expect(a, http.MethodDelete, linksPath+"/"+link.ID.String(), nil, http.StatusNoContent)
	}
	rig.expect(a, http.MethodDelete, linksPath+"/"+uuid.NewString(), nil, http.StatusNoContent)
	gone := decodeInto[model.FoodBarcodeResult](t, rig.expect(a, http.MethodPost, lookupPath, model.FoodBarcodeQuery{Barcode: apiCodeOat, Market: "DE", IncludeOwn: true}, http.StatusOK))
	if gone.OwnMatches == nil || len(gone.OwnMatches) != 0 {
		t.Fatalf("after unlink: %+v", gone)
	}
	rig.expect(a, http.MethodGet, nutritionPrefix+"/foods/"+food.ID.String(), nil, http.StatusOK) // the food stays

	// The flags off: the write is 404, the DELETE still 204.
	relink := decodeInto[model.FoodBarcodeLink](t, rig.expect(a, http.MethodPost, linksPath, in, http.StatusCreated))
	setDiaryFlag(t, rig, false, a, b)
	rig.expect(a, http.MethodPost, linksPath, in, http.StatusNotFound)
	rig.expect(a, http.MethodDelete, linksPath+"/"+relink.ID.String(), nil, http.StatusNoContent)
	if n := linkCount(t, rig, a); n != 0 {
		t.Fatalf("DELETE with the flags off left %d links", n)
	}
}

func TestBarcodeLinkConsentAndLimitAnswers(t *testing.T) {
	rig, users := linkRig(t, 1)
	a := users[0]
	noConsent := rig.account(true)
	setDiaryFlag(t, rig, true, a, noConsent)
	food := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"})
	r := rig.expect(noConsent, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: uuid.New()}, http.StatusForbidden)
	if errorCode(t, r.Body.Bytes()) != model.CodeConsentRequired {
		t.Fatalf("no consent: %s", r.Body)
	}
	// 20 links on the GTIN already: 409 with the nutrition conflict body; a repeat at the limit is still 200.
	if _, err := rig.pool.Exec(context.Background(), `INSERT INTO nutrition.barcode_links(id,user_id,food_id,gtin,market)
		SELECT gen_random_uuid(), $1, $2, $3, 'A' || chr(64+g) FROM generate_series(1, 20) g`, a, food.ID, apiGTINOat); err != nil {
		t.Fatal(err)
	}
	over := rig.expect(a, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: food.ID}, http.StatusConflict)
	if apiErrorText(t, over) != "nutrition revision or request conflicts with a saved record|" {
		t.Fatalf("limit: %s", over.Body)
	}
	at := rig.expect(a, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "AA", FoodID: food.ID}, http.StatusOK)
	if at.Header().Get(model.HeaderAlreadyStored) != "true" || linkCount(t, rig, a) != 20 {
		t.Fatalf("repeat at the limit: %v %s", at.Header(), at.Body)
	}
}

// D469: a blocked account's link write is refused (403 account_blocked); its DELETE is on the narrow path and erases.
func TestBarcodeLinkBlockedAccountKeepsTheDelete(t *testing.T) {
	rig, users := linkRig(t, 1)
	a := users[0]
	food := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"})
	in := model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: food.ID}
	link := decodeInto[model.FoodBarcodeLink](t, rig.expect(a, http.MethodPost, linksPath, in, http.StatusCreated))
	if _, err := rig.pool.Exec(t.Context(), `UPDATE users SET blocked_at=now() WHERE id=$1`, a); err != nil {
		t.Fatal(err)
	}
	refused := rig.expect(a, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: apiCodeMilk, Market: "DE", FoodID: food.ID}, http.StatusForbidden)
	if errorCode(t, refused.Body.Bytes()) != model.CodeAccountBlocked {
		t.Fatalf("blocked link write: %s", refused.Body)
	}
	rig.expect(a, http.MethodDelete, linksPath+"/"+link.ID.String(), nil, http.StatusNoContent)
	if n := linkCount(t, rig, a); n != 0 {
		t.Fatalf("blocked account's DELETE left %d links", n)
	}
}

// The #345 pattern (TestNutritionPilotRequiresNamingPolicy's glucose route): the consent is withdrawn while the
// handler reads the body, after the account was loaded with its grant. The write transaction sees it.
func TestBarcodeLinkWithdrawalDuringTheWrite(t *testing.T) {
	rig, users := linkRig(t, 1)
	a := users[0]
	food := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"})
	payload := strings.NewReader(`{"barcode":"` + apiCodeOat + `","market":"DE","food_id":"` + food.ID.String() + `"}`)
	req := httptest.NewRequest(http.MethodPost, linksPath, nil)
	req.Header.Set("Authorization", "Bearer "+a.String())
	req.ContentLength = int64(payload.Len())
	read := false
	req.Body = io.NopCloser(hydrationReadFunc(func(p []byte) (int, error) {
		if !read {
			if err := rig.st.RevokeConsent(t.Context(), a); err != nil {
				t.Fatal(err)
			}
		}
		read = true
		return payload.Read(p)
	}))
	res := httptest.NewRecorder()
	rig.srv.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || errorCode(t, res.Body.Bytes()) != model.CodeConsentRequired || !read {
		t.Fatalf("withdrawal during the link write: read=%t, %d %s", read, res.Code, res.Body)
	}
	if n := linkCount(t, rig, a); n != 0 {
		t.Fatalf("links = %d, want 0", n)
	}
}

func TestBarcodeLookupIncludeOwnBytes(t *testing.T) {
	rig, users := linkRig(t, 2)
	a, b := users[0], users[1]
	seedPublicFood(t, rig, "Milch 1,5 %", apiCodeMilk, "04012345678901", "DE", 47)
	lookup := func(user uuid.UUID, body string) []byte {
		t.Helper()
		return rig.expect(user, http.MethodPost, lookupPath, body, http.StatusOK).Body.Bytes()
	}
	legacy := lookup(a, `{"barcode":"`+apiCodeMilk+`","market":"DE"}`)
	unknownForB := lookup(b, `{"barcode":"`+apiCodeOat+`","market":"DE","include_own":true}`)
	food := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"})
	for _, code := range []string{apiCodeMilk, apiCodeOat} {
		rig.expect(a, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: code, Market: "DE", FoodID: food.ID}, http.StatusCreated)
	}
	// An old build (no include_own) and include_own false: today's bytes, though A now has a link of the code.
	for _, body := range []string{`{"barcode":"` + apiCodeMilk + `","market":"DE"}`, `{"barcode":"` + apiCodeMilk + `","market":"DE","include_own":false}`} {
		if got := lookup(a, body); !bytes.Equal(got, legacy) {
			t.Fatalf("%s:\n got %s\nwant %s", body, got, legacy)
		}
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(legacy, &keys); err != nil || len(keys) != 4 || keys["own_matches"] != nil {
		t.Fatalf("legacy keys: %s", legacy)
	}
	with := decodeInto[model.FoodBarcodeResult](t, rig.expect(a, http.MethodPost, lookupPath, model.FoodBarcodeQuery{Barcode: apiCodeMilk, Market: "DE", IncludeOwn: true}, http.StatusOK))
	if len(with.Matches) != 1 || with.Conflicted || len(with.OwnMatches) != 1 || with.OwnMatches[0].ID != food.ID {
		t.Fatalf("public and own: %+v", with)
	}
	// B, after A linked the code: exactly the bytes of an unknown code.
	if got := lookup(b, `{"barcode":"`+apiCodeOat+`","market":"DE","include_own":true}`); !bytes.Equal(got, unknownForB) {
		t.Fatalf("B's lookup of A's code:\n got %s\nwant %s", got, unknownForB)
	}
	if !bytes.Contains(unknownForB, []byte(`"matches":[],"conflicted":false,"truncated":false,"own_matches":[]`)) {
		t.Fatalf("unknown with include_own: %s", unknownForB)
	}
	// The metric: only own links is "own"; nothing names the code.
	ownBefore := testutil.ToFloat64(metrics.NutritionBarcode.WithLabelValues("own"))
	lookup(a, `{"barcode":"`+apiCodeOat+`","market":"DE"}`)
	if got := testutil.ToFloat64(metrics.NutritionBarcode.WithLabelValues("own")); got != ownBefore+1 {
		t.Fatalf("own lookups = %v, want %v", got, ownBefore+1)
	}
	// Invalid input on the lookup stays 422.
	rig.expect(a, http.MethodPost, lookupPath, `{"barcode":"4099999123453","include_own":true}`, http.StatusUnprocessableEntity)
}

func TestBarcodeLinkParallelThroughTheHandler(t *testing.T) {
	rig, users := linkRig(t, 1)
	a := users[0]
	custom := map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"}
	const n = 8
	codes, bodies := make([]int, n), make([][]byte, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			r := rig.do(a, http.MethodPost, nutritionPrefix+"/foods/custom", custom)
			codes[i], bodies[i] = r.Code, r.Body.Bytes()
		})
	}
	wg.Wait()
	var food model.FoodDetail
	for i := range n {
		var f model.FoodDetail
		if codes[i] != http.StatusOK || json.Unmarshal(bodies[i], &f) != nil || (i > 0 && f.ID != food.ID) {
			t.Fatalf("custom %d: %d %s", i, codes[i], bodies[i])
		}
		food = f
	}
	in := model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: food.ID}
	headers := make([]string, n)
	for i := range n {
		wg.Go(func() {
			r := rig.do(a, http.MethodPost, linksPath, in)
			codes[i], bodies[i], headers[i] = r.Code, r.Body.Bytes(), r.Header().Get(model.HeaderAlreadyStored)
		})
	}
	wg.Wait()
	created := 0
	for i := range n {
		switch {
		case codes[i] == http.StatusCreated && headers[i] == "":
			created++
		case codes[i] == http.StatusOK && headers[i] == "true":
		default:
			t.Fatalf("link %d: %d %q %s", i, codes[i], headers[i], bodies[i])
		}
		if !bytes.Equal(bodies[i], bodies[0]) {
			t.Fatalf("link %d answered another link: %s vs %s", i, bodies[i], bodies[0])
		}
	}
	var foods int
	if err := rig.pool.QueryRow(t.Context(), `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`, a).Scan(&foods); err != nil || foods != 1 {
		t.Fatalf("foods = %d (%v)", foods, err)
	}
	if created != 1 || linkCount(t, rig, a) != 1 {
		t.Fatalf("created %d, rows %d; want one", created, linkCount(t, rig, a))
	}
}

func TestBarcodeLinkLogsNeverNameTheCode(t *testing.T) {
	rig, users := linkRig(t, 1)
	a := users[0]
	food := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt"})
	in := model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: food.ID}
	link := decodeInto[model.FoodBarcodeLink](t, rig.expect(a, http.MethodPost, linksPath, in, http.StatusCreated))
	rig.expect(a, http.MethodPost, linksPath, in, http.StatusOK)
	rig.expect(a, http.MethodPost, linksPath, model.FoodBarcodeLinkInput{Barcode: "4099999123453", Market: "DE", FoodID: food.ID}, http.StatusUnprocessableEntity)
	rig.expect(a, http.MethodPost, lookupPath, model.FoodBarcodeQuery{Barcode: apiCodeOat, Market: "DE", IncludeOwn: true}, http.StatusOK)
	rig.expect(a, http.MethodDelete, linksPath+"/"+link.ID.String(), nil, http.StatusNoContent)
	logs := rig.logs.String()
	for _, secret := range []string{apiCodeOat, apiGTINOat, "409999912345", link.ID.String(), food.ID.String()} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs name %q:\n%s", secret, logs)
		}
	}
	paths := 0
	for line := range strings.SplitSeq(strings.TrimSpace(logs), "\n") {
		var entry struct {
			Msg  string `json:"msg"`
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Msg != "http" {
			continue
		}
		if entry.Path != nutritionPrefix && entry.Path != "POST "+linksPath && entry.Path != "POST "+lookupPath &&
			entry.Path != "POST "+nutritionPrefix+"/foods/custom" {
			t.Errorf("access log path %q", entry.Path)
		}
		if entry.Path == nutritionPrefix {
			paths++
		}
	}
	if paths != 1 {
		t.Fatalf("the DELETE's access line must log the nutrition prefix only (%d lines):\n%s", paths, logs)
	}
}

// End to end: a public "Milch 1,5 %" with one code and a private "Haferdrink ungesüßt" (60 kcal per 100 ml) linked
// to another; each lookup finds its own food; 250 ml of the Haferdrink is 150 kcal on the item and on the day.
func TestBarcodeLinkEndToEndHaferdrink(t *testing.T) {
	rig, users := linkRig(t, 1)
	a := users[0]
	milk := seedPublicFood(t, rig, "Milch 1,5 %", apiCodeMilk, "04012345678901", "DE", 47)
	oat := rig.customFood(a, map[string]any{"client_request_id": uuid.New(), "name": "Haferdrink ungesüßt",
		"nutrients": []map[string]any{{"code": "energy_kcal", "amount": 60, "unit": "kcal", "reference_amount": 100, "reference_unit": "ml"}}})
	link := decodeInto[model.FoodBarcodeLink](t, rig.expect(a, http.MethodPost, linksPath,
		model.FoodBarcodeLinkInput{Barcode: apiCodeOat, Market: "DE", FoodID: oat.ID}, http.StatusCreated))

	milkScan := decodeInto[model.FoodBarcodeResult](t, rig.expect(a, http.MethodPost, lookupPath, model.FoodBarcodeQuery{Barcode: apiCodeMilk, Market: "DE", IncludeOwn: true}, http.StatusOK))
	if len(milkScan.Matches) != 1 || milkScan.Matches[0].ID != milk || milkScan.Matches[0].Name != "Milch 1,5 %" || len(milkScan.OwnMatches) != 0 {
		t.Fatalf("milk scan: %+v", milkScan)
	}
	oatScan := decodeInto[model.FoodBarcodeResult](t, rig.expect(a, http.MethodPost, lookupPath, model.FoodBarcodeQuery{Barcode: apiCodeOat, Market: "DE", IncludeOwn: true}, http.StatusOK))
	if len(oatScan.Matches) != 0 || len(oatScan.OwnMatches) != 1 || oatScan.OwnMatches[0].ID != oat.ID ||
		oatScan.OwnMatches[0].LinkID != link.ID || oatScan.OwnMatches[0].Name != "Haferdrink ungesüßt" || oatScan.OwnMatches[0].Market != "DE" {
		t.Fatalf("oat scan: %+v", oatScan)
	}

	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	day := at.Format(time.DateOnly)
	before := decodeInto[model.NutritionDaily](t, rig.expect(a, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil, http.StatusOK))
	meal := decodeInto[model.NutritionMeal](t, rig.expect(a, http.MethodPost, nutritionPrefix+"/meals", model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
		Items: []model.NutritionMealItemInput{{FoodID: oatScan.OwnMatches[0].ID, Quantity: 250, Unit: "ml"}},
	}, http.StatusCreated))
	if len(meal.Items) != 1 || meal.Items[0].Nutrients["energy_kcal"].Amount != 150 {
		t.Fatalf("250 ml Haferdrink: %+v", meal.Items)
	}
	after := decodeInto[model.NutritionDaily](t, rig.expect(a, http.MethodGet, nutritionPrefix+"/daily?date="+day, nil, http.StatusOK))
	if got := after.Nutrients["energy_kcal"].KnownSubtotal - before.Nutrients["energy_kcal"].KnownSubtotal; got != 150 {
		t.Fatalf("daily energy_kcal moved by %v, want +150", got)
	}
}
