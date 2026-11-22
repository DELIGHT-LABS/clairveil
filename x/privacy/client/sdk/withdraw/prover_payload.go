package withdraw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	crypto_tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/DELIGHT-LABS/clairveil/internal/inputlimit"
	privatefile "github.com/DELIGHT-LABS/clairveil/internal/privatefile"
	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	privacyfield "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/field"
	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
)

const (
	PreparedWithdrawProverPayloadVersion = "v2"
	PreparedWithdrawProofVersion         = "v2"
)

type PreparedWithdrawProverPayload struct {
	Version                 string   `json:"version"`
	RootHex                 string   `json:"root_hex"`
	NullifierHex            string   `json:"nullifier_hex"`
	Amount                  string   `json:"amount"`
	AssetDenom              string   `json:"asset_denom"`
	AssetIDHex              string   `json:"asset_id_hex"`
	Recipient               string   `json:"recipient"`
	RecipientBytesHex       string   `json:"recipient_bytes_hex"`
	ChainID                 string   `json:"chain_id"`
	ExpiresAtUnix           int64    `json:"expires_at_unix"`
	NoteRandomnessHex       string   `json:"note_randomness_hex"`
	SpendPubKeyHex          string   `json:"spend_pubkey_hex"`
	ViewPubKeyHex           string   `json:"view_pubkey_hex"`
	MerklePath              []string `json:"merkle_path"`
	MerklePathHelper        []uint32 `json:"merkle_path_helper"`
	SpendIntentSignatureHex string   `json:"spend_intent_signature_hex"`
	PayloadHash             string   `json:"payload_hash"`
}

type PreparedWithdrawProof struct {
	Version     string `json:"version"`
	PayloadHash string `json:"payload_hash"`
	ProofHex    string `json:"proof_hex"`
}

type BuildPreparedWithdrawProverPayloadResult struct {
	SelectedNote privacyscan.SecretFoundNote
	Payload      *PreparedWithdrawProverPayload
}

func BuildPreparedWithdrawProverPayload(
	ctx context.Context,
	source ExactMatchNoteSource,
	planner ExactMatchAutoPlanner,
	merklePaths MerklePathProvider,
	signer SpendIntentSigner,
	input BuildWithdrawPayloadInput,
) (*BuildPreparedWithdrawProverPayloadResult, error) {
	if source == nil {
		return nil, fmt.Errorf("an exact-match note source is required to build a withdraw prover payload")
	}
	if merklePaths == nil {
		return nil, fmt.Errorf("a merkle path provider is required to build a withdraw prover payload")
	}
	if signer == nil {
		return nil, fmt.Errorf("a spend intent signer is required to build a withdraw prover payload")
	}
	if err := validateBuildWithdrawPayloadInput(input); err != nil {
		return nil, err
	}

	if planner != nil && input.AutoPlan {
		planner = expiringWithdrawAutoPlanner{ExactMatchAutoPlanner: planner, expiresAt: input.ExpiresAt}
	}
	selectedFoundNote, err := ResolveExactMatchSpendableNote(ctx, source, planner, input.TargetCoin, input.AutoPlan)
	if err != nil {
		return nil, err
	}
	if err := checkWithdrawPayloadExpiry(input.ExpiresAt); err != nil {
		return nil, err
	}

	preparedWithdraw, err := PrepareSpendWithdraw(
		ctx,
		merklePaths,
		signer,
		PrepareSpendWithdrawInput{
			Note:           *selectedFoundNote,
			RecipientBytes: input.Recipient.Bytes(),
			ChainID:        strings.TrimSpace(input.ChainID),
			ExpiresAtUnix:  input.ExpiresAt.Unix(),
		},
	)
	if err != nil {
		return nil, err
	}

	rootHex, err := canonicalHexFromBytes(preparedWithdraw.RootBytes, "root")
	if err != nil {
		return nil, err
	}
	assetRaw := selectedFoundNote.Note.AssetID.Bytes()
	assetIDHex := hex.EncodeToString(assetRaw[:])
	randomnessRaw := selectedFoundNote.Note.Randomness.Bytes()
	randomnessHex := hex.EncodeToString(randomnessRaw[:])
	spendPubKeyHex, err := withdrawNotePubKeyHex(selectedFoundNote.Note, true)
	if err != nil {
		return nil, fmt.Errorf("invalid withdraw spend key: %w", err)
	}
	viewPubKeyHex, err := withdrawNotePubKeyHex(selectedFoundNote.Note, false)
	if err != nil {
		return nil, fmt.Errorf("invalid withdraw view key: %w", err)
	}

	payload := &PreparedWithdrawProverPayload{
		Version:                 PreparedWithdrawProverPayloadVersion,
		RootHex:                 rootHex,
		NullifierHex:            hex.EncodeToString(preparedWithdraw.NullifierBytes),
		Amount:                  input.TargetCoin.Amount.String(),
		AssetDenom:              input.TargetCoin.Denom,
		AssetIDHex:              assetIDHex,
		Recipient:               input.Recipient.String(),
		RecipientBytesHex:       hex.EncodeToString(input.Recipient.Bytes()),
		ChainID:                 strings.TrimSpace(input.ChainID),
		ExpiresAtUnix:           input.ExpiresAt.Unix(),
		NoteRandomnessHex:       randomnessHex,
		SpendPubKeyHex:          spendPubKeyHex,
		ViewPubKeyHex:           viewPubKeyHex,
		MerklePath:              append([]string(nil), preparedWithdraw.MerklePath...),
		MerklePathHelper:        append([]uint32(nil), preparedWithdraw.PathHelper...),
		SpendIntentSignatureHex: hex.EncodeToString(preparedWithdraw.Signature),
	}
	payload.PayloadHash = ComputePreparedWithdrawProverPayloadHash(*payload)

	return &BuildPreparedWithdrawProverPayloadResult{
		SelectedNote: *selectedFoundNote,
		Payload:      payload,
	}, nil
}

