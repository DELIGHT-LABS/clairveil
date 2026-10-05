package auditfield

import (
	"encoding/hex"
	"errors"
	"testing"
)

func TestT11PoP96ExactTranscriptAndZeroResponseEncoding(t *testing.T) {
	key, err := NewAuditKey(testPoint(t)) // [1]G
	if err != nil {
		t.Fatal(err)
	}
	var network [32]byte
	network[0] = 7
	proof, err := CreatePoP96(key, testNonzeroScalar(t, 1), testNonzeroScalar(t, 9), network, 8, 99)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyPoP96(key, network, 8, 99, proof); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPoP96(key, network, 9, 99, proof); err == nil {
		t.Fatal("epoch replacement accepted")
	}
	if err := VerifyPoP96(key, network, 8, 100, proof); err == nil {
		t.Fatal("activation replacement accepted")
	}
	// Independently encoded suite-2 proof for the same key/network/epoch.
	oldRaw, err := hex.DecodeString("0b7140858d6952b7827243a42c5befa7b324dbca8f184e132f466fc606b2b854197ff60e146d51c662c83f975fdb7d86ed9a3be3d68ec62213c43264ef75a148032b0f018b01efd541989837605ab9573529a9a2f2af7e587eed38d01af3ad40")
	if err != nil {
		t.Fatal(err)
	}
	oldProof, err := ParsePoP96(oldRaw)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyPoP96(key, network, 8, 99, oldProof); err == nil {
		t.Fatal("suite 2 PoP accepted")
	}
	oldID, err := hex.DecodeString("8fe833362ba15e912b0055d4e0b061ef28a4c5fab4ed557878a21e40ac93ad88")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAuditKey(key.Point().Bytes(), oldID); err == nil {
		t.Fatal("suite 2 key ID accepted")
	}
	raw, err := proof.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for i := PointSize; i < len(raw); i++ {
		raw[i] = 0
	}
	parsed, err := ParsePoP96(raw)
	if err != nil {
		t.Fatalf("zero PoP response rejected: %v", err)
	}
	if parsed.s.IsZero() != 1 {
		t.Fatal("zero PoP response was not retained")
	}
	if _, err := ParsePoP96(raw[:len(raw)-1]); err == nil {
		t.Fatal("short PoP accepted")
	}
	if _, err := ParsePoP96(append(make([]byte, PointSize), make([]byte, FieldSize)...)); !errors.Is(err, ErrInvalidPoint) {
		t.Fatal("identity R accepted")
	}
}
