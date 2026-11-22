package circuit

import (
	"fmt"
	"math/big"
	"testing"

	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
	crypto_tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/cs/r1cs"
	"github.com/consensys/gnark/std/signature/eddsa"
	"github.com/consensys/gnark/test"
	"github.com/stretchr/testify/require"

	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestJoinSplitCircuitValidProof(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)

	ccs, err := frontend.Compile(ecc.BN254.ScalarField(), r1cs.NewBuilder, &JoinSplitCircuit{})
	require.NoError(t, err)

	pk, vk, err := groth16.Setup(ccs)
	require.NoError(t, err)

	witness, err := frontend.NewWitness(assignment, ecc.BN254.ScalarField())
	require.NoError(t, err)

	proof, err := groth16.Prove(ccs, pk, witness)
	require.NoError(t, err)

	publicWitness, err := frontend.NewWitness(assignment, ecc.BN254.ScalarField(), frontend.PublicOnly())
	require.NoError(t, err)
	require.Len(t, publicWitness.Vector().(fr.Vector), 13)
	require.NoError(t, groth16.Verify(proof, vk, publicWitness))

	for _, tc := range []struct {
		name   string
		mutate func(*JoinSplitCircuit)
	}{
		{name: "chain domain", mutate: func(tampered *JoinSplitCircuit) { tampered.ChainDomainHi = big.NewInt(102) }},
		{name: "expiry", mutate: func(tampered *JoinSplitCircuit) { tampered.ExpiresAtUnix = big.NewInt(2_000_000_001) }},
		{name: "full disclosure", mutate: func(tampered *JoinSplitCircuit) {
			tampered.FullDisclosureDigest = new(big.Int).Add(tampered.FullDisclosureDigest.(*big.Int), big.NewInt(1))
		}},
		{name: "payload digest", mutate: func(tampered *JoinSplitCircuit) { tampered.PayloadDigestLo = big.NewInt(110) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tampered := *assignment
			tc.mutate(&tampered)
			tamperedPublicWitness, err := frontend.NewWitness(&tampered, ecc.BN254.ScalarField(), frontend.PublicOnly())
			require.NoError(t, err)
			require.Error(t, groth16.Verify(proof, vk, tamperedPublicWitness))
		})
	}
}

func TestJoinSplitCircuitRejectsOutputAmountOutsideRange(t *testing.T) {
	maxAmount := privacytypes.MaxShieldedAmount()
	valid := buildJoinSplitAssignmentWithAmounts(
		t,
		[NumInputs]*big.Int{new(big.Int).Sub(maxAmount, big.NewInt(1)), big.NewInt(1)},
		[NumOutputs]*big.Int{maxAmount, big.NewInt(0)},
	)

	// Build the valid boundary witness with the native digest helpers, then
	// change the output amount at the circuit boundary.
	invalid := *valid
	outOfRange := new(big.Int).Add(maxAmount, big.NewInt(1))
	invalid.OutputAmounts[0] = outOfRange
	circuit := &JoinSplitCircuit{}

	// Verify the amount check fails before the commitment and balance checks.
	err := test.IsSolved(circuit, &invalid, ecc.BN254.ScalarField())
	require.ErrorContains(t, err, fmt.Sprintf("[ToBinary] decomposing %s (bitLen == %d) with %d bits",
		outOfRange, outOfRange.BitLen(), privacytypes.ShieldedAmountBitLength))
	test.NewAssert(t).CheckCircuit(circuit, test.WithCurves(ecc.BN254),
		test.WithValidAssignment(valid), test.WithInvalidAssignment(&invalid))
}

func TestJoinSplitCircuitRejectsDuplicateInputNullifier(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)
	assignment.Nullifiers[1] = assignment.Nullifiers[0]

	assert := test.NewAssert(t)
	assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
}

func TestJoinSplitCircuitRejectsDuplicateOutputCommitment(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)
	assignment.Commitments[1] = assignment.Commitments[0]

	assert := test.NewAssert(t)
	assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
}

