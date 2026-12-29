package nutrition

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/google/uuid"
)

// The catalog-gap sketch (D474, migration 0131): per (GTIN, month, key) a HyperLogLog of 2^8 one-byte registers.
// An account is mapped by HMAC-SHA256 under the gap key to one register and a rank; the database keeps the highest
// rank per register and nothing else. GapRegisters and GapMaxRank are the CHECKs of nutrition.api_count_catalog_gap.
const (
	gapRegisterBits = 8
	GapRegisters    = 1 << gapRegisterBits
	GapMaxRank      = 64 - gapRegisterBits + 1
	GapKeyIDBytes   = 8
)

// Domain separation: the key's public id and an account's slot are different HMAC messages.
const (
	gapKeyIDLabel   = "ryft catalog gap key id v1"
	gapAccountLabel = "ryft catalog gap account v1\x00"
)

// GapKey is the HMAC key that places an account in a gap sketch. Without it the registers say nothing about any given
// account; the key never leaves the api.
type GapKey struct {
	secret []byte
	id     []byte
}

// NewGapKey wraps 32 random bytes (NUTRITION_GAP_KEY).
func NewGapKey(secret []byte) (*GapKey, error) {
	if len(secret) != 32 {
		return nil, errors.New("the catalog gap key is 32 bytes")
	}
	k := &GapKey{secret: append([]byte(nil), secret...)}
	k.id = k.mac([]byte(gapKeyIDLabel))[:GapKeyIDBytes]
	return k, nil
}

// ID is the key's public id, stored with every sketch it fed: sketches of different keys are never merged, so a key
// rotation can only under-count. It is an HMAC output and reveals nothing of the key.
func (k *GapKey) ID() []byte { return append([]byte(nil), k.id...) }

// Slot is the account's register (0..255) and rank (1..57): the first 8 bits of HMAC(key, label || account) pick the
// register, the leading zeros of the next 56 bits plus one are the rank. The same account always gets the same slot
// under one key, so counting it twice changes nothing.
func (k *GapKey) Slot(account uuid.UUID) (register, rank int) {
	sum := k.mac([]byte(gapAccountLabel), account[:])
	x := binary.BigEndian.Uint64(sum[:8])
	register = int(x >> (64 - gapRegisterBits))
	rank = bits.LeadingZeros64(x<<gapRegisterBits) + 1
	return register, min(rank, GapMaxRank)
}

func (k *GapKey) mac(parts ...[]byte) []byte {
	h := hmac.New(sha256.New, k.secret)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// gapSpecialPrefixes are GTIN-13 prefixes (the 13 digits after a GTIN-14's indicator, so a case or pallet code of
// the same item is caught too) whose items say something about a person beyond food: a count of them could reveal a
// medication (health data, Art. 9 GDPR) or a reading (books and periodicals can reveal religion, politics, health or
// sexual orientation, Art. 9). The catalog holds food, so nothing is lost by never counting them.
var gapSpecialPrefixes = []string{
	// The German NTIN: GS1 Germany's reserved range that embeds an IFA PZN (a pharmacy product) in a GTIN-13,
	// 4150 + PZN + check digit (GS1 Germany, "Kennzeichnung von Pharmazeutika in Deutschland"; securPharm).
	"4150",
	// Swiss medicines: GTIN-13 7680 + the Swissmedic authorisation and pack number, on every authorised medicine.
	"7680",
	// French medicines: the CIP 13 code is a GTIN-13 starting 3400 (34009 + the CIP), on every reimbursable pack.
	"3400",
	// GS1 Bookland: ISBN (978, 979; 979 0 is the ISMN for printed music) and ISSN (977, periodicals).
	"977", "978", "979",
}

// Not excluded, on purpose: the Austrian PZN has no GTIN range we could confirm (its packs carry an ordinary GS1
// Austria GTIN or a Code 39 PZN); other countries' pharmacy codes are not GTINs at all (Italy's AIC is Code 32,
// Germany's PPN is a DataMatrix "11" + PZN) and cannot reach the counter as a valid GTIN.

// gapPZN8 says whether an 8-digit code is a valid German PZN8: the sum of its first seven digits weighted 1..7, mod
// 11, is its eighth (a remainder of 10 is never issued). A PZN is printed in Code 39, which the app does not scan, but
// its eight digits can be typed and pass as a GTIN-8 when its mod-10 check happens to agree. About one real GTIN-8 in
// eleven also passes this test and is then never counted: an under-count we accept to never count a medicine.
func gapPZN8(d string) bool {
	sum := 0
	for i := range 7 {
		sum += int(d[i]-'0') * (i + 1)
	}
	return sum%11 == int(d[7]-'0')
}

// GapCountable says whether a GTIN in its 14-digit normal form names a trade item worth counting. GS1's restricted
// circulation numbers (in-store and variable-measure codes, whose digits can carry a weight or a price: GTIN-8
// starting 0 or 2, GTIN-13 starting 02, 04 or 2; UPC number systems 2 and 4), the US coupon range 05, the coupon
// ranges 98 and 99, and variable-measure GTIN-14 (indicator 9) are not products and are never counted. Neither are
// the special-category ranges (gapSpecialPrefixes: medicines, books, periodicals) nor a GTIN-8 that is also a PZN8.
func GapCountable(gtin14 string) bool {
	if len(gtin14) != 14 {
		return false
	}
	for i := range len(gtin14) {
		if gtin14[i] < '0' || gtin14[i] > '9' {
			return false
		}
	}
	body := gtin14[1:] // GTIN-13 (a UPC-12 has a leading 0 here; a GTIN-14 the item's first 12 digits)
	for _, p := range gapSpecialPrefixes {
		if body[:len(p)] == p {
			return false
		}
	}
	if gtin14[0] != '0' {
		return gtin14[0] != '9'
	}
	if gtin14[:6] == "000000" { // a GTIN-8
		return gtin14[6] != '0' && gtin14[6] != '2' && !gapPZN8(gtin14[6:])
	}
	switch {
	case body[0] == '2':
		return false
	case body[0] == '0' && (body[1] == '2' || body[1] == '4' || body[1] == '5'):
		return false
	case body[0] == '9' && (body[1] == '8' || body[1] == '9'):
		return false
	}
	return true
}
