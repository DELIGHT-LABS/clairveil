package circuit

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/constraint"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/cs/r1cs"
	"github.com/stretchr/testify/require"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/circuit/testutil"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
)

const (
	runJoinSplitArtifactProofRotationGate = "CLAIRVEIL_RUN_JOINSPLIT_ARTIFACT_PROOF_ROTATION_GATE"
	previousJoinSplitArtifactDirEnv       = "CLAIRVEIL_PRIVACY_PREVIOUS_ZK_ARTIFACT_DIR"
)

func TestJoinSplitOldAndNewProofIdentitiesAreMutuallyExclusive(t *testing.T) {
	if strings.TrimSpace(os.Getenv(runJoinSplitArtifactProofRotationGate)) != "1" {
		t.Skipf("set %s=1 with current and previous artifact directories", runJoinSplitArtifactProofRotationGate)
	}
	currentDir := strings.TrimSpace(os.Getenv(privacyzk.ZKArtifactDirEnv))
	previousDir := strings.TrimSpace(os.Getenv(previousJoinSplitArtifactDirEnv))
	require.NotEmpty(t, currentDir)
	require.NotEmpty(t, previousDir)

	assignment := buildValidJoinSplitAssignment(t)
	fullWitness, err := frontend.NewWitness(assignment, ecc.BN254.ScalarField())
	require.NoError(t, err)
	publicWitness, err := frontend.NewWitness(assignment, ecc.BN254.ScalarField(), frontend.PublicOnly())
	require.NoError(t, err)

	previousR1CS := readJoinSplitConstraintSystem(t, previousDir)
	// Both proofs here use the current solver. The historical Make target
	// verifies the 99,765-constraint predecessor with its original solver.
	require.Equal(t, joinSplitLegacyControlConstraints, previousR1CS.GetNbConstraints())
	compiledControl := compileJoinSplitCircuitForFeasibility(t, &joinSplitDisclosureBlindingLegacyControl{})
	require.Equal(t, hashSerializedConstraintSystem(t, compiledControl),
		hashArtifactFile(t, filepath.Join(previousDir, privacyzk.JoinSplitR1CSFile)),
		"previous JoinSplit R1CS must match the source control without disclosure-blinding separation")
	previousPK := readJoinSplitProvingKey(t, previousDir)
	previousVK := readJoinSplitVerifyingKey(t, previousDir)
	previousProof, err := groth16.Prove(previousR1CS, previousPK, fullWitness)
	require.NoError(t, err)
	require.NoError(t, groth16.Verify(previousProof, previousVK, publicWitness))
	previousR1CS = nil
	previousPK = nil
	runtime.GC()

	currentR1CS := readJoinSplitConstraintSystem(t, currentDir)
	require.Equal(t, testutil.NoteV1JoinSplitConstraints, currentR1CS.GetNbConstraints())
	compiledCurrentR1CS, err := frontend.Compile(ecc.BN254.ScalarField(), r1cs.NewBuilder, &JoinSplitCircuit{})
	require.NoError(t, err)
	require.Equal(
		t,
		hashSerializedConstraintSystem(t, compiledCurrentR1CS),
		hashArtifactFile(t, filepath.Join(currentDir, privacyzk.JoinSplitR1CSFile)),
		"current JoinSplit R1CS must be the exact serialization of the source JoinSplitCircuit",
	)
	currentPK := readJoinSplitProvingKey(t, currentDir)
	currentVK := readJoinSplitVerifyingKey(t, currentDir)
	currentProof, err := groth16.Prove(currentR1CS, currentPK, fullWitness)
	require.NoError(t, err)
	require.NoError(t, groth16.Verify(currentProof, currentVK, publicWitness))
	require.Error(t, groth16.Verify(previousProof, currentVK, publicWitness))
	require.Error(t, groth16.Verify(currentProof, previousVK, publicWitness))
}

func hashSerializedConstraintSystem(t testing.TB, system constraint.ConstraintSystem) string {
	t.Helper()
	hash := sha256.New()
	_, err := system.WriteTo(hash)
	require.NoError(t, err)
	return hex.EncodeToString(hash.Sum(nil))
}

func hashArtifactFile(t testing.TB, path string) string {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	require.NoError(t, err)
	return hex.EncodeToString(hash.Sum(nil))
}

func readJoinSplitConstraintSystem(t testing.TB, dir string) constraint.ConstraintSystem {
	t.Helper()
	result := groth16.NewCS(ecc.BN254)
	readJoinSplitArtifact(t, filepath.Join(dir, privacyzk.JoinSplitR1CSFile), result)
	return result
}

func readJoinSplitProvingKey(t testing.TB, dir string) groth16.ProvingKey {
	t.Helper()
	result := groth16.NewProvingKey(ecc.BN254)
	readJoinSplitArtifact(t, filepath.Join(dir, privacyzk.JoinSplitPKFile), result)
	return result
}

func readJoinSplitVerifyingKey(t testing.TB, dir string) groth16.VerifyingKey {
	t.Helper()
	result := groth16.NewVerifyingKey(ecc.BN254)
	readJoinSplitArtifact(t, filepath.Join(dir, privacyzk.JoinSplitVKFile), result)
	return result
}

func readJoinSplitArtifact(t testing.TB, path string, artifact interface {
	ReadFrom(io.Reader) (int64, error)
}) {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	_, err = artifact.ReadFrom(file)
	require.NoError(t, err)
}
