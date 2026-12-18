// Package wallet prepares single-use, locally verifiable audit-field V2
// transactions without importing the Cosmos SDK. Wallets authenticate chain
// state, select notes, approve recipients, sign the outer Tx and broadcast.
package wallet

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/identity"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/internal/auditcore"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/address"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/note"
	"github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
)

// Snapshot must come from an authenticated, active chain view. An untrusted
// audit key could disclose the complete plaintext to its owner.
type Snapshot = auditcore.Snapshot

// Transaction describes one approved operation. Amount uses base units.
// AccountPrefix must be configured by the wallet for the intended network.
type Transaction struct {
	Snapshot                      Snapshot
	Creator, AccountPrefix, Denom string
	Amount                        amount.Amount128
	ExpiresAtUnix                 int64
}

// SpendInput contains one real NoteV1 and its leaf-to-root authentication
// path. Bit i of Index is 1 when the sibling at level i is on the left.
type SpendInput struct {
	Note     note.SecretNoteV1
	Index    uint32
	Root     [32]byte
	Siblings [circuit.MerkleDepth][32]byte
}

// OwnerSigner signs the final audit intent locally. The callback transfers
// ownership of its signature buffer to the SDK for erasure.
type OwnerSigner func(intent [32]byte) ([]byte, error)

// Owner binds the signer to the wallet's independently trusted full address.
// Never obtain this address from the selected notes or a path provider.
type Owner struct {
	ShieldedAddress string
	Sign            OwnerSigner
}

// OwnerFromSeed borrows rootSeed for synchronous preparation. The caller
// clears the seed after use and must not persist the signing closure.
func OwnerFromSeed(rootSeed []byte) (Owner, error) {
	if len(rootSeed) != identity.RootSeedLength {
		return Owner{}, errors.New("invalid root seed length")
	}
	addr, err := identity.DeriveShieldedAddress(rootSeed)
	if err != nil {
		return Owner{}, err
	}
	return Owner{ShieldedAddress: addr, Sign: func(intent [32]byte) ([]byte, error) {
		key, _, seed, err := identity.DeriveSpendKeys(rootSeed)
		defer clear(seed)
		if err != nil {
			return nil, err
		}
		return privacycrypto.SignOwnerIntent(intent, key, nil)
	}}, nil
}

func (o Owner) keys() (*address.ShieldedAddressBundle, error) {
	if o.Sign == nil {
		return nil, errors.New("owner signer is required")
	}
	return address.DecodeShieldedAddressBundle(o.ShieldedAddress)
}

var canonicalDenom = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9/:._-]{2,127}$")

type preparation struct {
	tx                      Transaction
	kind                    auditfield.Kind
	id                      string
	asset                   privacycrypto.FieldValue
	principal               []byte
	recipient               string // Public withdraw recipient only.
	root                    auditfield.Field32
	inputs                  []SpendInput
	nullifiers, commitments []auditfield.Field32
	outputs                 []note.SecretNoteV1
	aux                     []auditfield.AuxOutput
	fullBlinding            privacycrypto.FieldValue
}

func begin(tx Transaction, kind auditfield.Kind) (*preparation, error) {
	if err := privacycrypto.CheckWalletProfile(); err != nil {
		return nil, err
	}
	if err := tx.Snapshot.Validate(); err != nil {
		return nil, err
	}
	if tx.Snapshot.ArtifactHash != localprover.ManifestHash() {
		return nil, errors.New("snapshot does not match the wallet release")
	}
	if tx.ExpiresAtUnix <= time.Now().Unix() {
		return nil, ErrStale
	}
	if !canonicalDenom.MatchString(tx.Denom) || (kind != auditfield.KindDeposit && tx.Amount.IsZero()) {
		return nil, errors.New("invalid denomination or amount")
	}
	creator, err := address.DecodeAccount(tx.Creator, tx.AccountPrefix)
	if err != nil {
		return nil, fmt.Errorf("creator: %w", err)
	}
	p := &preparation{tx: tx, kind: kind, asset: note.ComputeSecretAssetIDV1(tx.Denom)}
	switch kind {
	case auditfield.KindDeposit:
		p.id, p.principal = localprover.Deposit, creator
	case auditfield.KindWithdraw:
		p.id = localprover.Withdraw
	case auditfield.KindTransfer2x2:
		p.id = localprover.Transfer
	default:
		return nil, errors.New("unsupported wallet circuit")
	}
	return p, nil
}

