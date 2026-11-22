package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
)

// NetworkIdentity binds a wallet to a specific genesis, even when chain IDs are reused.
type NetworkIdentity struct {
	ChainID     string `json:"chain_id"`
	GenesisHash string `json:"genesis_hash"`
}

func (id NetworkIdentity) validate() error {
	hash, err := hex.DecodeString(id.GenesisHash)
	if strings.TrimSpace(id.ChainID) == "" || strings.TrimSpace(id.ChainID) != id.ChainID ||
		err != nil || len(hash) != sha256.Size || hex.EncodeToString(hash) != id.GenesisHash {
		return fmt.Errorf("invalid wallet network identity")
	}
	return nil
}

// WalletNetwork contains the identity verified by the scan source and the genesis
// commitments used to recover notes available only in the original wallet. Custom sources can supply it
// explicitly to SyncNotes. A nil GenesisCommitments map means genesis
// membership data is unavailable, while an empty map verifies no commitments.
type WalletNetwork struct {
	Identity           NetworkIdentity
	GenesisCommitments map[[32]byte]struct{}
}

func (network *WalletNetwork) recoverGenesisNotes(notes []SecretFoundNote, spendX, spendY, viewX, viewY privacycrypto.FieldValue) ([]SecretFoundNote, error) {
	recovered := []SecretFoundNote{}
	if network == nil {
		return recovered, nil
	}
	for _, found := range notes {
		note := found.Note
		if !note.ReceiverSpendPubKeyX.Equal(spendX) || !note.ReceiverSpendPubKeyY.Equal(spendY) ||
			!note.ReceiverViewPubKeyX.Equal(viewX) || !note.ReceiverViewPubKeyY.Equal(viewY) {
			continue
		}
		if network.GenesisCommitments == nil {
			if found.Height == 0 && strings.HasPrefix(found.TxHash, "LOCALNET-SEED-") {
				return nil, fmt.Errorf("verified genesis commitments are required to recover localnet seed notes")
			}
			continue
		}
		if len(network.GenesisCommitments) == 0 {
			continue
		}
		commitment, err := note.CommitmentV1()
		if err != nil {
			return nil, fmt.Errorf("recover wallet genesis commitment: %w", err)
		}
		raw := commitment.Bytes()
		if _, exists := network.GenesisCommitments[raw]; !exists {
			continue
		}
		nullifier, err := note.NullifierV1()
		if err != nil {
			return nil, fmt.Errorf("recover wallet genesis nullifier: %w", err)
		}
		nullifierBytes := nullifier.Bytes()
		found.Commitment = hex.EncodeToString(raw[:])
		found.Nullifier = hex.EncodeToString(nullifierBytes[:])
		found.IsSpent = false
		recovered = append(recovered, found)
	}
	return recovered, nil
}
