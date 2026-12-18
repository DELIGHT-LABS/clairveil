package wallet

import (
	"bytes"
	"errors"
	"time"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/internal/auditcore"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/note"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr/mimc"
	cryptoeddsa "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards/eddsa"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/std/algebra/native/twistededwards"
	"github.com/consensys/gnark/std/signature/eddsa"
)

func (p *preparation) finish(sign OwnerSigner) (*Prepared, error) {
	if len(p.inputs) != 0 && sign == nil {
		return nil, errors.New("owner signer is required")
	}
	data := auditcore.PublicData{Snapshot: p.tx.Snapshot, Kind: p.kind, ExpiresAtUnix: p.tx.ExpiresAtUnix, Principal: p.principal}
	asset := p.asset.Bytes()
	if p.kind != auditfield.KindTransfer2x2 {
		data.Amount, data.PublicAsset = p.tx.Amount, asset[:]
	}
	aux, err := auditfield.EncodeAuxFrame(p.kind, p.aux)
	if err != nil {
		return nil, err
	}
	pi, err := auditcore.BuildPublicInputs(data, p.nullifiers, p.commitments, p.aux, aux, p.root)
	if err != nil {
		return nil, err
	}
	fields := make([]auditfield.Field32, 1, 13)
	fields[0] = asset
	for _, in := range p.inputs {
		c, err := in.Note.CommitmentV1()
		if err != nil {
			return nil, err
		}
		fields = append(fields, c.Bytes())
	}
	for _, out := range p.outputs {
		fields = append(fields, out.Amount.Bytes32(), out.ReceiverSpendPubKeyX.Bytes(), out.ReceiverSpendPubKeyY.Bytes(),
			out.ReceiverViewPubKeyX.Bytes(), out.ReceiverViewPubKeyY.Bytes())
	}
	ctx, env, root, secret, err := auditcore.Seal(p.kind, &pi, fields)
	clear(fields)
	if err != nil {
		return nil, err
	}
	defer secret.Clear()
	envelope, err := env.Bytes()
	if err != nil {
		return nil, err
	}
	var sig eddsa.Signature
	if len(p.inputs) > 0 {
		intent, err := auditcore.OwnerIntent(ctx, env.Nonce(), root)
		if err != nil {
			return nil, err
		}
		if time.Now().Unix() >= p.tx.ExpiresAtUnix {
			return nil, ErrStale
		}
		sig, err = signOwner(sign, intent, p.inputs[0].Note)
		if err != nil {
			return nil, err
		}
	}
	if time.Now().Unix() >= p.tx.ExpiresAtUnix {
		return nil, ErrStale
	}
	r, err := secret.ToProverWitnessBE32()
	defer clear(r[:])
	if err != nil {
		return nil, err
	}
	public, random, err := auditcore.CircuitBinding(pi, r, env.Nonce())
	if err != nil {
		return nil, err
	}
	full, err := frontend.NewWitness(p.assignment(public, random, sig), ecc.BN254.ScalarField())
	if err != nil {
		return nil, errors.New("cannot build wallet witness")
	}
	defer clear(full.Vector().(fr.Vector))
	raw, err := full.MarshalBinary()
	if err != nil {
		clear(raw)
		return nil, errors.New("cannot encode wallet witness")
	}
	expected := make([]byte, 0, localprover.PublicInputSize)
	for _, v := range pi {
		expected = append(expected, v[:]...)
	}
	if len(raw) < 12+len(expected) || !bytes.Equal(raw[12:12+len(expected)], expected) {
		clear(raw)
		return nil, localprover.ErrWitness
	}
	return &Prepared{state: &preparedState{
		snapshot: p.tx.Snapshot, expires: p.tx.ExpiresAtUnix, id: p.id,
		pi: expected, full: raw, wire: p.messageParts(envelope),
	}}, nil
}

