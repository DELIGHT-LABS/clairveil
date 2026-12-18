// Package auditcore binds the same V2 public inputs and witness fields for
// both the Cosmos SDK and portable wallets. It never queries chain state.
package auditcore

import (
	"crypto/sha256"
	"fmt"
	"math/big"

	"github.com/consensys/gnark-crypto/ecc/bn254/fr"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycircuit "github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol"
)

// Snapshot is the complete public namespace of a prepared v2 transaction.
// ArtifactHash is the canonical SHA-256 of the active artifact manifest, not
// an operator supplied label. A change to any field invalidates preparation.
type Snapshot struct {
	Network      [32]byte
	Epoch        uint64
	Key          auditfield.AuditKey
	StateHeight  int64
	ArtifactHash [32]byte
}

func (s Snapshot) Validate() error {
	if s.Epoch == 0 || s.StateHeight < 0 {
		return fmt.Errorf("invalid audit key snapshot")
	}
	if s.Network == ([32]byte{}) || s.ArtifactHash == ([32]byte{}) {
		return fmt.Errorf("audit key snapshot requires network and artifact identities")
	}
	point := s.Key.Point().Bytes()
	key, err := auditfield.ParseAuditKey(point, s.Key.IDBytes())
	if err != nil || key.ID() != s.Key.ID() {
		return fmt.Errorf("invalid audit key snapshot")
	}
	return nil
}

// SameNamespace reports whether two snapshots can safely reuse a prepared
// message. StateHeight intentionally does not participate: a newer query with
// the same network/key/artifacts may retransmit the exact same bytes.
func (s Snapshot) SameNamespace(other Snapshot) bool {
	return s.Network == other.Network && s.Epoch == other.Epoch &&
		s.Key.ID() == other.Key.ID() && s.ArtifactHash == other.ArtifactHash
}

// PublicData contains only approved public inputs. Canonical address and coin
// parsing and wire-level output validation are responsibilities of each adapter.
type PublicData struct {
	Snapshot               Snapshot
	Kind                   auditfield.Kind
	Amount                 amount.Amount128
	ExpiresAtUnix          int64
	PublicAsset, Principal []byte
}

// BuildPublicInputs computes PI[0:21]. The two final fields bind the encrypted frame.
func BuildPublicInputs(input PublicData, inputs, outputs []auditfield.Field32, aux []auditfield.AuxOutput, auxBytes []byte, root auditfield.Field32) ([23]auditfield.Field32, error) {
	var pi [23]auditfield.Field32
	pi[0], pi[1] = auditfield.DigestFields(input.Snapshot.Network)
	pi[2], pi[3] = auditfield.DigestFields(input.Snapshot.Key.ID())
	pi[4] = auditfield.Field32FromUint64(input.Snapshot.Epoch)
	x, y, err := input.Snapshot.Key.Point().Coordinates()
	if err != nil {
		return pi, err
	}
	pi[5], pi[6] = x, y
	pi[7] = auditfield.Field32FromUint64(uint64(input.ExpiresAtUnix))
	pi[8] = root
	pi[9], pi[10] = auditfield.Field32FromUint64(uint64(len(inputs))), auditfield.Field32FromUint64(uint64(len(outputs)))
	pi[11], err = vectorRoot(input.Kind, protocol.BatchVectorNullifierV1, inputs)
	if err != nil {
		return pi, err
	}
	pi[12], err = vectorRoot(input.Kind, protocol.BatchVectorCommitmentV1, outputs)
	if err != nil {
		return pi, err
	}
	if err := disclosureRoots(input.Kind, aux, &pi); err != nil {
		return pi, err
	}
	if input.Kind == auditfield.KindDeposit || input.Kind == auditfield.KindWithdraw {
		asset, err := auditfield.ParseField32(input.PublicAsset)
		if err != nil || asset.IsZero() {
			return pi, fmt.Errorf("canonical nonzero public asset is required")
		}
		digest, err := auditfield.PublicTargetDigest(input.Kind, input.Principal)
		if err != nil {
			return pi, err
		}
		pi[15], pi[16] = auditfield.Field32(input.Amount.Bytes32()), asset
		pi[17], pi[18] = auditfield.DigestFields(digest)
	}
	h := sha256.Sum256(append([]byte(auditfield.AuditAuxDomain), auxBytes...))
	pi[19], pi[20] = auditfield.DigestFields(h)
	return pi, nil
}

func vectorRoot(kind auditfield.Kind, label protocol.BatchVectorKindV1, values []auditfield.Field32) (auditfield.Field32, error) {
	if len(values) == 0 {
		return auditfield.Field32{}, nil
	}
	capacity := len(values)
	if kind == auditfield.KindBatch16x32 {
		capacity = 32
		if label == protocol.BatchVectorNullifierV1 {
			capacity = 16
		}
	}
	vector := make([]*big.Int, capacity)
	for i := range vector {
		vector[i] = new(big.Int)
		if i < len(values) {
			vector[i].SetBytes(values[i][:])
		}
	}
	root, err := protocol.ComputeBatchVectorRootV1(label, uint32(len(values)), vector)
	if err != nil {
		return auditfield.Field32{}, err
	}
	return auditfield.ParseField32(root.FillBytes(make([]byte, auditfield.FieldSize)))
}