func ComputePreparedWithdrawProverPayloadHash(payload PreparedWithdrawProverPayload) string {
	var b strings.Builder

	write := func(value string) {
		b.WriteString(value)
		b.WriteByte('\n')
	}
	writeSlice := func(values []string) {
		write(strconv.Itoa(len(values)))
		for _, value := range values {
			write(value)
		}
	}
	writeUint32Slice := func(values []uint32) {
		write(strconv.Itoa(len(values)))
		for _, value := range values {
			write(strconv.FormatUint(uint64(value), 10))
		}
	}

	write(payload.Version)
	write(payload.RootHex)
	write(payload.NullifierHex)
	write(payload.Amount)
	write(payload.AssetDenom)
	write(payload.AssetIDHex)
	write(payload.Recipient)
	write(payload.RecipientBytesHex)
	write(payload.ChainID)
	write(strconv.FormatInt(payload.ExpiresAtUnix, 10))
	write(payload.NoteRandomnessHex)
	write(payload.SpendPubKeyHex)
	write(payload.ViewPubKeyHex)
	writeSlice(payload.MerklePath)
	writeUint32Slice(payload.MerklePathHelper)
	write(payload.SpendIntentSignatureHex)

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func ValidatePreparedWithdrawProverPayloadMetadata(payload PreparedWithdrawProverPayload, now time.Time) error {
	if payload.Version != PreparedWithdrawProverPayloadVersion {
		return fmt.Errorf("unsupported withdraw prover payload version %q (expected %q)", payload.Version, PreparedWithdrawProverPayloadVersion)
	}
	if payload.PayloadHash == "" || payload.PayloadHash != ComputePreparedWithdrawProverPayloadHash(payload) {
		return fmt.Errorf("withdraw prover payload hash mismatch; the file may have been modified after preparation")
	}
	if strings.TrimSpace(payload.ChainID) == "" {
		return fmt.Errorf("withdraw prover payload chain_id is required")
	}
	if payload.ExpiresAtUnix <= 0 {
		return fmt.Errorf("withdraw prover payload expires_at_unix must be positive")
	}
	if now.Unix() >= payload.ExpiresAtUnix {
		return fmt.Errorf("withdraw prover payload expired; regenerate it before requesting a proof")
	}

	if _, err := privacyfield.DecodeCanonicalHex(payload.RootHex, "root"); err != nil {
		return err
	}
	if _, err := privacyfield.DecodeCanonicalHex(payload.NullifierHex, "nullifier"); err != nil {
		return err
	}
	if _, err := parseWithdrawAmount(payload.Amount); err != nil {
		return err
	}
	if strings.TrimSpace(payload.AssetDenom) == "" {
		return fmt.Errorf("withdraw prover payload asset_denom is required")
	}
	assetID, err := decodeCanonicalHexBigInt(payload.AssetIDHex, "asset id")
	if err != nil {
		return err
	}
	if assetID.Cmp(privacytypes.ComputeAssetIDV1(payload.AssetDenom)) != 0 {
		return fmt.Errorf("withdraw prover payload asset_denom %q does not match asset_id_hex %s", payload.AssetDenom, payload.AssetIDHex)
	}

	recipient, err := sdk.AccAddressFromBech32(payload.Recipient)
	if err != nil {
		return fmt.Errorf("invalid withdraw prover payload recipient: %w", err)
	}
	recipientBytes, err := decodeOpaqueHex(payload.RecipientBytesHex, "recipient bytes")
	if err != nil {
		return err
	}
	if !bytesEqual(recipient.Bytes(), recipientBytes) {
		return fmt.Errorf("withdraw prover payload recipient_bytes_hex does not match recipient")
	}

	if _, err := privacyfield.DecodeCanonicalHex(payload.NoteRandomnessHex, "note randomness"); err != nil {
		return err
	}
	if _, err := decodePublicKeyHex(payload.SpendPubKeyHex, "spend pubkey"); err != nil {
		return err
	}
	if _, err := decodePublicKeyHex(payload.ViewPubKeyHex, "view pubkey"); err != nil {
		return err
	}
	signatureBytes, err := decodeSignatureHex(payload.SpendIntentSignatureHex)
	if err != nil {
		return fmt.Errorf("invalid spend intent signature: %w", err)
	}
	if _, err := privacycrypto.DecodeCanonicalEdDSASignature(signatureBytes); err != nil {
		return fmt.Errorf("invalid spend intent signature: %w", err)
	}

	return nil
}

func DecodePreparedWithdrawProverPayloadJSON(payloadBytes []byte) (*PreparedWithdrawProverPayload, error) {
	var payload PreparedWithdrawProverPayload
	if err := strictjson.Decode(payloadBytes, &payload); err != nil {
		return nil, fmt.Errorf("invalid withdraw prover payload JSON: %w", err)
	}
	return &payload, nil
}

func ReadPreparedWithdrawProverPayloadFile(path string) (*PreparedWithdrawProverPayload, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.RequestBytes)
	if err != nil {
		return nil, err
	}
	return DecodePreparedWithdrawProverPayloadJSON(payloadBytes)
}

