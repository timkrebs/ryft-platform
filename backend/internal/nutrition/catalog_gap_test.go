package nutrition

import (
	"bytes"
	"math"
	"testing"

	"github.com/google/uuid"
)

func testGapKey(t *testing.T, fill byte) *GapKey {
	t.Helper()
	k, err := NewGapKey(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNewGapKeyNeeds32Bytes(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewGapKey(make([]byte, n)); err == nil {
			t.Errorf("a key of %d bytes was taken", n)
		}
	}
}

// One account, one slot under one key (counting it twice is counting it once); another key places it elsewhere, so
// the sketches of a destroyed key cannot be tested with a new one. The key id is stable, eight bytes, and differs
// per key.
func TestGapSlotIsStablePerKeyAndAccount(t *testing.T) {
	a, b := testGapKey(t, 1), testGapKey(t, 2)
	account := uuid.MustParse("6f1d3a52-6a0e-4a43-9b4e-0d8f0f3a1c11")
	r1, k1 := a.Slot(account)
	r2, k2 := a.Slot(account)
	if r1 != r2 || k1 != k2 {
		t.Fatalf("the same account moved: (%d,%d) then (%d,%d)", r1, k1, r2, k2)
	}
	moved := 0
	for i := range 64 {
		u := uuid.NewSHA1(uuid.NameSpaceOID, []byte{byte(i)})
		ra, ka := a.Slot(u)
		rb, kb := b.Slot(u)
		if ra != rb || ka != kb {
			moved++
		}
	}
	if moved < 60 {
		t.Errorf("only %d of 64 accounts change slot with the key", moved)
	}
	if len(a.ID()) != GapKeyIDBytes || bytes.Equal(a.ID(), b.ID()) || !bytes.Equal(a.ID(), testGapKey(t, 1).ID()) {
		t.Errorf("key ids %x %x", a.ID(), b.ID())
	}
	id := a.ID()
	id[0] ^= 0xff
	if bytes.Equal(id, a.ID()) {
		t.Error("ID hands out its own slice")
	}
}

// Registers spread evenly and ranks follow the geometric law HyperLogLog assumes: about half the accounts rank 1,
// a quarter rank 2. Every slot is inside the database's CHECK.
func TestGapSlotDistribution(t *testing.T) {
	k := testGapKey(t, 7)
	const n = 64 * GapRegisters
	perRegister := make([]int, GapRegisters)
	ranks := map[int]int{}
	for i := range n {
		var u uuid.UUID
		u[0], u[1], u[2] = byte(i), byte(i>>8), byte(i>>16)
		r, rank := k.Slot(u)
		if r < 0 || r >= GapRegisters || rank < 1 || rank > GapMaxRank {
			t.Fatalf("slot (%d,%d) outside the CHECK", r, rank)
		}
		perRegister[r]++
		ranks[rank]++
	}
	for r, c := range perRegister {
		if c < 30 || c > 100 { // mean 64; ±4.5 sigma
			t.Errorf("register %d holds %d of %d", r, c, n)
		}
	}
	if f := float64(ranks[1]) / n; math.Abs(f-0.5) > 0.02 {
		t.Errorf("rank 1 share %.3f, want 0.5", f)
	}
	if f := float64(ranks[2]) / n; math.Abs(f-0.25) > 0.02 {
		t.Errorf("rank 2 share %.3f, want 0.25", f)
	}
}

// referenceGapEstimate is nutrition.etl_catalog_gaps' estimator (migration 0131) in Go, for the calibration below:
// HyperLogLog with alpha for 256 registers, linear counting while the raw estimate is at most 2.5 m and a register
// is empty.
func referenceGapEstimate(regs []byte) float64 {
	z, empty := 0.0, 0
	for _, r := range regs {
		z += math.Pow(2, -float64(r))
		if r == 0 {
			empty++
		}
	}
	const m, alpha = float64(GapRegisters), 0.71827
	raw := alpha * m * m / z
	if empty > 0 && raw <= 2.5*m {
		return m * math.Log(m/float64(empty))
	}
	return raw
}

func sketchOf(k *GapKey, accounts []uuid.UUID) []byte {
	regs := make([]byte, GapRegisters)
	for _, a := range accounts {
		r, rank := k.Slot(a)
		regs[r] = max(regs[r], byte(rank))
	}
	return regs
}

// The k-anonymity floor holds at small counts: linear counting never overshoots a handful of accounts (a collision
// only lowers it), so four accounts are never listed at k=5, whatever the key; five are listed unless two share a
// register. Larger counts stay within HyperLogLog's error for 256 registers (1.04/16 = 6.5%; 4 sigma here).
func TestGapEstimateCalibration(t *testing.T) {
	accounts := func(seed byte, n int) []uuid.UUID {
		out := make([]uuid.UUID, n)
		for i := range out {
			out[i] = uuid.NewSHA1(uuid.NameSpaceURL, []byte{seed, byte(i), byte(i >> 8), byte(i >> 16)})
		}
		return out
	}
	listedFive := 0
	for seed := range byte(200) {
		k := testGapKey(t, seed)
		if e := referenceGapEstimate(sketchOf(k, accounts(seed, 4))); e >= 5 {
			t.Fatalf("four accounts estimated at %.3f under key %d", e, seed)
		}
		if referenceGapEstimate(sketchOf(k, accounts(seed, 5))) >= 5 {
			listedFive++
		}
		if e := referenceGapEstimate(sketchOf(k, accounts(seed, 1))); math.Abs(e-1) > 0.01 {
			t.Fatalf("one account estimated at %.3f", e)
		}
	}
	if listedFive < 180 { // a collision among five in 256 registers: about 4% of keys (192 expected)
		t.Errorf("five accounts listed under %d of 200 keys", listedFive)
	}
	k := testGapKey(t, 9)
	for _, n := range []int{20, 100, 1000, 10000} {
		e := referenceGapEstimate(sketchOf(k, accounts(9, n)))
		if math.Abs(e-float64(n))/float64(n) > 4*0.065 {
			t.Errorf("%d accounts estimated at %.0f", n, e)
		}
	}
	if e := referenceGapEstimate(make([]byte, GapRegisters)); e != 0 {
		t.Errorf("an empty sketch estimated at %v", e)
	}
}

func TestGapCountableSkipsRestrictedCodes(t *testing.T) {
	for _, tc := range []struct {
		gtin string
		want bool
	}{
		{"04006040197012", true},  // EAN-13 400…, Germany
		{"00012345678905", true},  // UPC-12 number system 0
		{"00312345678906", true},  // UPC-12 number system 3
		{"00000040170725", true},  // GTIN-8 4017072…, not a PZN8
		{"00000055123457", true},  // GTIN-8 5512345…, not a PZN8
		{"04151000000004", true},  // next to the NTIN range
		{"07681000000003", true},  // next to the Swiss medicines range
		{"09760000000006", true},  // next to Bookland
		{"04150123456782", false}, // German NTIN: 4150 + a PZN (a pharmacy product)
		{"14150123456789", false}, // a case of an NTIN item (GTIN-14 indicator 1)
		{"07680123450123", false}, // Swiss medicine (Swissmedic)
		{"03400930000000", false}, // French medicine (CIP 13)
		{"09780306406157", false}, // ISBN (978)
		{"09791234567896", false}, // ISBN (979) / ISMN
		{"09771234567003", false}, // ISSN (977), a periodical
		{"00000096385074", false}, // GTIN-8 9638507… that is also a valid PZN8
		{"0400604019701x", false}, // not digits
		{"10012345678902", true},  // GTIN-14, packaging indicator 1
		{"02917345001010", false}, // EAN-13 29…, variable measure
		{"02000000000000", false}, // EAN-13 20…, in-store
		{"00212345678900", false}, // UPC number system 2, random weight
		{"00412345678908", false}, // UPC number system 4, in-store
		{"00512345678907", false}, // UPC number system 5, coupons
		{"09812345678901", false}, // coupons
		{"09912345678900", false}, // coupons
		{"00000001234565", false}, // GTIN-8 0…, restricted
		{"00000021234561", false}, // GTIN-8 2…, restricted
		{"90012345678908", false}, // GTIN-14 indicator 9, variable measure
		{"4006040197012", false},  // not the normal form
		{"", false},
	} {
		if got := GapCountable(tc.gtin); got != tc.want {
			t.Errorf("GapCountable(%q) = %v, want %v", tc.gtin, got, tc.want)
		}
	}
}