func signOwner(sign OwnerSigner, intent [32]byte, owner note.SecretNoteV1) (eddsa.Signature, error) {
	var out eddsa.Signature
	raw, err := sign(intent)
	defer clear(raw)
	if err != nil {
		return out, err
	}
	sig, err := privacycrypto.DecodeCanonicalEdDSASignature(raw)
	if err != nil {
		return out, err
	}
	pub, err := point(owner.ReceiverSpendPubKeyX, owner.ReceiverSpendPubKeyY)
	if err != nil {
		return out, err
	}
	verifier := cryptoeddsa.PublicKey{A: *pub}
	ok, err := verifier.Verify(raw, intent[:], mimc.NewMiMC())
	if err != nil || !ok {
		return out, errors.New("owner signature does not match the final intent")
	}
	out.R.X, out.R.Y, out.S = sig.R.X, sig.R.Y, variable(sig.S)
	return out, nil
}

// Values here are fixed-width Fr fields, canonical path nodes or uint128.
// Fail closed at NewWitness if an upstream invariant ever breaks.
func variable(raw [32]byte) frontend.Variable {
	var value fr.Element
	if err := value.SetBytesCanonical(raw[:]); err != nil {
		return nil
	}
	return value
}

func keys(n note.SecretNoteV1) (eddsa.PublicKey, eddsa.PublicKey) {
	return eddsa.PublicKey{A: twistededwards.Point{X: variable(n.ReceiverSpendPubKeyX.Bytes()), Y: variable(n.ReceiverSpendPubKeyY.Bytes())}},
		eddsa.PublicKey{A: twistededwards.Point{X: variable(n.ReceiverViewPubKeyX.Bytes()), Y: variable(n.ReceiverViewPubKeyY.Bytes())}}
}

func path(in SpendInput) (nodes, bits [circuit.MerkleDepth]frontend.Variable) {
	for i, v := range in.Siblings {
		nodes[i], bits[i] = variable(v), (in.Index>>i)&1
	}
	return nodes, bits
}

func (p *preparation) assignment(public circuit.AuditPublic, random circuit.AuditRandomness, sig eddsa.Signature) frontend.Circuit {
	switch p.kind {
	case auditfield.KindDeposit:
		n := p.outputs[0]
		spend, view := keys(n)
		return &circuit.DepositAuditFieldV1{Public: public, Random: random,
			Commitment: variable(p.commitments[0]), ReceiverSpendPubKey: spend.A, ReceiverViewPubKey: view.A,
			Randomness: variable(n.Randomness.Bytes())}
	case auditfield.KindWithdraw:
		in := p.inputs[0]
		spend, view := keys(in.Note)
		nodes, bits := path(in)
		return &circuit.SpendAuditFieldV1{Public: public, Random: random,
			Nullifier: variable(p.nullifiers[0]), ReceiverSpendPubKey: spend, ReceiverViewPubKey: view,
			Signature: sig, Randomness: variable(in.Note.Randomness.Bytes()), Path: nodes, PathHelper: bits}
	default:
		a := &circuit.JoinSplitAuditFieldV1{Public: public, Random: random,
			AssetID: variable(p.asset.Bytes()), OwnerSignature: sig,
			UserPrivacyPolicy: 0, UserDisclosureDigest: 0, UserDisclosureBlinding: 0,
			FullDisclosureDigest: variable(p.aux[0].SelfFullDigest), FullDisclosureBlinding: variable(p.fullBlinding.Bytes())}
		for i, in := range p.inputs {
			a.Nullifiers[i] = variable(p.nullifiers[i])
			a.InputSpendPubKeys[i], a.InputViewPubKeys[i] = keys(in.Note)
			a.InputAmounts[i], a.InputRandomness[i] = variable(in.Note.Amount.Bytes32()), variable(in.Note.Randomness.Bytes())
			a.InputPaths[i], a.InputPathHelpers[i] = path(in)
		}
		for i, out := range p.outputs {
			a.Commitments[i] = variable(p.commitments[i])
			a.OutputSpendPubKeys[i], a.OutputViewPubKeys[i] = keys(out)
			a.OutputAmounts[i], a.OutputRandomness[i] = variable(out.Amount.Bytes32()), variable(out.Randomness.Bytes())
		}
		return a
	}
}