func (p PreparedWithdrawProverPayload) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

func (p PreparedWithdrawProverPayload) WriteJSONFile(path string) error {
	payloadBytes, err := p.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return privatefile.Write(path, payloadBytes)
}

func BuildPreparedWithdrawProof(
	payload PreparedWithdrawProverPayload,
	artifacts SpendArtifactProvider,
	runner SpendProofRunner,
) (*PreparedWithdrawProof, error) {
	proofBytes, err := ProvePreparedWithdrawPayload(payload, artifacts, runner)
	if err != nil {
		return nil, err
	}

	return &PreparedWithdrawProof{
		Version:     PreparedWithdrawProofVersion,
		PayloadHash: payload.PayloadHash,
		ProofHex:    hex.EncodeToString(proofBytes),
	}, nil
}

func ValidatePreparedWithdrawProof(payload PreparedWithdrawProverPayload, proof PreparedWithdrawProof, now time.Time) error {
	if proof.Version != PreparedWithdrawProofVersion {
		return fmt.Errorf("unsupported withdraw proof version %q (expected %q)", proof.Version, PreparedWithdrawProofVersion)
	}
	if err := ValidatePreparedWithdrawProverPayloadMetadata(payload, now); err != nil {
		return err
	}
	if proof.PayloadHash == "" || proof.PayloadHash != payload.PayloadHash {
		return fmt.Errorf("withdraw proof payload hash mismatch")
	}
	proofBytes, err := hex.DecodeString(proof.ProofHex)
	if err != nil {
		return fmt.Errorf("invalid withdraw proof hex: %w", err)
	}
	if err := privacyzk.ValidateCanonicalProofBN254(proofBytes); err != nil {
		return fmt.Errorf("invalid withdraw proof encoding: %w", err)
	}
	return nil
}