func TestJoinSplitCircuitRejectsZeroActiveNullifierAndCommitment(t *testing.T) {
	t.Run("nullifier", func(t *testing.T) {
		assignment := buildValidJoinSplitAssignment(t)
		assignment.Nullifiers[0] = big.NewInt(0)

		assert := test.NewAssert(t)
		assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
	})
	t.Run("commitment", func(t *testing.T) {
		assignment := buildValidJoinSplitAssignment(t)
		assignment.Commitments[0] = big.NewInt(0)

		assert := test.NewAssert(t)
		assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
	})
}

func TestJoinSplitCircuitRejectsMalformedInputSpendPubKey(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)
	x, y := invalidEdwardsPointForTest(t)
	assignment.InputSpendPubKeys[0].A.X = x
	assignment.InputSpendPubKeys[0].A.Y = y

	assert := test.NewAssert(t)
	assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
}

func TestJoinSplitCircuitRejectsMalformedOwnerSignaturePoint(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)
	x, y := invalidEdwardsPointForTest(t)
	assignment.OwnerSignature.R.X = x
	assignment.OwnerSignature.R.Y = y

	assert := test.NewAssert(t)
	assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
}

func TestJoinSplitCircuitRejectsOwnerSignatureScalarAboveOrder(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)
	assignment.OwnerSignature.S = signatureScalarAboveOrderForTest()

	assert := test.NewAssert(t)
	assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
}

func TestJoinSplitCircuitRejectsMalformedOutputViewPubKey(t *testing.T) {
	assignment := buildValidJoinSplitAssignment(t)
	x, y := invalidEdwardsPointForTest(t)
	assignment.OutputViewPubKeys[0].A.X = x
	assignment.OutputViewPubKeys[0].A.Y = y

	assert := test.NewAssert(t)
	assert.ProverFailed(&JoinSplitCircuit{}, assignment, test.WithCurves(ecc.BN254))
}

func buildValidJoinSplitAssignment(t testing.TB) *JoinSplitCircuit {
	return buildJoinSplitAssignmentWithAmounts(
		t,
		[NumInputs]*big.Int{big.NewInt(5), big.NewInt(8)},
		[NumOutputs]*big.Int{big.NewInt(6), big.NewInt(7)},
	)
}

func buildJoinSplitAssignmentWithAmounts(
	t testing.TB,
	inputAmounts [NumInputs]*big.Int,
	outputAmounts [NumOutputs]*big.Int,
) *JoinSplitCircuit {
	return buildJoinSplitAssignmentWithNoteParameters(
		t,
		inputAmounts,
		outputAmounts,
		big.NewInt(21),
		[NumInputs]*big.Int{big.NewInt(31), big.NewInt(37)},
	)
}