func disclosureRoots(kind auditfield.Kind, aux []auditfield.AuxOutput, pi *[23]auditfield.Field32) error {
	switch kind {
	case auditfield.KindDeposit, auditfield.KindWithdraw:
		return nil
	case auditfield.KindTransfer2x2:
		if len(aux) != 2 {
			return fmt.Errorf("transfer requires two outputs")
		}
		value := privacycrypto.MimcHash(protocol.DomainFieldV1("clairveil.audit.user-2x2.v1"), new(big.Int).SetUint64(uint64(aux[0].UserPolicy)), new(big.Int).SetBytes(aux[0].UserDigest[:]))
		root, err := auditfield.ParseField32(value.FillBytes(make([]byte, auditfield.FieldSize)))
		if err != nil {
			return err
		}
		pi[13], pi[14] = root, aux[0].SelfFullDigest
		return nil
	case auditfield.KindBatch16x32:
		policies := make([]uint32, 32)
		digests := make([]*big.Int, 32)
		fulls := make([]auditfield.Field32, len(aux))
		for i := range digests {
			digests[i] = new(big.Int)
			if i < len(aux) {
				policies[i] = aux[i].UserPolicy
				digests[i].SetBytes(aux[i].UserDigest[:])
				fulls[i] = aux[i].SelfFullDigest
			}
		}
		root, err := protocol.ComputeBatchUserDisclosureVectorRootV1(uint32(len(aux)), policies, digests)
		if err != nil {
			return err
		}
		pi[13], err = auditfield.ParseField32(root.FillBytes(make([]byte, auditfield.FieldSize)))
		if err != nil {
			return err
		}
		pi[14], err = vectorRoot(kind, protocol.BatchVectorFullDisclosureV1, fulls)
		return err
	default:
		return fmt.Errorf("unsupported audit kind")
	}
}

// OwnerIntent binds the final nonce and cipher root to the public transcript.
func OwnerIntent(ctx auditfield.AuditContext, nonce auditfield.Nonce128, root auditfield.CipherRoot) ([32]byte, error) {
	t, err := ctx.T(nonce)
	if err != nil {
		return [32]byte{}, err
	}
	fields := make([]*big.Int, 0, len(t)+3)
	fields = append(fields, protocol.DomainFieldV1(auditfield.AuditOwnerIntentDomain))
	for _, field := range t {
		fields = append(fields, new(big.Int).SetBytes(field[:]))
	}
	fields = append(fields, new(big.Int).SetBytes(root.Left[:]), new(big.Int).SetBytes(root.Right[:]))
	value := privacycrypto.MimcHash(fields...)
	var result [32]byte
	copy(result[:], value.FillBytes(make([]byte, 32)))
	return result, nil
}

// CircuitBinding is the only place that maps the final PI23 order to the circuit.
func CircuitBinding(pi [23]auditfield.Field32, r [32]byte, nonce auditfield.Nonce128) (privacycircuit.AuditPublic, privacycircuit.AuditRandomness, error) {
	defer clear(r[:])
	var public privacycircuit.AuditPublic
	var random privacycircuit.AuditRandomness
	fields := make([]*big.Int, len(pi))
	for i := range pi {
		fields[i] = new(big.Int).SetBytes(pi[i][:])
	}
	public = privacycircuit.AuditPublic{
		NetworkHi: fields[0], NetworkLo: fields[1], KeyIDHi: fields[2], KeyIDLo: fields[3], KeyEpoch: fields[4], PKx: fields[5], PKy: fields[6],
		ExpiresAtUnix: fields[7], MerkleRoot: fields[8], InputCount: fields[9], OutputCount: fields[10], NullifierRoot: fields[11], CommitmentRoot: fields[12],
		UserDisclosureRoot: fields[13], SelfViewRoot: fields[14], PublicAmount: fields[15], PublicAsset: fields[16], PublicTargetHi: fields[17], PublicTargetLo: fields[18],
		AuxHi: fields[19], AuxLo: fields[20], CipherRoot0: fields[21], CipherRoot1: fields[22],
	}
	var scalar fr.Element
	if err := scalar.SetBytesCanonical(r[:]); err != nil || scalar.IsZero() {
		return public, random, fmt.Errorf("invalid audit encryption witness")
	}
	random.R, random.Nonce = scalar, new(big.Int).SetBytes(nonce[:])
	return public, random, nil
}

// Seal binds the same nonce, encryption witness and final two public fields
// for the portable and Cosmos clients. The caller owns the returned witness.
func Seal(kind auditfield.Kind, pi *[23]auditfield.Field32, fields []auditfield.Field32) (auditfield.AuditContext, auditfield.EnvelopeFrame, auditfield.CipherRoot, auditfield.EncryptionWitness, error) {
	var env auditfield.EnvelopeFrame
	var root auditfield.CipherRoot
	var witness auditfield.EncryptionWitness
	ctx, err := auditfield.NewAuditContext(kind, pi[:21])
	if err != nil {
		return ctx, env, root, witness, err
	}
	plain, err := auditfield.NewAuditPlain(kind, fields)
	if err != nil {
		return ctx, env, root, witness, err
	}
	defer plain.Clear()
	env, root, witness, err = auditfield.EncryptAuditForProver(ctx, plain)
	if err != nil {
		witness.Clear()
		return ctx, env, root, witness, err
	}
	pi[21], pi[22] = root.Left, root.Right
	return ctx, env, root, witness, nil
}