// PrepareDeposit creates a fresh note recoverable with the same root seed
// used by the existing wallet scanner. The caller owns and clears rootSeed.
func PrepareDeposit(tx Transaction, rootSeed []byte, memo string) (*Prepared, error) {
	p, err := begin(tx, auditfield.KindDeposit)
	if err != nil {
		return nil, err
	}
	if len(rootSeed) != identity.RootSeedLength {
		return nil, errors.New("invalid root seed length")
	}
	_, spend, spendSeed, err := identity.DeriveSpendKeys(rootSeed)
	defer clear(spendSeed)
	if err != nil {
		return nil, err
	}
	_, view, viewSeed, err := identity.DeriveViewKeys(rootSeed)
	defer clear(viewSeed)
	if err != nil {
		return nil, err
	}
	if err = p.addOutput(spend, view, tx.Amount, memo, rootSeed); err != nil {
		return nil, err
	}
	return p.finish(nil)
}

// PrepareWithdraw spends exactly one note to a canonical account address.
// No change is created by the V2 withdraw circuit.
func PrepareWithdraw(tx Transaction, input SpendInput, recipient string, owner Owner) (*Prepared, error) {
	p, err := begin(tx, auditfield.KindWithdraw)
	if err != nil {
		return nil, err
	}
	p.principal, err = address.DecodeAccount(recipient, tx.AccountPrefix)
	if err != nil {
		return nil, fmt.Errorf("recipient: %w", err)
	}
	p.recipient = recipient
	if input.Note.Amount.Cmp(tx.Amount) != 0 {
		return nil, errors.New("withdraw requires an exact note")
	}
	keys, err := owner.keys()
	if err != nil {
		return nil, err
	}
	if err = p.addInput(input, keys); err != nil {
		return nil, err
	}
	return p.finish(owner.Sign)
}

// PrepareTransfer prepares one all-private 2x2 transfer. Both inputs must be
// real notes, including any zero-valued note. Output 1 always returns change
// to the owner. The optional self-view disclosure payload is omitted.
func PrepareTransfer(tx Transaction, inputs [2]SpendInput, recipient, memo string, owner Owner) (*Prepared, error) {
	p, err := begin(tx, auditfield.KindTransfer2x2)
	if err != nil {
		return nil, err
	}
	keys, err := owner.keys()
	if err != nil {
		return nil, err
	}
	for _, in := range inputs {
		if err = p.addInput(in, keys); err != nil {
			return nil, err
		}
	}
	receiver, err := address.DecodeShieldedAddressBundle(recipient)
	if err != nil {
		return nil, err
	}
	change, err := changeAmount(inputs[0].Note.Amount, inputs[1].Note.Amount, tx.Amount)
	if err != nil {
		return nil, err
	}
	if err = p.addOutput(receiver.SpendPubKey, receiver.ViewPubKey, tx.Amount, memo, nil); err != nil {
		return nil, err
	}
	if err = p.addOutput(keys.SpendPubKey, keys.ViewPubKey, change, "Change", nil); err != nil {
		return nil, err
	}
	if err = p.bindFullDisclosure(); err != nil {
		return nil, err
	}
	return p.finish(owner.Sign)
}

// Subtract before adding so two valid notes may have a 129-bit sum.
func changeAmount(a, b, send amount.Amount128) (amount.Amount128, error) {
	if a.Cmp(send) >= 0 {
		left, err := a.Sub(send)
		if err != nil {
			return amount.Amount128{}, err
		}
		return left.Add(b)
	}
	rest, err := send.Sub(a)
	if err != nil {
		return amount.Amount128{}, err
	}
	return b.Sub(rest)
}

func point(x, y privacycrypto.FieldValue) (*twistededwards.PointAffine, error) {
	encoded, err := privacycrypto.LegacyCompressedPointFromFieldValues(x, y)
	if err != nil {
		return nil, err
	}
	return privacycrypto.DecodeCanonicalPoint(encoded[:])
}