func buildJoinSplitAssignmentWithNoteParameters(
	t testing.TB,
	inputAmounts [NumInputs]*big.Int,
	outputAmounts [NumOutputs]*big.Int,
	assetID *big.Int,
	inputRandomness [NumInputs]*big.Int,
) *JoinSplitCircuit {
	t.Helper()

	outputRandomness := [NumOutputs]*big.Int{big.NewInt(41), big.NewInt(43)}
	userDisclosureBlinding := big.NewInt(47)
	fullDisclosureBlinding := big.NewInt(53)

	inputSpendScalar := big.NewInt(17)
	inputViewScalar := big.NewInt(19)
	outputSpendScalar := big.NewInt(23)
	outputViewScalar := big.NewInt(29)

	inputSpendPubKey := scalarMulBase(inputSpendScalar)
	inputViewPubKey := scalarMulBase(inputViewScalar)
	outputSpendPubKey := scalarMulBase(outputSpendScalar)
	outputViewPubKey := scalarMulBase(outputViewScalar)

	inputSpendPubX, inputSpendPubY := pointBigInts(inputSpendPubKey)
	inputViewPubX, inputViewPubY := pointBigInts(inputViewPubKey)
	outputSpendPubX, outputSpendPubY := pointBigInts(outputSpendPubKey)
	outputViewPubX, outputViewPubY := pointBigInts(outputViewPubKey)

	inputCommitments := [NumInputs]*big.Int{}
	for i := 0; i < NumInputs; i++ {
		inputCommitments[i] = privacytypes.ComputeNoteCommitmentV1(
			inputSpendPubX,
			inputSpendPubY,
			inputViewPubX,
			inputViewPubY,
			inputAmounts[i],
			assetID,
			inputRandomness[i],
		)
	}

	root := joinsplitRootFromLeaves(inputCommitments[0], inputCommitments[1])
	outputCommitment0 := privacytypes.ComputeNoteCommitmentV1(outputSpendPubX, outputSpendPubY, outputViewPubX, outputViewPubY, outputAmounts[0], assetID, outputRandomness[0])
	outputCommitment1 := privacytypes.ComputeNoteCommitmentV1(inputSpendPubX, inputSpendPubY, inputViewPubX, inputViewPubY, outputAmounts[1], assetID, outputRandomness[1])

	userDigest, err := privacytypes.ComputeTransferDisclosureDigestBytes(
		privacytypes.TransferPrivacyPolicyDiscloseAmountToFrom,
		privacytypes.TransferDisclosureRecipientOutputIndex,
		mustCanonicalFieldBytesFromBigIntForTest(t, outputCommitment0),
		outputAmounts[0],
		assetID,
		inputSpendPubX,
		inputSpendPubY,
		inputViewPubX,
		inputViewPubY,
		outputSpendPubX,
		outputSpendPubY,
		outputViewPubX,
		outputViewPubY,
		userDisclosureBlinding,
	)
	require.NoError(t, err)

	auditDigest, err := privacytypes.ComputeAuditTransferDisclosureDigestBytes(
		privacytypes.TransferDisclosureRecipientOutputIndex,
		mustCanonicalFieldBytesFromBigIntForTest(t, outputCommitment0),
		outputAmounts[0],
		assetID,
		inputSpendPubX,
		inputSpendPubY,
		inputViewPubX,
		inputViewPubY,
		outputSpendPubX,
		outputSpendPubY,
		outputViewPubX,
		outputViewPubY,
		fullDisclosureBlinding,
	)
	require.NoError(t, err)

	assignment := &JoinSplitCircuit{
		MerkleRoot:             root,
		ChainDomainHi:          big.NewInt(101),
		ChainDomainLo:          big.NewInt(103),
		ExpiresAtUnix:          big.NewInt(2_000_000_000),
		UserPrivacyPolicy:      big.NewInt(int64(privacytypes.TransferPrivacyPolicyDiscloseAmountToFrom)),
		UserDisclosureDigest:   new(big.Int).SetBytes(userDigest),
		FullDisclosureDigest:   new(big.Int).SetBytes(auditDigest),
		PayloadDigestHi:        big.NewInt(107),
		PayloadDigestLo:        big.NewInt(109),
		UserDisclosureBlinding: userDisclosureBlinding,
		FullDisclosureBlinding: fullDisclosureBlinding,
		AssetID:                assetID,
	}

	assignPubKey(&assignment.InputSpendPubKeys[0], inputSpendPubKey)
	assignPubKey(&assignment.InputSpendPubKeys[1], inputSpendPubKey)
	assignPubKey(&assignment.InputViewPubKeys[0], inputViewPubKey)
	assignPubKey(&assignment.InputViewPubKeys[1], inputViewPubKey)
	assignPubKey(&assignment.OutputSpendPubKeys[0], outputSpendPubKey)
	assignPubKey(&assignment.OutputSpendPubKeys[1], inputSpendPubKey)
	assignPubKey(&assignment.OutputViewPubKeys[0], outputViewPubKey)
	assignPubKey(&assignment.OutputViewPubKeys[1], inputViewPubKey)

	for i := 0; i < NumInputs; i++ {
		assignment.InputAmounts[i] = inputAmounts[i]
		assignment.InputRandomness[i] = inputRandomness[i]
		assignment.Nullifiers[i] = privacytypes.ComputeNoteNullifierV1(inputCommitments[i], inputRandomness[i], inputSpendPubX, inputSpendPubY)

	}

	assignJoinSplitPath(&assignment.InputPaths[0], &assignment.InputPathHelpers[0], inputCommitments[1], 0)
	assignJoinSplitPath(&assignment.InputPaths[1], &assignment.InputPathHelpers[1], inputCommitments[0], 1)

	assignment.OutputAmounts[0] = outputAmounts[0]
	assignment.OutputRandomness[0] = outputRandomness[0]
	assignment.Commitments[0] = outputCommitment0

	assignment.OutputAmounts[1] = outputAmounts[1]
	assignment.OutputRandomness[1] = outputRandomness[1]
	assignment.Commitments[1] = outputCommitment1

	intent, err := privacytypes.ComputeTransferIntentV2(privacytypes.TransferIntentV2Input{
		ChainDomainHi:        assignment.ChainDomainHi.(*big.Int),
		ChainDomainLo:        assignment.ChainDomainLo.(*big.Int),
		MerkleRoot:           root,
		AssetID:              assetID,
		Nullifiers:           [2]*big.Int{assignment.Nullifiers[0].(*big.Int), assignment.Nullifiers[1].(*big.Int)},
		Commitments:          [2]*big.Int{outputCommitment0, outputCommitment1},
		UserDisclosureDigest: assignment.UserDisclosureDigest.(*big.Int),
		FullDisclosureDigest: assignment.FullDisclosureDigest.(*big.Int),
		PayloadDigestHi:      assignment.PayloadDigestHi.(*big.Int),
		PayloadDigestLo:      assignment.PayloadDigestLo.(*big.Int),
		ExpiresAtUnix:        assignment.ExpiresAtUnix.(*big.Int).Int64(),
	})
	require.NoError(t, err)
	assignment.OwnerSignature = signSpendMessage(t, intent, inputSpendScalar, inputSpendPubKey)

	return assignment
}