func DecodePreparedWithdrawProofJSON(payloadBytes []byte) (*PreparedWithdrawProof, error) {
	var proof PreparedWithdrawProof
	if err := strictjson.Decode(payloadBytes, &proof); err != nil {
		return nil, fmt.Errorf("invalid withdraw proof JSON: %w", err)
	}
	return &proof, nil
}

func ReadPreparedWithdrawProofFile(path string) (*PreparedWithdrawProof, error) {
	proofBytes, err := inputlimit.ReadFile(path, inputlimit.ResponseBytes)
	if err != nil {
		return nil, err
	}
	return DecodePreparedWithdrawProofJSON(proofBytes)
}

func (p PreparedWithdrawProof) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

func (p PreparedWithdrawProof) WriteJSONFile(path string) error {
	proofBytes, err := p.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return privatefile.Write(path, proofBytes)
}

func (p PreparedWithdrawProverPayload) ToPreparedWithdrawPayload(proof PreparedWithdrawProof, now time.Time) (*PreparedWithdrawPayload, error) {
	if err := ValidatePreparedWithdrawProof(p, proof, now); err != nil {
		return nil, err
	}

	proofBytes, err := hex.DecodeString(proof.ProofHex)
	if err != nil {
		return nil, fmt.Errorf("invalid withdraw proof hex: %w", err)
	}
	rootBytes, err := privacyfield.DecodeCanonicalHex(p.RootHex, "root")
	if err != nil {
		return nil, err
	}
	nullifierBytes, err := privacyfield.DecodeCanonicalHex(p.NullifierHex, "nullifier")
	if err != nil {
		return nil, err
	}
	coin, err := sdk.ParseCoinNormalized(strings.TrimSpace(p.Amount) + strings.TrimSpace(p.AssetDenom))
	if err != nil {
		return nil, fmt.Errorf("invalid withdraw amount/denom pair: %w", err)
	}

	return BuildPreparedWithdrawPayload(BuildPreparedWithdrawPayloadInput{
		ProofBytes:     proofBytes,
		RootBytes:      rootBytes,
		NullifierBytes: nullifierBytes,
		Amount:         coin.String(),
		Recipient:      p.Recipient,
		ChainID:        p.ChainID,
		ExpiresAtUnix:  p.ExpiresAtUnix,
	})
}

func ProvePreparedWithdrawPayload(
	payload PreparedWithdrawProverPayload,
	artifacts SpendArtifactProvider,
	runner SpendProofRunner,
) ([]byte, error) {
	assignment, err := buildSpendAssignmentFromPreparedWithdrawPayload(payload, time.Now())
	if err != nil {
		return nil, err
	}
	return ProveSpendWithdrawAssignment(assignment, artifacts, runner)
}

