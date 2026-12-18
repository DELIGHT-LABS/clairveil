package wallet

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/identity"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/note"
	"github.com/cosmos/btcutil/bech32"
	"google.golang.org/protobuf/encoding/protowire"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (Transaction, []byte) {
	t.Helper()
	if err := privacycrypto.CheckWalletProfile(); err != nil {
		if os.Getenv("CLAIRVEIL_WALLET_TEST_RAW") != "" {
			t.Fatal(err)
		}
		t.Skipf("unsupported wallet environment: %v", err)
	}
	snapshot, err := ActiveSnapshot("wallet-test-1", testState(t))
	check(t, err)
	a, err := bech32.EncodeFromBase256("maroo", bytes.Repeat([]byte{8}, 20))
	check(t, err)
	return Transaction{Snapshot: snapshot,
		Creator: a, AccountPrefix: "maroo", Denom: "amaroo", Amount: amount.FromUint64(7), ExpiresAtUnix: time.Now().Add(time.Hour).Unix()}, bytes.Repeat([]byte{9}, 32)
}

func wireValues(t *testing.T, b []byte, num protowire.Number) (out [][]byte) {
	t.Helper()
	for len(b) > 0 {
		n, k, l := protowire.ConsumeTag(b)
		if l < 0 {
			t.Fatal("bad tag")
		}
		b = b[l:]
		if n == num {
			if k != protowire.BytesType {
				t.Fatal("unexpected type")
			}
			v, size := protowire.ConsumeBytes(b)
			if size < 0 {
				t.Fatal("bad bytes")
			}
			out = append(out, v)
		}
		size := protowire.ConsumeFieldValue(n, k, b)
		if size < 0 {
			t.Fatal("invalid wire data")
		}
		b = b[size:]
	}
	return out
}

func recoverOutput(t *testing.T, effect, seed []byte, index int) note.SecretNoteV1 {
	t.Helper()
	cb := wireValues(t, effect, 1)[0]
	kind, raw, err := note.DecodeEncryptedEnvelopeV1(wireValues(t, effect, 2)[0])
	check(t, err)
	var plain []byte
	if kind == note.EnvelopeDepositNoteV1 {
		plain, err = privacycrypto.Decrypt(raw, seed)
	} else {
		key, _, _, e := identity.DeriveViewKeys(seed)
		check(t, e)
		plain, err = privacycrypto.AsymDecryptWithViewTag(raw, key, cb, uint32(index), wireValues(t, effect, 3)[0])
	}
	check(t, err)
	defer clear(plain)
	n, err := note.UnmarshalSecretNotePlaintextV1(plain)
	check(t, err)
	c, err := n.CommitmentV1()
	check(t, err)
	recovered := c.Bytes()
	if !bytes.Equal(cb, recovered[:]) {
		t.Fatal("scanner commitment mismatch")
	}
	return *n
}

func twoLeaves(t *testing.T, notes [2]note.SecretNoteV1) [2]SpendInput {
	return appendPair(t, notes, nil)
}

// appendPair computes paths for leaves 0/1, or 2/3 when deposits are present.
func appendPair(t *testing.T, notes [2]note.SecretNoteV1, deposits *[2]SpendInput) (pair [2]SpendInput) {
	t.Helper()
	for i, n := range notes {
		pair[i].Note = n
		pair[i].Index = uint32(i)
		c, err := n.CommitmentV1()
		check(t, err)
		pair[1-i].Siblings[0] = c.Bytes()
	}
	left, right := pair[1].Siblings[0], pair[0].Siblings[0]
	cur := protocol.ComputeNoteTreeNodeV1(0, new(big.Int).SetBytes(left[:]), new(big.Int).SetBytes(right[:]))
	empty := protocol.ComputeNoteTreeNodeV1(0, new(big.Int), new(big.Int))
	for j := 1; j < len(pair[0].Siblings); j++ {
		sibling := empty
		if j == 1 && deposits != nil {
			left, right := deposits[1].Siblings[0], deposits[0].Siblings[0]
			sibling = protocol.ComputeNoteTreeNodeV1(0, new(big.Int).SetBytes(left[:]), new(big.Int).SetBytes(right[:]))
			pair[0].Index, pair[1].Index = 2, 3
			cur = protocol.ComputeNoteTreeNodeV1(1, sibling, cur)
		} else {
			cur = protocol.ComputeNoteTreeNodeV1(uint32(j), cur, sibling)
		}
		sibling.FillBytes(pair[0].Siblings[j][:])
		pair[1].Siblings[j] = pair[0].Siblings[j]
		empty = protocol.ComputeNoteTreeNodeV1(uint32(j), empty, empty)
	}
	cur.FillBytes(pair[0].Root[:])
	pair[1].Root = pair[0].Root
	return pair
}