func (p *preparation) addInput(in SpendInput, keys *address.ShieldedAddressBundle) error {
	n := in.Note
	if err := n.ValidateV1(); err != nil {
		return err
	}
	if !n.AssetID.Equal(p.asset) {
		return errors.New("note asset mismatch")
	}
	// Equal note keys are insufficient. A third party can create valid notes
	// with the owner's spend key but a view key unknown to that wallet.
	if n.ReceiverSpendPubKeyX.Bytes() != keys.SpendPubKey.X.Bytes() ||
		n.ReceiverSpendPubKeyY.Bytes() != keys.SpendPubKey.Y.Bytes() ||
		n.ReceiverViewPubKeyX.Bytes() != keys.ViewPubKey.X.Bytes() ||
		n.ReceiverViewPubKeyY.Bytes() != keys.ViewPubKey.Y.Bytes() {
		return errors.New("input does not match wallet spend and view keys")
	}
	if len(p.inputs) > 0 && (in.Root != p.inputs[0].Root || in.Index == p.inputs[0].Index) {
		return errors.New("inputs require distinct leaves and the same root")
	}
	c, err := n.CommitmentV1()
	if err != nil {
		return err
	}
	cb := c.Bytes()
	cur := new(big.Int).SetBytes(cb[:])
	for i, sibling := range in.Siblings {
		if _, err := auditfield.ParseField32(sibling[:]); err != nil {
			return errors.New("invalid path field")
		}
		left, right := cur, new(big.Int).SetBytes(sibling[:])
		if (in.Index>>i)&1 == 1 {
			left, right = right, left
		}
		cur = protocol.ComputeNoteTreeNodeV1(uint32(i), left, right)
	}
	var root [32]byte
	cur.FillBytes(root[:])
	if root == ([32]byte{}) || root != in.Root {
		return errors.New("invalid note path")
	}
	nf, err := n.NullifierV1()
	if err != nil {
		return err
	}
	if len(p.nullifiers) > 0 && p.nullifiers[0] == nf.Bytes() {
		return errors.New("duplicate nullifier")
	}
	p.root = root
	p.inputs = append(p.inputs, in)
	p.nullifiers = append(p.nullifiers, nf.Bytes())
	return nil
}

func (p *preparation) addOutput(spend, view *twistededwards.PointAffine, value amount.Amount128, memo string, seed []byte) error {
	sx, sy, err := privacycrypto.PublicPointFieldValues(*spend)
	if err != nil {
		return err
	}
	vx, vy, err := privacycrypto.PublicPointFieldValues(*view)
	if err != nil {
		return err
	}
	n, err := note.NewRandomSecretNoteV1(rand.Reader, sx, sy, vx, vy, value, p.asset, memo)
	if err != nil {
		return err
	}
	c, err := n.CommitmentV1()
	if err != nil {
		return err
	}
	cb := c.Bytes()
	if len(p.commitments) > 0 && p.commitments[0] == cb {
		return errors.New("duplicate commitment")
	}
	plain, err := note.MarshalSecretNotePlaintextV1(n)
	if err != nil {
		return err
	}
	defer clear(plain)
	kind := note.EnvelopeTransferNoteV1
	var encrypted, tag []byte
	if p.kind == auditfield.KindDeposit {
		kind = note.EnvelopeDepositNoteV1
		encrypted, err = privacycrypto.Encrypt(plain, seed)
	} else {
		encrypted, tag, err = privacycrypto.AsymEncryptWithViewTag(plain, *view, cb[:], uint32(len(p.outputs)))
	}
	if err != nil {
		return err
	}
	wrapped, err := note.WrapEncryptedEnvelopeV1(kind, encrypted)
	if err != nil {
		return err
	}
	p.outputs = append(p.outputs, *n)
	p.commitments = append(p.commitments, cb)
	p.aux = append(p.aux, auditfield.AuxOutput{RecoveryCiphertext: wrapped, ViewTag: tag})
	return nil
}

func (p *preparation) bindFullDisclosure() error {
	from, to := p.inputs[0].Note, p.outputs[0]
	c, err := to.CommitmentV1()
	if err != nil {
		return err
	}
	for {
		p.fullBlinding, err = privacycrypto.SampleNonzeroFieldValue(rand.Reader)
		if err != nil {
			return err
		}
		if !p.fullBlinding.Equal(to.Randomness) {
			break
		}
	}
	d, err := note.SecretFullTransferDisclosureDigestV1(note.SecretFullTransferDisclosureV1Input{
		OutputIndex: 0, Commitment: c, Amount: to.Amount, AssetID: p.asset,
		FromSpendPubKeyX: from.ReceiverSpendPubKeyX, FromSpendPubKeyY: from.ReceiverSpendPubKeyY,
		FromViewPubKeyX: from.ReceiverViewPubKeyX, FromViewPubKeyY: from.ReceiverViewPubKeyY,
		ToSpendPubKeyX: to.ReceiverSpendPubKeyX, ToSpendPubKeyY: to.ReceiverSpendPubKeyY,
		ToViewPubKeyX: to.ReceiverViewPubKeyX, ToViewPubKeyY: to.ReceiverViewPubKeyY, Blinding: p.fullBlinding,
	})
	if err != nil {
		return err
	}
	if d.IsZero() {
		return errors.New("invalid full disclosure digest")
	}
	p.aux[0].SelfFullDigest = d.Bytes()
	return nil
}