func joinsplitRootFromLeaves(leftLeaf, rightLeaf *big.Int) *big.Int {
	current := privacytypes.ComputeNoteTreeNodeV1(0, leftLeaf, rightLeaf)

	for i := 1; i < MerkleDepth; i++ {
		current = privacytypes.ComputeNoteTreeNodeV1(uint32(i), current, privacytypes.EmptyNoteTreeRootV1(uint32(i)))
	}

	return current
}

func assignJoinSplitPath(path *[MerkleDepth]frontend.Variable, helpers *[MerkleDepth]frontend.Variable, sibling *big.Int, helper int) {
	path[0] = sibling
	helpers[0] = helper

	for i := 1; i < MerkleDepth; i++ {
		path[i] = privacytypes.EmptyNoteTreeRootV1(uint32(i))
		helpers[i] = 0
	}
}

func assignPubKey(target *eddsa.PublicKey, source crypto_tedwards.PointAffine) {
	ax, ay := pointBigInts(source)
	target.A.X = ax
	target.A.Y = ay
}

func mustCanonicalFieldBytesFromBigIntForTest(t testing.TB, value *big.Int) []byte {
	t.Helper()

	bz, err := canonicalFieldBytesFromBigIntForTest(value)
	require.NoError(t, err)
	return bz
}

func canonicalFieldBytesFromBigIntForTest(value *big.Int) ([]byte, error) {
	if value == nil {
		return nil, fmt.Errorf("value is nil")
	}
	bz := value.Bytes()
	if len(bz) > 32 {
		return nil, fmt.Errorf("value exceeds 32 bytes")
	}
	out := make([]byte, 32)
	copy(out[32-len(bz):], bz)
	return out, nil
}