// The test-only fixture uses one append-only tree and synthetic seeds.
// Exercise wallet recovery, both path directions, change and spending change.
func walletFlow(t *testing.T, load func(string) (*localprover.Prover, error), verify func(Snapshot, []byte, *Message)) {
	t.Helper()
	tx, seed := fixture(t)
	receiver := bytes.Repeat([]byte{12}, 32)
	dest, err := identity.DeriveShieldedAddress(receiver)
	check(t, err)
	prove := func(p *Prepared) []byte {
		t.Helper()
		defer p.Clear()
		if load == nil {
			return p.state.wire.before
		}
		prover, err := load(p.CircuitID())
		check(t, err)
		defer prover.Close()
		pi := p.PublicInputs()
		alias := *p
		memory := p.state.full
		calls := 0
		source := func(context.Context) (Snapshot, error) {
			calls++
			s := tx.Snapshot
			s.StateHeight += int64(calls)
			return s, nil
		}
		msg, err := p.ProveLocal(context.Background(), prover, source)
		check(t, err)
		if calls != 2 || !msg.ValidFor(tx.Snapshot, time.Now()) || msg.ValidFor(tx.Snapshot, time.Unix(tx.ExpiresAtUnix, 0)) {
			t.Fatal("freshness not enforced")
		}
		if _, err = alias.ProveLocal(context.Background(), prover, source); !errors.Is(err, ErrConsumed) || !bytes.Equal(memory, make([]byte, len(memory))) {
			t.Fatal("one-shot witness was retained")
		}
		proof := wireValues(t, msg.Value(), p.state.wire.proofField)[0]
		check(t, prover.Verifier().Verify(proof, pi))
		if verify != nil {
			verify(tx.Snapshot, pi, msg)
		}
		b := msg.Value()
		b[0] ^= 1
		if bytes.Equal(b, msg.Value()) {
			t.Fatal("mutable tx")
		}
		t.Logf("verified %s", msg.TypeURL())
		return msg.Value()
	}
	var notes [2]note.SecretNoteV1
	for i, v := range []uint64{7, 9} {
		tx.Amount = amount.FromUint64(v)
		p, err := PrepareDeposit(tx, seed, "deposit")
		check(t, err)
		out := prove(p)
		notes[i] = recoverOutput(t, wireValues(t, out, 3)[0], seed, 0)
		if notes[i].Amount != tx.Amount || notes[i].Memo != "deposit" {
			t.Fatal("deposit recovery")
		}
	}
	tx.Amount = amount.FromUint64(12)
	owner, err := OwnerFromSeed(seed)
	check(t, err)
	deposits := twoLeaves(t, notes)
	transfer, err := PrepareTransfer(tx, deposits, dest, "receipt", owner)
	check(t, err)
	outputs := wireValues(t, prove(transfer), 4)
	notes[0] = recoverOutput(t, outputs[0], receiver, 0)
	notes[1] = recoverOutput(t, outputs[1], seed, 1)
	if notes[0].Amount != tx.Amount || notes[0].Memo != "receipt" || notes[1].Amount != amount.FromUint64(4) {
		t.Fatal("recipient or change")
	}
	tx.Amount = notes[1].Amount
	account, err := bech32.EncodeFromBase256(tx.AccountPrefix, bytes.Repeat([]byte{4}, 20))
	check(t, err)
	withdraw, err := PrepareWithdraw(tx, appendPair(t, notes, &deposits)[1], account, owner)
	check(t, err)
	out := prove(withdraw)
	if string(wireValues(t, out, 2)[0]) != "4amaroo" || string(wireValues(t, out, 3)[0]) != account {
		t.Fatal("withdraw recipient or amount")
	}
}