func buildSpendAssignmentFromPreparedWithdrawPayload(payload PreparedWithdrawProverPayload, now time.Time) (*circuit.SpendCircuit, error) {
	if err := ValidatePreparedWithdrawProverPayloadMetadata(payload, now); err != nil {
		return nil, err
	}

	rootBytes, err := privacyfield.DecodeCanonicalHex(payload.RootHex, "root")
	if err != nil {
		return nil, err
	}
	nullifier, err := decodeCanonicalHexBigInt(payload.NullifierHex, "nullifier")
	if err != nil {
		return nil, err
	}
	amount, err := parseWithdrawAmount(payload.Amount)
	if err != nil {
		return nil, err
	}
	assetID, err := decodeCanonicalHexBigInt(payload.AssetIDHex, "asset id")
	if err != nil {
		return nil, err
	}
	recipientBytes, err := decodeOpaqueHex(payload.RecipientBytesHex, "recipient bytes")
	if err != nil {
		return nil, err
	}
	randomness, err := decodeWithdrawSecretField(payload.NoteRandomnessHex, "note randomness")
	if err != nil {
		return nil, err
	}
	spendPubKey, err := decodePublicKeyHex(payload.SpendPubKeyHex, "spend pubkey")
	if err != nil {
		return nil, err
	}
	viewPubKey, err := decodePublicKeyHex(payload.ViewPubKeyHex, "view pubkey")
	if err != nil {
		return nil, err
	}
	signatureBytes, err := decodeSignatureHex(payload.SpendIntentSignatureHex)
	if err != nil {
		return nil, fmt.Errorf("invalid spend intent signature: %w", err)
	}
	chainDomain, err := privacytypes.ComputeChainDomainV1(payload.ChainID, privacytypes.ActiveCircuitSetID)
	if err != nil {
		return nil, err
	}
	recipientDigest, err := privacytypes.ComputeWithdrawRecipientDigestV1(recipientBytes)
	if err != nil {
		return nil, err
	}

	sx, sy, err := privacycrypto.PublicPointFieldValues(*spendPubKey)
	if err != nil {
		return nil, err
	}
	vx, vy, err := privacycrypto.PublicPointFieldValues(*viewPubKey)
	if err != nil {
		return nil, err
	}
	asset, err := decodeWithdrawSecretField(payload.AssetIDHex, "asset id")
	if err != nil {
		return nil, err
	}
	nativeAmount, err := privacytypes.Amount128FromBigInt(amount)
	if err != nil {
		return nil, err
	}
	note := privacytypes.SecretNoteV1{ReceiverSpendPubKeyX: sx, ReceiverSpendPubKeyY: sy, ReceiverViewPubKeyX: vx, ReceiverViewPubKeyY: vy, Amount: nativeAmount, AssetID: asset, Randomness: randomness}
	if err := note.ValidateV1(); err != nil {
		return nil, err
	}
	expectedNullifier, err := note.NullifierV1()
	if err != nil {
		return nil, err
	}
	expectedBytes := expectedNullifier.Bytes()
	if new(big.Int).SetBytes(expectedBytes[:]).Cmp(nullifier) != 0 {
		return nil, fmt.Errorf("withdraw nullifier does not match payload witness")
	}
	// Only after fixed-secret validation, export canonical bytes as a witness.
	witnessRandomness := randomness.Bytes()
	assignment := &circuit.SpendCircuit{
		MerkleRoot:        new(big.Int).SetBytes(rootBytes),
		ChainDomainHi:     chainDomain.Hi,
		ChainDomainLo:     chainDomain.Lo,
		ExpiresAtUnix:     big.NewInt(payload.ExpiresAtUnix),
		Amount:            amount,
		RecipientDigestHi: recipientDigest.Hi,
		RecipientDigestLo: recipientDigest.Lo,
		AssetID:           assetID,
		Nullifier:         nullifier,
		Randomness:        new(big.Int).SetBytes(witnessRandomness[:]),
	}
	assignPubKey(&assignment.ReceiverSpendPubKey, *spendPubKey)
	assignPubKey(&assignment.ReceiverViewPubKey, *viewPubKey)
	if err := assignSignature(&assignment.Signature, signatureBytes); err != nil {
		return nil, fmt.Errorf("invalid spend intent signature: %w", err)
	}

	pathNodes, pathHelpers, err := privacyfield.DecodeMerkleProof(payload.MerklePath, payload.MerklePathHelper, circuit.MerkleDepth)
	if err != nil {
		return nil, fmt.Errorf("invalid withdraw merkle path: %w", err)
	}
	for depth := 0; depth < circuit.MerkleDepth; depth++ {
		assignment.Path[depth] = pathNodes[depth]
		assignment.PathHelper[depth] = pathHelpers[depth]
	}

	return assignment, nil
}

