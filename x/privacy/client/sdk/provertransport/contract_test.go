package provertransport

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DELIGHT-LABS/clairveil/internal/inputlimit"
	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr/mimc"
	crypto_tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	cryptoeddsa "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards/eddsa"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
	"github.com/consensys/gnark/constraint"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	privacybatchtransfer "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/batchtransfer"
	privacydeposit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/deposit"
	privacyfield "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/field"
	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacytransfer "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/transfer"
	privacywithdraw "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/withdraw"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestDepositProofJSONRoundTripIsStrict(t *testing.T) {
	request := testContractDepositProofRequest(t)
	response := DepositProofResponse{
		Version: DepositProofResponseVersion,
		Proof: privacydeposit.PreparedDepositProof{
			Version:           privacydeposit.PreparedDepositProofVersion,
			NoteCommitmentHex: request.Payload.NoteCommitmentHex,
			ProofHex:          strings.Repeat("00", 164),
		},
	}

	requestJSON, err := json.Marshal(request)
	require.NoError(t, err)
	decodedRequest, err := DecodeDepositProofRequestJSON(requestJSON)
	require.NoError(t, err)
	require.Equal(t, request, *decodedRequest)

	responseJSON, err := json.Marshal(response)
	require.NoError(t, err)
	decodedResponse, err := DecodeDepositProofResponseJSON(responseJSON)
	require.NoError(t, err)
	require.Equal(t, response, *decodedResponse)

	tests := []struct {
		name   string
		decode func([]byte) error
		body   string
	}{
		{name: "request unknown field", decode: func(body []byte) error { _, err := DecodeDepositProofRequestJSON(body); return err }, body: `{"version":"v1","payload":{},"unexpected":true}`},
		{name: "response unknown field", decode: func(body []byte) error { _, err := DecodeDepositProofResponseJSON(body); return err }, body: `{"version":"v1","proof":{},"unexpected":true}`},
		{name: "request duplicate key", decode: func(body []byte) error { _, err := DecodeDepositProofRequestJSON(body); return err }, body: `{"version":"v1","version":"v1","payload":{}}`},
		{name: "response duplicate nested key", decode: func(body []byte) error { _, err := DecodeDepositProofResponseJSON(body); return err }, body: `{"version":"v1","proof":{"version":"v1","version":"v1"}}`},
		{name: "request trailing value", decode: func(body []byte) error { _, err := DecodeDepositProofRequestJSON(body); return err }, body: `{"version":"v1","payload":{}} {}`},
		{name: "response trailing value", decode: func(body []byte) error { _, err := DecodeDepositProofResponseJSON(body); return err }, body: `{"version":"v1","proof":{}} {}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, tt.decode([]byte(tt.body)))
		})
	}
}

func TestDepositProofContractRejectsMissingPayloadOrProofAndUnsupportedVersions(t *testing.T) {
	request := testContractDepositProofRequest(t)

	decodedRequest, err := DecodeDepositProofRequestJSON([]byte(`{"version":"v1"}`))
	require.NoError(t, err)
	require.Error(t, ValidateDepositProofRequest(*decodedRequest))

	decodedResponse, err := DecodeDepositProofResponseJSON([]byte(`{"version":"v1"}`))
	require.NoError(t, err)
	require.Error(t, ValidateDepositProofResponse(request, *decodedResponse))

	tests := []struct {
		name     string
		validate func() error
	}{
		{
			name: "unsupported request envelope version",
			validate: func() error {
				invalid := request
				invalid.Version = "v2"
				return ValidateDepositProofRequest(invalid)
			},
		},
		{
			name: "unsupported request payload version",
			validate: func() error {
				invalid := request
				invalid.Payload.Version = "v2"
				return ValidateDepositProofRequest(invalid)
			},
		},
		{
			name: "unsupported response envelope version",
			validate: func() error {
				return ValidateDepositProofResponse(request, DepositProofResponse{Version: "v2"})
			},
		},
		{
			name: "unsupported response proof version",
			validate: func() error {
				return ValidateDepositProofResponse(request, DepositProofResponse{
					Version: DepositProofResponseVersion,
					Proof: privacydeposit.PreparedDepositProof{
						Version:           "v2",
						NoteCommitmentHex: request.Payload.NoteCommitmentHex,
					},
				})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, tt.validate())
		})
	}
}

func TestDepositProofResponseBindsCommitmentAndRedactsInvalidWitness(t *testing.T) {
	request := testContractDepositProofRequest(t)

	err := ValidateDepositProofResponse(request, DepositProofResponse{
		Version: DepositProofResponseVersion,
		Proof: privacydeposit.PreparedDepositProof{
			Version:           privacydeposit.PreparedDepositProofVersion,
			NoteCommitmentHex: strings.Repeat("01", 32),
			ProofHex:          strings.Repeat("00", 164),
		},
	})
	require.ErrorContains(t, err, "note commitment mismatch")

	canary := strings.Repeat("a", 64)
	invalid := request
	invalid.Payload.RandomnessHex = canary
	err = ValidateDepositProofRequest(invalid)
	require.Error(t, err)
	require.NotContains(t, err.Error(), canary)
}

func testContractDepositProofRequest(t testing.TB) DepositProofRequest {
	t.Helper()
	payload, err := privacydeposit.BuildPreparedDepositProverPayload(testWithdrawFoundNote(7, "uclair", 17).Note)
	require.NoError(t, err)
	request, err := NewDepositProofRequest(*payload)
	require.NoError(t, err)
	return *request
}

func TestBuildTransferProofResponseRoundTrip(t *testing.T) {
	payload, artifacts, runner := testPreparedTransferPayload(t)

	request, err := NewTransferProofRequest(payload)
	require.NoError(t, err)

	response, err := BuildTransferProofResponse(*request, artifacts, runner)
	require.NoError(t, err)
	require.NoError(t, ValidateTransferProofResponse(*request, *response))

	msg, err := request.Payload.ToMsg(response.Proof)
	require.NoError(t, err)
	require.NoError(t, msg.ValidateBasic())
}

func TestBuildBatchTransferProofResponseRoundTrip(t *testing.T) {
	payload, artifacts, runner := testPreparedBatchTransferPayload(t)
	request, err := NewBatchTransferProofRequest(payload)
	require.NoError(t, err)
	response, err := BuildBatchTransferProofResponse(*request, artifacts, runner)
	require.NoError(t, err)
	require.NoError(t, ValidateBatchTransferProofResponse(*request, *response))
	msg, err := privacybatchtransfer.BuildMsgBatchTransfer(&request.Payload, &response.Proof, testBech32AddressWithByte(0x5))
	require.NoError(t, err)
	require.NoError(t, msg.ValidateBasic())
}

func TestValidateTransferProofRequestRejectsHashMismatch(t *testing.T) {
	payload, _, _ := testPreparedTransferPayload(t)
	payload.Creator = sdk.AccAddress(bytes.Repeat([]byte{0x9}, 20)).String()

	err := ValidateTransferProofRequest(TransferProofRequest{
		Version: TransferProofRequestVersion,
		Payload: payload,
	})
	require.ErrorContains(t, err, "hash mismatch")
}

func TestValidateTransferProofRequestRejectsExpiredPayload(t *testing.T) {
	now := time.Now()
	payload, _, _ := testPreparedTransferPayload(t)
	payload.ExpiresAtUnix = now.Add(-time.Minute).Unix()
	payload.PayloadHash = privacytransfer.ComputePreparedTransferPayloadHash(payload)

	err := ValidateTransferProofRequestAt(TransferProofRequest{
		Version: TransferProofRequestVersion,
		Payload: payload,
	}, now)
	require.ErrorContains(t, err, "expired")
}

func TestBuildWithdrawProofResponseRoundTrip(t *testing.T) {
	now := time.Now()
	payload, artifacts, runner := testPreparedWithdrawProverPayload(t, now)

	request, err := NewWithdrawProofRequest(payload, now)
	require.NoError(t, err)

	response, err := BuildWithdrawProofResponse(*request, artifacts, runner, now)
	require.NoError(t, err)
	require.NoError(t, ValidateWithdrawProofResponse(*request, *response, now))

	finalPayload, err := request.Payload.ToPreparedWithdrawPayload(response.Proof, now)
	require.NoError(t, err)
	require.NoError(t, privacywithdraw.ValidatePreparedWithdrawPayloadMetadata(*finalPayload, now))
}

func TestValidateWithdrawProofRequestRejectsExpiredPayload(t *testing.T) {
	now := time.Now()
	payload, _, _ := testPreparedWithdrawProverPayload(t, now)
	payload.ExpiresAtUnix = now.Add(-time.Minute).Unix()
	payload.PayloadHash = privacywithdraw.ComputePreparedWithdrawProverPayloadHash(payload)

	err := ValidateWithdrawProofRequest(WithdrawProofRequest{
		Version: WithdrawProofRequestVersion,
		Payload: payload,
	}, now)
	require.ErrorContains(t, err, "expired")
}

func TestTransferAndWithdrawProofJSONRoundTrip(t *testing.T) {
	now := time.Now()

	transferPayload, transferArtifacts, transferRunner := testPreparedTransferPayload(t)
	transferRequest, err := NewTransferProofRequest(transferPayload)
	require.NoError(t, err)
	transferResponse, err := BuildTransferProofResponse(*transferRequest, transferArtifacts, transferRunner)
	require.NoError(t, err)

	transferRequestJSON, err := transferRequest.MarshalIndentedJSON()
	require.NoError(t, err)
	decodedTransferRequest, err := DecodeTransferProofRequestJSON(transferRequestJSON)
	require.NoError(t, err)
	require.Equal(t, transferRequest.Payload.PayloadHash, decodedTransferRequest.Payload.PayloadHash)

	transferResponseJSON, err := transferResponse.MarshalIndentedJSON()
	require.NoError(t, err)
	decodedTransferResponse, err := DecodeTransferProofResponseJSON(transferResponseJSON)
	require.NoError(t, err)
	require.Equal(t, transferResponse.Proof.PayloadHash, decodedTransferResponse.Proof.PayloadHash)

	withdrawPayload, withdrawArtifacts, withdrawRunner := testPreparedWithdrawProverPayload(t, now)
	withdrawRequest, err := NewWithdrawProofRequest(withdrawPayload, now)
	require.NoError(t, err)
	withdrawResponse, err := BuildWithdrawProofResponse(*withdrawRequest, withdrawArtifacts, withdrawRunner, now)
	require.NoError(t, err)

	withdrawRequestJSON, err := withdrawRequest.MarshalIndentedJSON()
	require.NoError(t, err)
	decodedWithdrawRequest, err := DecodeWithdrawProofRequestJSON(withdrawRequestJSON)
	require.NoError(t, err)
	require.Equal(t, withdrawRequest.Payload.PayloadHash, decodedWithdrawRequest.Payload.PayloadHash)

	withdrawResponseJSON, err := withdrawResponse.MarshalIndentedJSON()
	require.NoError(t, err)
	decodedWithdrawResponse, err := DecodeWithdrawProofResponseJSON(withdrawResponseJSON)
	require.NoError(t, err)
	require.Equal(t, withdrawResponse.Proof.PayloadHash, decodedWithdrawResponse.Proof.PayloadHash)
}

func TestBatchTransferProofJSONDecodeIsStrict(t *testing.T) {
	_, err := DecodeBatchTransferProofRequestJSON([]byte(`{"version":"v1","payload":{},"unexpected":true}`))
	require.ErrorContains(t, err, "unknown field")

	_, err = DecodeBatchTransferProofResponseJSON([]byte(`{"version":"v1","proof":{},"unexpected":true}`))
	require.ErrorContains(t, err, "unknown field")

	_, err = DecodeBatchTransferProofRequestJSON([]byte(`{"version":"v1","payload":{}} {}`))
	require.Error(t, err)

	_, err = DecodeBatchTransferProofRequestJSON([]byte(`{"version":"v1","version":"v1","payload":{}}`))
	require.ErrorContains(t, err, "duplicate JSON object key")
}

func TestTransferAndWithdrawProofJSONDecodeIsStrict(t *testing.T) {
	tests := []struct {
		name   string
		decode func([]byte) error
		body   string
	}{
		{name: "transfer-request", body: `{"version":"v2","payload":{},"unexpected":true}`, decode: func(bz []byte) error { _, err := DecodeTransferProofRequestJSON(bz); return err }},
		{name: "transfer-response", body: `{"version":"v2","proof":{},"unexpected":true}`, decode: func(bz []byte) error { _, err := DecodeTransferProofResponseJSON(bz); return err }},
		{name: "withdraw-request", body: `{"version":"v2","payload":{},"unexpected":true}`, decode: func(bz []byte) error { _, err := DecodeWithdrawProofRequestJSON(bz); return err }},
		{name: "withdraw-response", body: `{"version":"v2","proof":{},"unexpected":true}`, decode: func(bz []byte) error { _, err := DecodeWithdrawProofResponseJSON(bz); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorContains(t, tt.decode([]byte(tt.body)), "unknown field")
		})
	}
}

func TestProofJSONRejectsFieldNameAliases(t *testing.T) {
	_, err := DecodeBatchTransferProofRequestJSON([]byte(`{"Version":"v1","payload":{}}`))
	require.ErrorContains(t, err, `unknown field "Version"`)

	_, err = DecodeTransferProofRequestJSON([]byte(`{"version":"v2","payload":{"root_hex":"01","ROOT_HEX":"02"}}`))
	require.ErrorContains(t, err, `unknown field "ROOT_HEX"`)

	_, err = DecodeErrorResponseJSON([]byte(`{"version":"v1","code":"invalid_request","Message":"invalid"}`))
	require.ErrorContains(t, err, `unknown field "Message"`)
}

func TestProofFileReadersEnforceRequestAndResponseLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proof.json")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	require.NoError(t, os.Truncate(path, inputlimit.ResponseBytes+1))
	_, err := ReadTransferProofResponseFile(path)
	require.ErrorContains(t, err, fmt.Sprintf("input exceeds size limit of %d bytes", inputlimit.ResponseBytes))

	require.NoError(t, os.Truncate(path, inputlimit.RequestBytes+1))
	_, err = ReadTransferProofRequestFile(path)
	require.ErrorContains(t, err, fmt.Sprintf("input exceeds size limit of %d bytes", inputlimit.RequestBytes))
}

func TestProofFilesReplacePermissiveModes(t *testing.T) {
	dir := t.TempDir()
	writers := []struct {
		name  string
		write func(string) error
	}{
		{name: "batch-request", write: (BatchTransferProofRequest{Version: BatchTransferProofRequestVersion}).WriteJSONFile},
		{name: "batch-response", write: (BatchTransferProofResponse{Version: BatchTransferProofResponseVersion}).WriteJSONFile},
		{name: "transfer-request", write: (TransferProofRequest{Version: TransferProofRequestVersion}).WriteJSONFile},
		{name: "transfer-response", write: (TransferProofResponse{Version: TransferProofResponseVersion}).WriteJSONFile},
		{name: "withdraw-request", write: (WithdrawProofRequest{Version: WithdrawProofRequestVersion}).WriteJSONFile},
		{name: "withdraw-response", write: (WithdrawProofResponse{Version: WithdrawProofResponseVersion}).WriteJSONFile},
	}
	for _, writer := range writers {
		t.Run(writer.name, func(t *testing.T) {
			path := filepath.Join(dir, writer.name+".json")
			require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
			require.NoError(t, os.Chmod(path, 0o644))
			require.NoError(t, writer.write(path))
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		})
	}
}

func TestBatchTransferProofFileAtomicallyReplacesSymlink(t *testing.T) {
	dir := t.TempDir()

	targetPath := filepath.Join(dir, "existing-private-artifact.json")
	require.NoError(t, os.WriteFile(targetPath, []byte("existing artifact"), 0o600))
	responsePath := filepath.Join(dir, "batch-response.json")
	if err := os.Symlink(targetPath, responsePath); err != nil {
		t.Skipf("symlink is unavailable: %v", err)
	}
	require.NoError(t, (BatchTransferProofResponse{Version: BatchTransferProofResponseVersion}).WriteJSONFile(responsePath))
	targetBytes, err := os.ReadFile(targetPath)
	require.NoError(t, err)
	require.Equal(t, []byte("existing artifact"), targetBytes)
	info, err := os.Lstat(responsePath)
	require.NoError(t, err)
	require.Zero(t, info.Mode()&os.ModeSymlink)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	tempFiles, err := filepath.Glob(filepath.Join(dir, ".batch-response.json.tmp-*"))
	require.NoError(t, err)
	require.Empty(t, tempFiles)
}

func TestBatchTransferProofResponseRejectsPayloadHashMismatchFirst(t *testing.T) {
	err := ValidateBatchTransferProofResponseAt(
		BatchTransferProofRequest{Version: BatchTransferProofRequestVersion},
		BatchTransferProofResponse{
			Version: BatchTransferProofResponseVersion,
			Proof: privacybatchtransfer.PreparedBatchTransferProof{
				Version:            privacybatchtransfer.PreparedBatchTransferProofVersion,
				RequestPayloadHash: "mutated",
			},
		},
		time.Now(),
	)
	require.ErrorContains(t, err, "payload hash mismatch")
}

func testPreparedTransferPayload(
	t testing.TB,
) (
	privacytransfer.PreparedTransferPayload,
	*transferArtifactProvider,
	*transferProofRunner,
) {
	t.Helper()

	senderSpendPubKey := testPoint(61)
	senderViewPubKey := testPoint(67)
	recipientSpendPubKey := testPoint(71)
	recipientViewPubKey := testPoint(73)
	disclosurePubKey := testPoint(79)
	auditPubKey := testPoint(83)
	selfViewPubKey := testPoint(89)

	inputs := [2]privacyscan.FoundNote{
		{
			Note: privacytypes.Note{
				ReceiverSpendPubKeyX: pointCoordinate(senderSpendPubKey, true),
				ReceiverSpendPubKeyY: pointCoordinate(senderSpendPubKey, false),
				ReceiverViewPubKeyX:  pointCoordinate(senderViewPubKey, true),
				ReceiverViewPubKeyY:  pointCoordinate(senderViewPubKey, false),
				Amount:               big.NewInt(7),
				AssetID:              privacytypes.ComputeAssetIDV1("uclair"),
				Randomness:           big.NewInt(701),
				Memo:                 "input-1",
			},
		},
		{
			Note: privacytypes.Note{
				ReceiverSpendPubKeyX: pointCoordinate(senderSpendPubKey, true),
				ReceiverSpendPubKeyY: pointCoordinate(senderSpendPubKey, false),
				ReceiverViewPubKeyX:  pointCoordinate(senderViewPubKey, true),
				ReceiverViewPubKeyY:  pointCoordinate(senderViewPubKey, false),
				Amount:               big.NewInt(5),
				AssetID:              privacytypes.ComputeAssetIDV1("uclair"),
				Randomness:           big.NewInt(702),
				Memo:                 "input-2",
			},
		},
	}

	rootBytes, err := privacyfield.CanonicalBytesFromBigInt(big.NewInt(909))
	require.NoError(t, err)

	merkleProvider := &transferMerklePathProvider{paths: map[string]*privacytransfer.MerklePathResult{}}
	for _, transferInput := range inputs {
		commitmentHex, err := privacyfield.CanonicalHexFromBigInt(transferInput.Note.ComputeCommitment())
		require.NoError(t, err)
		merkleProvider.paths[commitmentHex] = &privacytransfer.MerklePathResult{
			Root:       rootBytes,
			Path:       testMerkleSiblings(1, 2),
			PathHelper: testMerkleHelpers(0, 1),
		}
	}

	signature := testSignatureBytes()
	signer := &transferNoteSigner{signature: signature}
	artifacts := &transferArtifactProvider{
		r1cs:       groth16.NewCS(ecc.BN254),
		provingKey: groth16.NewProvingKey(ecc.BN254),
	}
	runner := &transferProofRunner{
		proof: groth16.NewProof(ecc.BN254),
	}

	disclosurePubKeyBytes := disclosurePubKey.Bytes()
	auditPubKeyBytes := auditPubKey.Bytes()

	payload, err := privacytransfer.BuildPreparedTransferPayload(
		context.Background(),
		merkleProvider,
		signer,
		privacytransfer.BuildTransferMessageInput{
			Creator:                        sdk.AccAddress(bytes.Repeat([]byte{0x1}, 20)).String(),
			ChainID:                        "clairveil-test-1",
			ExpiresAtUnix:                  2_000_000_000,
			Inputs:                         [2]privacyscan.SecretFoundNote{mustSecretFoundNote(t, inputs[0]), mustSecretFoundNote(t, inputs[1])},
			RecipientSpendPubKey:           recipientSpendPubKey,
			RecipientViewPubKey:            recipientViewPubKey,
			TransferAmount:                 big.NewInt(7),
			TransferDenom:                  "uclair",
			SenderSpendPubKey:              senderSpendPubKey,
			SenderViewPubKey:               senderViewPubKey,
			UserPrivacyPolicy:              privacytypes.TransferPrivacyPolicyDiscloseAmountToFrom,
			UserDisclosureMode:             privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED,
			UserDisclosureTargetPubKey:     disclosurePubKey,
			UserDisclosureTargetPubKeyBz:   append([]byte(nil), disclosurePubKeyBytes[:]...),
			AuditDisclosureTargetPubKey:    auditPubKey,
			AuditDisclosureTargetPubKeyBz:  append([]byte(nil), auditPubKeyBytes[:]...),
			SelfViewDisclosureTargetPubKey: selfViewPubKey,
		},
	)
	require.NoError(t, err)

	return *payload, artifacts, runner
}

func testPreparedWithdrawProverPayload(
	t testing.TB,
	now time.Time,
) (
	privacywithdraw.PreparedWithdrawProverPayload,
	*withdrawArtifactProvider,
	*withdrawProofRunner,
) {
	t.Helper()

	selectedNote := testWithdrawFoundNote(10, "uclair", 701)
	rootBytes, err := privacyfield.CanonicalBytesFromBigInt(big.NewInt(909))
	require.NoError(t, err)
	commitment, err := selectedNote.Note.CommitmentV1()
	require.NoError(t, err)
	commitmentBytes := commitment.Bytes()
	commitmentHex := hex.EncodeToString(commitmentBytes[:])
	recipient, err := sdk.AccAddressFromBech32(testBech32AddressWithByte(0x2))
	require.NoError(t, err)

	source := &withdrawNoteSource{
		responses: [][]privacyscan.SecretFoundNote{{selectedNote}},
	}
	planner := &withdrawAutoPlanner{}
	merklePaths := &withdrawMerklePathProvider{
		paths: map[string]*privacywithdraw.MerklePathResult{
			commitmentHex: {
				Root:       rootBytes,
				Path:       testMerkleSiblings(1, 2),
				PathHelper: testMerkleHelpers(0, 1),
			},
		},
	}
	signer := &withdrawSpendSigner{signature: testSignatureBytes()}
	artifacts := &withdrawArtifactProvider{
		r1cs:       groth16.NewCS(ecc.BN254),
		provingKey: groth16.NewProvingKey(ecc.BN254),
	}
	runner := &withdrawProofRunner{
		proof: groth16.NewProof(ecc.BN254),
	}

	result, err := privacywithdraw.BuildPreparedWithdrawProverPayload(
		context.Background(),
		source,
		planner,
		merklePaths,
		signer,
		privacywithdraw.BuildWithdrawPayloadInput{
			TargetCoin: sdk.NewInt64Coin("uclair", 10),
			Recipient:  recipient,
			ChainID:    "clairveil-local-1",
			ExpiresAt:  now.Add(time.Hour),
			AutoPlan:   false,
		},
	)
	require.NoError(t, err)

	return *result.Payload, artifacts, runner
}

func testPreparedBatchTransferPayload(t testing.TB) (
	privacybatchtransfer.PreparedBatchTransferPayload,
	*batchArtifactProvider,
	*batchProofRunner,
) {
	t.Helper()
	ownerKey, err := cryptoeddsa.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{0x45}, 32)))
	require.NoError(t, err)
	ownerBytes := ownerKey.PublicKey.Bytes()
	ownerSpend, err := privacycrypto.DecodeCanonicalPoint(ownerBytes)
	require.NoError(t, err)
	ownerView := testPoint(43)
	note := privacytypes.Note{
		ReceiverSpendPubKeyX: pointCoordinate(ownerSpend, true), ReceiverSpendPubKeyY: pointCoordinate(ownerSpend, false),
		ReceiverViewPubKeyX: pointCoordinate(ownerView, true), ReceiverViewPubKeyY: pointCoordinate(ownerView, false),
		Amount: big.NewInt(7), AssetID: privacytypes.ComputeAssetIDV1("uclair"), Randomness: big.NewInt(47),
	}
	plan, err := privacybatchtransfer.PlanBatchTransfer(privacybatchtransfer.PlanBatchTransferInput{
		Inputs:           []privacybatchtransfer.InputNote{{Note: mustSecretFoundNote(t, privacyscan.FoundNote{Note: note}).Note}},
		Payments:         []privacybatchtransfer.Payment{{SpendPubKey: testPoint(53), ViewPubKey: testPoint(59), Amount: big.NewInt(7)}},
		OwnerSpendPubKey: ownerSpend, OwnerViewPubKey: ownerView, Mode: privacybatchtransfer.OutputModeCompact,
	})
	require.NoError(t, err)
	prepared, err := privacybatchtransfer.PrepareBatchTransfer(context.Background(), batchMerklePathProvider{}, plan)
	require.NoError(t, err)
	payload, err := privacybatchtransfer.BuildPreparedBatchTransferPayload(prepared, batchStructuredSigner{ownerKey}, privacybatchtransfer.BuildPreparedBatchTransferPayloadInput{
		ChainID: "clairveil-local-1", ExpiresAtUnix: time.Now().Add(time.Hour).Unix(), AuditKeyID: "audit-default", AuditKeyEpoch: 1,
		AuditDisclosureTargetPubKey: testPoint(61), DisableSelfViewDisclosure: true,
	})
	require.NoError(t, err)
	return *payload, &batchArtifactProvider{r1cs: groth16.NewCS(ecc.BN254), provingKey: groth16.NewProvingKey(ecc.BN254)}, &batchProofRunner{proof: groth16.NewProof(ecc.BN254)}
}

type batchMerklePathProvider struct{}

func (batchMerklePathProvider) LookupMerklePath(_ context.Context, commitmentHex string) (*privacybatchtransfer.MerklePathResult, error) {
	commitment, ok := new(big.Int).SetString(commitmentHex, 16)
	if !ok {
		return nil, fmt.Errorf("invalid commitment")
	}
	empty := privacytypes.EmptyNoteTreeRootsV1(32)
	path := make([]string, 32)
	helper := make([]uint32, 32)
	root := new(big.Int).Set(commitment)
	for level := 0; level < 32; level++ {
		path[level] = fmt.Sprintf("%x", empty[level].FillBytes(make([]byte, 32)))
		root = privacytypes.ComputeNoteTreeNodeV1(uint32(level), root, empty[level])
	}
	return &privacybatchtransfer.MerklePathResult{Root: root.FillBytes(make([]byte, 32)), Path: path, PathHelper: helper}, nil
}

type batchStructuredSigner struct{ key *cryptoeddsa.PrivateKey }

func (s batchStructuredSigner) SignBatchTransfer(request privacybatchtransfer.BatchTransferSigningRequest) ([]byte, error) {
	if err := privacybatchtransfer.ValidateBatchTransferSigningRequest(request); err != nil {
		return nil, err
	}
	return s.key.Sign(request.ExpectedIntent.FillBytes(make([]byte, 32)), mimc.NewMiMC())
}

type batchArtifactProvider struct {
	r1cs       constraint.ConstraintSystem
	provingKey groth16.ProvingKey
}

func (p *batchArtifactProvider) BatchJoinSplitR1CS() (constraint.ConstraintSystem, error) {
	return p.r1cs, nil
}

func (p *batchArtifactProvider) BatchJoinSplitProvingKey() (groth16.ProvingKey, error) {
	return p.provingKey, nil
}

type batchProofRunner struct {
	proof   groth16.Proof
	witness witness.Witness
}

func (r *batchProofRunner) ProveBatchJoinSplit(_ constraint.ConstraintSystem, _ groth16.ProvingKey, batchWitness witness.Witness) (groth16.Proof, error) {
	r.witness = batchWitness
	return r.proof, nil
}

type transferMerklePathProvider struct {
	paths map[string]*privacytransfer.MerklePathResult
}

func (s *transferMerklePathProvider) LookupMerklePath(_ context.Context, commitmentHex string) (*privacytransfer.MerklePathResult, error) {
	return s.paths[commitmentHex], nil
}

type transferNoteSigner struct {
	signature []byte
}

func (s *transferNoteSigner) SignOwnerIntent(request privacytransfer.JoinSplitOwnerIntentSigningRequestV1) ([]byte, error) {
	if err := privacytransfer.ValidateJoinSplitOwnerIntentSigningRequestV1(request); err != nil {
		return nil, err
	}
	return append([]byte(nil), s.signature...), nil
}

type transferArtifactProvider struct {
	r1cs       constraint.ConstraintSystem
	provingKey groth16.ProvingKey
}

func (s *transferArtifactProvider) JoinSplitR1CS() (constraint.ConstraintSystem, error) {
	return s.r1cs, nil
}

func (s *transferArtifactProvider) JoinSplitProvingKey() (groth16.ProvingKey, error) {
	return s.provingKey, nil
}

type transferProofRunner struct {
	proof   groth16.Proof
	witness witness.Witness
}

func (s *transferProofRunner) ProveJoinSplit(_ constraint.ConstraintSystem, _ groth16.ProvingKey, witness witness.Witness) (groth16.Proof, error) {
	s.witness = witness
	return s.proof, nil
}

type withdrawNoteSource struct {
	responses [][]privacyscan.SecretFoundNote
}

func (s *withdrawNoteSource) LoadFoundNotes(_ context.Context) ([]privacyscan.SecretFoundNote, error) {
	if len(s.responses) == 0 {
		return nil, nil
	}
	return append([]privacyscan.SecretFoundNote(nil), s.responses[0]...), nil
}

type withdrawAutoPlanner struct{}

func (*withdrawAutoPlanner) AutoPlanExactMatchNote(_ context.Context, _ sdk.Coin) error {
	return nil
}

type withdrawMerklePathProvider struct {
	paths map[string]*privacywithdraw.MerklePathResult
}

func (s *withdrawMerklePathProvider) LookupMerklePath(_ context.Context, commitmentHex string) (*privacywithdraw.MerklePathResult, error) {
	return s.paths[commitmentHex], nil
}

type withdrawSpendSigner struct {
	signature []byte
}

func (s *withdrawSpendSigner) SignSpendIntent(_ *big.Int) ([]byte, error) {
	return append([]byte(nil), s.signature...), nil
}

type withdrawArtifactProvider struct {
	r1cs       constraint.ConstraintSystem
	provingKey groth16.ProvingKey
}

func (s *withdrawArtifactProvider) SpendR1CS() (constraint.ConstraintSystem, error) {
	return s.r1cs, nil
}

func (s *withdrawArtifactProvider) SpendProvingKey() (groth16.ProvingKey, error) {
	return s.provingKey, nil
}

type withdrawProofRunner struct {
	proof   groth16.Proof
	witness witness.Witness
}

func (s *withdrawProofRunner) ProveSpend(_ constraint.ConstraintSystem, _ groth16.ProvingKey, witness witness.Witness) (groth16.Proof, error) {
	s.witness = witness
	return s.proof, nil
}

func testWithdrawFoundNote(amount int64, denom string, randomness int64) privacyscan.SecretFoundNote {
	spendPubKey := testPoint(31)
	viewPubKey := testPoint(37)
	spendX, spendY, err := privacycrypto.PublicPointFieldValues(*spendPubKey)
	if err != nil {
		panic(err)
	}
	viewX, viewY, err := privacycrypto.PublicPointFieldValues(*viewPubKey)
	if err != nil {
		panic(err)
	}
	note, err := privacytypes.NewSecretNoteV1(spendX, spendY, viewX, viewY, privacyamount.FromUint64(uint64(amount)), privacytypes.ComputeSecretAssetIDV1(denom), privacycrypto.FieldValueFromUint64(uint64(randomness)), "")
	if err != nil {
		panic(err)
	}
	return privacyscan.SecretFoundNote{Note: *note}
}

func testPoint(value int64) *crypto_tedwards.PointAffine {
	curve := crypto_tedwards.GetEdwardsCurve()
	var pubKey crypto_tedwards.PointAffine
	pubKey.ScalarMultiplication(&curve.Base, big.NewInt(value))
	return &pubKey
}

func pointCoordinate(point *crypto_tedwards.PointAffine, x bool) *big.Int {
	value := new(big.Int)
	if x {
		point.X.BigInt(value)
		return value
	}
	point.Y.BigInt(value)
	return value
}

func testSignatureBytes() []byte {
	signaturePubKey := testPoint(17)
	pointBytes := signaturePubKey.Bytes()
	signatureBytes := make([]byte, 64)
	copy(signatureBytes[:32], pointBytes[:])

	sValue := big.NewInt(19).Bytes()
	copy(signatureBytes[64-len(sValue):], sValue)
	return signatureBytes
}

func testBech32AddressWithByte(b byte) string {
	return sdk.AccAddress(bytes.Repeat([]byte{b}, 20)).String()
}

func mustSecretFoundNote(t testing.TB, found privacyscan.FoundNote) privacyscan.SecretFoundNote {
	t.Helper()
	plain, err := privacytypes.MarshalNotePlaintextV1(&found.Note)
	require.NoError(t, err)
	note, err := privacytypes.UnmarshalSecretNotePlaintextV1(plain)
	require.NoError(t, err)
	commitment, err := note.CommitmentV1()
	require.NoError(t, err)
	nullifier, err := note.NullifierV1()
	require.NoError(t, err)
	commitmentBytes, nullifierBytes := commitment.Bytes(), nullifier.Bytes()
	return privacyscan.SecretFoundNote{Note: *note, Nullifier: fmt.Sprintf("%x", nullifierBytes[:]), Commitment: fmt.Sprintf("%x", commitmentBytes[:]), TxHash: found.TxHash, Height: found.Height, IsSpent: found.IsSpent}
}

func testMerkleSiblings(first ...int) []string {
	path := make([]string, circuit.MerkleDepth)
	for i := range path {
		var value int
		if i < len(first) {
			value = first[i]
		}
		path[i] = fmt.Sprintf("%064x", value)
	}
	return path
}

func testMerkleHelpers(first ...uint32) []uint32 {
	helpers := make([]uint32, circuit.MerkleDepth)
	copy(helpers, first)
	return helpers
}
