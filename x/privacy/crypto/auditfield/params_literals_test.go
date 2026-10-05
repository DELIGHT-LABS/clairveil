package auditfield

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"testing"

	frct "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/internal/ctbn254/frct"
	"golang.org/x/crypto/sha3"
)

// Digest and permutation KAT pinned to the upstream commit in CONTRACT.md.
// No dependency-generated constants are used as an oracle.
func TestT13Poseidon2PinnedConstants(t *testing.T) {
	constants := Poseidon2RoundConstants()
	digest := sha256.New()
	for i, value := range constants {
		if _, err := ParseField32(value[:]); err != nil {
			t.Fatalf("constant %d: %v", i, err)
		}
		digest.Write(value[:])
	}
	if hex.EncodeToString(digest.Sum(nil)) != Poseidon2RoundConstantsSHA256 {
		t.Fatal("round constants hash mismatch")
	}
	constants[0][0] ^= 1
	if constants == Poseidon2RoundConstants() {
		t.Fatal("mutable constant alias")
	}
	// HorizenLabs poseidon2.rs, poseidon2_tests_bn256::kats: input [0,1,2].
	s := sponge{state: [3]frct.Element{frct.Uint64(0), frct.Uint64(1), frct.Uint64(2)}}
	s.permute()
	for i, want := range []string{
		"0bb61d24daca55eebcb1929a82650f328134334da98ea4f847f760054f4a3033",
		"303b6f7c86d043bfcbcc80214f26a30277a15d3f74ca654992defe7ff8d03570",
		"1ed25194542b12eef8617361c3ba7c52e660b145994427cc86296242cf766ec8",
	} {
		got, err := fieldFromElement(s.state[i])
		if err != nil || hex.EncodeToString(got[:]) != want {
			t.Fatalf("upstream permutation KAT lane %d: %x (%v)", i, got, err)
		}
	}
}

func TestT13StaticTagPinnedConstants(t *testing.T) {
	p, _ := new(big.Int).SetString("21888242871839275222246405745257275088548364400416034343698204186575808495617", 10)
	tags := StaticTags()
	digest := sha256.New()
	for i, pair := range tags {
		domain := "clairveil.audit.field.kdf.v1"
		words := []uint32{0x8000001d, 2}
		if i >= 1 && i <= 4 {
			domain = "clairveil.audit.field.ae.v1"
			words = []uint32{0x8000001e}
			for j := 0; j < []int{6, 2, 13, 177}[i-1]; j++ {
				words = append(words, 1, 0x80000001)
			}
			words = append(words, 1)
		} else if i >= 5 {
			domain = "clairveil.audit.field.root.v1"
			words = []uint32{0x80000000 | []uint32{34, 30, 41, 205}[i-5], 2}
		}
		var pre bytes.Buffer
		pre.WriteString("clairveil.audit.static-tag.v1")
		binary.Write(&pre, binary.BigEndian, uint32(len(words)))
		for _, w := range words {
			binary.Write(&pre, binary.BigEndian, w)
		}
		binary.Write(&pre, binary.BigEndian, uint32(len(domain)))
		pre.WriteString(domain)
		h := sha3.NewShake256()
		h.Write(pre.Bytes())
		for j, want := range pair {
			var got [32]byte
			for {
				h.Read(got[:])
				if new(big.Int).SetBytes(got[:]).Cmp(p) < 0 {
					break
				}
			}
			if got != want {
				t.Fatalf("static tag %d/%d changed", i, j)
			}
			digest.Write(want[:])
		}
	}
	if hex.EncodeToString(digest.Sum(nil)) != StaticTagsSHA256 {
		t.Fatal("tag hash mismatch")
	}
	tags[0][0][0] ^= 1
	if tags == StaticTags() {
		t.Fatal("mutable tag alias")
	}
}