func validateBuildWithdrawPayloadInput(input BuildWithdrawPayloadInput) error {
	if !input.TargetCoin.IsValid() || !input.TargetCoin.Amount.IsPositive() {
		return fmt.Errorf("target coin must be a valid positive coin")
	}
	if err := privacytypes.ValidateShieldedAmount("target coin amount", input.TargetCoin.Amount.BigInt()); err != nil {
		return err
	}
	if input.Recipient.Empty() {
		return fmt.Errorf("recipient address is required to build a withdraw payload")
	}
	if strings.TrimSpace(input.ChainID) == "" {
		return fmt.Errorf("chain id is required to build a withdraw payload")
	}
	if input.ExpiresAt.IsZero() {
		return fmt.Errorf("expires_at is required to build a withdraw payload")
	}
	return checkWithdrawPayloadExpiry(input.ExpiresAt)
}

type expiringWithdrawAutoPlanner struct {
	ExactMatchAutoPlanner
	expiresAt time.Time
}

func (p expiringWithdrawAutoPlanner) AutoPlanExactMatchNote(ctx context.Context, targetCoin sdk.Coin) error {
	if err := checkWithdrawPayloadExpiry(p.expiresAt); err != nil {
		return err
	}
	return p.ExactMatchAutoPlanner.AutoPlanExactMatchNote(ctx, targetCoin)
}

func checkWithdrawPayloadExpiry(expiresAt time.Time) error {
	if expiresAt.Unix() <= time.Now().Unix() {
		return fmt.Errorf("withdraw prover payload expires_at must be in the future")
	}
	return nil
}

func canonicalHexFromBytes(bz []byte, fieldName string) (string, error) {
	if err := privacyfield.ValidateCanonicalBytes32(bz); err != nil {
		return "", fmt.Errorf("invalid %s: %w", fieldName, err)
	}
	return hex.EncodeToString(bz), nil
}

func parseWithdrawAmount(value string) (*big.Int, error) {
	parsed, err := privacytypes.ParseCanonicalShieldedAmount("withdraw prover payload amount", value)
	if err != nil {
		return nil, err
	}
	if parsed.Sign() <= 0 {
		return nil, fmt.Errorf("withdraw prover payload amount must be a positive canonical decimal string")
	}
	return parsed, nil
}

func decodeCanonicalHexBigInt(value, fieldName string) (*big.Int, error) {
	bz, err := privacyfield.DecodeCanonicalHex(value, fieldName)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(bz), nil
}

func decodePublicKeyHex(value, fieldName string) (*crypto_tedwards.PointAffine, error) {
	bz, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("invalid %s hex: %w", fieldName, err)
	}
	point, err := privacycrypto.DecodeCanonicalPoint(bz)
	if err != nil {
		return nil, fmt.Errorf("invalid %s bytes: %w", fieldName, err)
	}
	return point, nil
}

func decodeSignatureHex(value string) ([]byte, error) {
	signatureBytes, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, err
	}
	if len(signatureBytes) != 64 {
		return nil, fmt.Errorf("signature must be 64 bytes")
	}
	if _, err := privacycrypto.DecodeCanonicalEdDSASignature(signatureBytes); err != nil {
		return nil, err
	}
	return signatureBytes, nil
}

func decodeOpaqueHex(value, fieldName string) ([]byte, error) {
	bz, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("invalid %s hex: %w", fieldName, err)
	}
	return bz, nil
}

func withdrawNotePubKeyHex(note privacytypes.SecretNoteV1, spend bool) (string, error) {
	x, y := note.ReceiverViewPubKeyX, note.ReceiverViewPubKeyY
	if spend {
		x, y = note.ReceiverSpendPubKeyX, note.ReceiverSpendPubKeyY
	}
	raw, err := privacycrypto.LegacyCompressedPointFromFieldValues(x, y)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func pointAffineCoordinate(point *crypto_tedwards.PointAffine, x bool) *big.Int {
	coordinate := new(big.Int)
	if x {
		point.X.BigInt(coordinate)
		return coordinate
	}
	point.Y.BigInt(coordinate)
	return coordinate
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func decodeWithdrawSecretField(value, name string) (privacycrypto.FieldValue, error) {
	raw, err := privacyfield.DecodeCanonicalHex(value, name)
	if err != nil {
		return privacycrypto.FieldValue{}, err
	}
	defer clear(raw)
	return privacycrypto.ParseFieldValueBE32(raw)
}