func TestPreparationAndRecovery(t *testing.T) { walletFlow(t, nil, nil) }

func TestWalletProofs(t *testing.T) {
	dir := os.Getenv("CLAIRVEIL_WALLET_TEST_RAW")
	if dir == "" {
		t.Skip("set CLAIRVEIL_WALLET_TEST_RAW to the extracted release")
	}
	var messages []struct {
		TypeURL   string
		PI, Value []byte
	}
	walletFlow(t, func(id string) (*localprover.Prover, error) { return localprover.Load(dir, id) }, func(_ Snapshot, pi []byte, m *Message) {
		messages = append(messages, struct {
			TypeURL   string
			PI, Value []byte
		}{m.TypeURL(), pi, m.Value()})
	})
	if dest := os.Getenv("CLAIRVEIL_WALLET_TEST_MESSAGES"); dest != "" {
		encoded, err := json.Marshal(messages)
		check(t, err)
		check(t, os.WriteFile(dest, encoded, 0600))
	}
}

func TestWalletRejectsInvalidPreparation(t *testing.T) {
	tx, seed := fixture(t)
	dest, err := identity.DeriveShieldedAddress(seed)
	check(t, err)
	var notes [2]note.SecretNoteV1
	for i := range notes {
		p, err := PrepareDeposit(tx, seed, "private")
		check(t, err)
		notes[i] = recoverOutput(t, wireValues(t, p.state.wire.before, 3)[0], seed, 0)
		if _, err = json.Marshal(*p); err == nil || fmt.Sprintf("%#v", *p) != "wallet.Prepared(<redacted>)" {
			t.Fatal("unredacted preparation")
		}
		copied := *p
		copied.Clear()
		if _, err = p.take(); !errors.Is(err, ErrConsumed) {
			t.Fatal("reusable preparation")
		}
	}
	valid := twoLeaves(t, notes)
	owner, err := OwnerFromSeed(seed)
	check(t, err)
	foreign, err := OwnerFromSeed(bytes.Repeat([]byte{11}, 32))
	check(t, err)
	neverSign := Owner{ShieldedAddress: owner.ShieldedAddress, Sign: func([32]byte) ([]byte, error) { t.Fatal("signed invalid input"); return nil, nil }}
	for _, mutate := range []func(*[2]SpendInput){
		func(in *[2]SpendInput) { in[1] = in[0] },
		func(in *[2]SpendInput) { in[0].Siblings[3][0] ^= 1 },
		func(in *[2]SpendInput) { in[1].Root[1] ^= 1 },
		func(in *[2]SpendInput) { in[0].Note.Amount = amount.FromUint64(99) },
		func(in *[2]SpendInput) { in[0].Note.AssetID = note.ComputeSecretAssetIDV1("uother") },
	} {
		in := valid
		mutate(&in)
		if _, err := PrepareTransfer(tx, in, dest, "", neverSign); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if _, err := PrepareWithdraw(tx, valid[0], tx.Creator, Owner{ShieldedAddress: owner.ShieldedAddress, Sign: foreign.Sign}); err == nil {
		t.Fatal("wrong signer")
	}
	if _, err := PrepareTransfer(tx, valid, dest, "", Owner{}); err == nil {
		t.Fatal("missing signer")
	}
	for _, mutate := range []func(*Transaction){
		func(tx *Transaction) { tx.AccountPrefix = "other" },
		func(tx *Transaction) { tx.Snapshot.ArtifactHash[0] ^= 1 },
		func(tx *Transaction) { tx.ExpiresAtUnix = time.Now().Unix() },
		func(tx *Transaction) { tx.Denom = " a" },
	} {
		bad := tx
		mutate(&bad)
		if _, err := PrepareDeposit(bad, seed, ""); err == nil {
			t.Fatal("invalid transaction")
		}
	}
	max, err := amount.Parse("340282366920938463463374607431768211455")
	check(t, err)
	if v, err := changeAmount(max, max, max); err != nil || v != max {
		t.Fatal("129-bit sum")
	}
	if _, err := changeAmount(max, max, tx.Amount); err == nil {
		t.Fatal("change overflow")
	}
	if _, err := changeAmount(tx.Amount, tx.Amount, max); err == nil {
		t.Fatal("overspend")
	}
}

// Public synthetic epoch 1, generated with the v0.6.1 testnet identity.
//
//go:embed testdata/chain.json
var chainJSON []byte

func testState(t *testing.T) ChainState {
	s := ChainState{NetworkNonce: append([]byte{1}, make([]byte, 31)...), InitialHeight: 1, ConfigurationHeight: 5, ActiveEpoch: 1, ScheduleHeight: 5, KeyHeight: 5}
	check(t, json.Unmarshal(chainJSON, &s))
	return s
}

func TestRejectUnboundSnapshot(t *testing.T) {
	for _, mutate := range []func(*ChainState){
		func(s *ChainState) { s.Halted = true },
		func(s *ChainState) { s.ScheduleHeight-- },
		func(s *ChainState) { s.KeyHeight++ },
		func(s *ChainState) { s.CircuitIdentity[9] ^= 1 },
		func(s *ChainState) { s.ActiveEpoch = 2 },
		func(s *ChainState) { s.KeyRecord[len(s.KeyRecord)-1] ^= 1 },
		func(s *ChainState) { s.NetworkNonce[0] ^= 1 },
	} {
		s := testState(t)
		mutate(&s)
		if _, err := ActiveSnapshot("wallet-test-1", s); err == nil {
			t.Fatal("accepted invalid snapshot")
		}
	}
}

// A valid tree and matching spend key do not imply a recoverable view key.
func TestRejectSubstitutedViewKeyBeforeSigning(t *testing.T) {
	tx, seed := fixture(t)
	owner, err := OwnerFromSeed(seed)
	check(t, err)
	foreign := bytes.Repeat([]byte{32}, 32)
	_, spend, _, err := identity.DeriveSpendKeys(seed)
	check(t, err)
	_, view, _, err := identity.DeriveViewKeys(foreign)
	check(t, err)
	sx, sy, err := privacycrypto.PublicPointFieldValues(*spend)
	check(t, err)
	vx, vy, err := privacycrypto.PublicPointFieldValues(*view)
	check(t, err)
	var notes [2]note.SecretNoteV1
	for i, v := range []uint64{7, 9} {
		n, err := note.NewSecretNoteV1(sx, sy, vx, vy, amount.FromUint64(v), note.ComputeSecretAssetIDV1(tx.Denom), privacycrypto.FieldValueFromUint64(v), "")
		check(t, err)
		notes[i] = *n
	}
	pair := twoLeaves(t, notes)
	owner.Sign = func([32]byte) ([]byte, error) { t.Fatal("signed substituted view key"); return nil, nil }
	if _, err := PrepareWithdraw(tx, pair[0], tx.Creator, owner); err == nil {
		t.Fatal("accepted foreign view key on withdraw")
	}
	tx.Amount = amount.FromUint64(12)
	if _, err := PrepareTransfer(tx, pair, owner.ShieldedAddress, "", owner); err == nil {
		t.Fatal("change could be sent to a foreign view key")
	}
}
