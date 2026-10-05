package auditfield

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// Independent golden hashes commit the complete byte order, nonzero nonce,
// coordinates, ciphertext and tag. These are framing fixtures, not valid DH
// points or encryption KATs.
func TestT01EnvelopeEncodingGolden(t *testing.T) {
	cases := []struct {
		kind            Kind
		inputs, outputs uint8
		n               int
		digest          string
	}{
		{KindDeposit, 0, 1, 6, "9774e2d93891ac1d8f45267863f500cf8c286a55d35f24ec677468df4d97fd27"},
		{KindWithdraw, 1, 0, 2, "e7a99ca9d9ba43eff316a2ee21e18e2f83125631696e9855383c2f2b09990026"},
		{KindTransfer2x2, 2, 2, 13, "666b5afd6a9e8c5dae2e80fed6acdd90ce992da2d1fb483515c6947c91031d2d"},
		{KindBatch16x32, 16, 32, 177, "2e12fbbb2ee957fc5cfec3fabc620e0e78a481d5222bcd414c893a5af2cf60be"},
	}
	for _, tc := range cases {
		fields := make([]Field32, tc.n)
		for i := range fields {
			fields[i] = Field32FromUint64(uint64(100 + i))
		}
		point := testPoint(t)
		var nonce Nonce128
		for i := range nonce {
			nonce[i] = byte(i)
		}
		e, err := NewEnvelopeFrame(tc.kind, tc.inputs, tc.outputs, nonce, point, fields, Field32FromUint64(999))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := e.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != tc.digest {
			t.Fatalf("kind %d golden changed: %x", tc.kind, sum)
		}
		decoded, err := ParseEnvelopeFrame(tc.kind, tc.inputs, tc.outputs, raw)
		if err != nil {
			t.Fatal(err)
		}
		oldSuite, _ := e.Bytes()
		oldSuite[19] = 2
		if _, err := ParseEnvelopeFrame(tc.kind, tc.inputs, tc.outputs, oldSuite); err == nil {
			t.Fatal("suite 2 envelope accepted")
		}
		// Mutations must neither alias the decoder's state nor bypass validation.
		raw[len(raw)-1] ^= 1
		if decoded.Tag() != Field32FromUint64(999) {
			t.Fatal("decoder retained raw input")
		}
		for _, offset := range []int{16, 18, 20, 21, 22, 23, 31} {
			malformed, _ := e.Bytes()
			malformed[offset] ^= 0xff
			if _, err := ParseEnvelopeFrame(tc.kind, tc.inputs, tc.outputs, malformed); err == nil {
				t.Fatalf("invalid header offset %d accepted", offset)
			}
		}
		p, _ := hex.DecodeString("30644e72e131a029b85045b68181585d2833e84879b9709143e1f593f0000001")
		for _, offset := range []int{48, 80, 112, len(raw) - 32} {
			malformed, _ := e.Bytes()
			copy(malformed[offset:], p)
			if _, err := ParseEnvelopeFrame(tc.kind, tc.inputs, tc.outputs, malformed); err == nil {
				t.Fatalf("Fr modulus at %d accepted", offset)
			}
		}
	}
}

func TestT01CipherRootUsesFullFr(t *testing.T) {
	pMinusOne, _ := hex.DecodeString("30644e72e131a029b85045b68181585d2833e84879b9709143e1f593f0000000")
	raw := append(append([]byte(nil), pMinusOne...), pMinusOne...)
	root, err := ParseCipherRoot(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := root.Bytes()
	if err != nil || hex.EncodeToString(encoded[:]) != hex.EncodeToString(raw) {
		t.Fatal("full Fr root codec mismatch")
	}
	for _, n := range []int{0, 32, 63, 65} {
		if _, err := ParseCipherRoot(make([]byte, n)); err == nil {
			t.Fatal("wrong root size accepted")
		}
	}
	raw[63]++
	if _, err := ParseCipherRoot(raw); err == nil {
		t.Fatal("root modulus accepted")
	}
}
