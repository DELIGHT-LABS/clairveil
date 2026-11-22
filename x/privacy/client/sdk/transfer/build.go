package transfer

import (
	"bytes"
	"context"
	"fmt"
	"math/big"

	crypto_tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"

	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type BuildTransferMessageInput struct {
	Creator                        string
	ChainID                        string
	ExpiresAtUnix                  int64
	Inputs                         [2]privacyscan.SecretFoundNote
	RecipientSpendPubKey           *crypto_tedwards.PointAffine
	RecipientViewPubKey            *crypto_tedwards.PointAffine
	TransferAmount                 *big.Int
	TransferDenom                  string
	SenderSpendPubKey              *crypto_tedwards.PointAffine
	SenderViewPubKey               *crypto_tedwards.PointAffine
	UserPrivacyPolicy              uint32
	UserDisclosureMode             privacytypes.UserDisclosureMode
	UserDisclosureTargetPubKey     *crypto_tedwards.PointAffine
	UserDisclosureTargetPubKeyBz   []byte
	AuditDisclosureTargetPubKey    *crypto_tedwards.PointAffine
	AuditDisclosureTargetPubKeyBz  []byte
	DisableSelfViewDisclosure      bool
	SelfViewDisclosureTargetPubKey *crypto_tedwards.PointAffine
}

func BuildTransferMessage(
	ctx context.Context,
	merklePaths MerklePathProvider,
	signer OwnerIntentSigner,
	artifacts JoinSplitArtifactProvider,
	runner JoinSplitProofRunner,
	input BuildTransferMessageInput,
) (*privacytypes.MsgTransfer, error) {
	preparedPayload, err := BuildPreparedTransferPayload(ctx, merklePaths, signer, input)
	if err != nil {
		return nil, err
	}
	proof, err := BuildPreparedTransferProof(*preparedPayload, artifacts, runner)
	if err != nil {
		return nil, err
	}
	return preparedPayload.ToMsg(*proof)
}

// resolveDisclosureTarget snapshots the point for encryption and derives its
// wire encoding. The optional encoding must match that point exactly.
func resolveDisclosureTarget(point *crypto_tedwards.PointAffine, provided []byte) (*crypto_tedwards.PointAffine, []byte, error) {
	if point == nil {
		if len(provided) != 0 {
			return nil, nil, fmt.Errorf("encoded disclosure target has no matching public key")
		}
		return nil, nil, nil
	}
	key := *point
	pointBytes := key.Bytes()
	if len(provided) != 0 && !bytes.Equal(provided, pointBytes[:]) {
		return nil, nil, fmt.Errorf("encoded disclosure target does not match the public key")
	}
	return &key, pointBytes[:], nil
}
