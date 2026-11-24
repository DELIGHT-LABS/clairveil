package batchtransfer

import (
	"encoding/json"

	"github.com/DELIGHT-LABS/clairveil/internal/notejson"
	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type preparedBatchTransferInputWire struct {
	Note             notejson.Note `json:"note"`
	MerklePath       []string      `json:"merkle_path"`
	MerklePathHelper []uint32      `json:"merkle_path_helper"`
	Nullifier        []byte        `json:"nullifier"`
}

func (p PreparedBatchTransferInput) MarshalJSON() ([]byte, error) {
	return json.Marshal(preparedBatchTransferInputWire{notejson.FromSecret(p.Note), p.MerklePath, p.MerklePathHelper, p.Nullifier})
}

func (p *PreparedBatchTransferInput) UnmarshalJSON(raw []byte) error {
	var w preparedBatchTransferInputWire
	if err := strictjson.Decode(raw, &w); err != nil {
		return err
	}
	note, err := w.Note.SecretNote()
	if err != nil {
		return err
	}
	*p = PreparedBatchTransferInput{Note: note, MerklePath: w.MerklePath, MerklePathHelper: w.MerklePathHelper, Nullifier: w.Nullifier}
	return nil
}

// Field order is part of the existing prepared-payload JSON hash.
type preparedBatchTransferOutputWire struct {
	Kind           OutputKind                      `json:"kind"`
	Note           notejson.Note                   `json:"note"`
	PrivacyPolicy  uint32                          `json:"privacy_policy"`
	DisclosureMode privacytypes.UserDisclosureMode `json:"disclosure_mode"`
	Target         []byte                          `json:"disclosure_target_pubkey,omitempty"`
	User           json.Number                     `json:"user_disclosure_blinding"`
	Full           json.Number                     `json:"full_disclosure_blinding"`
}

func (p PreparedBatchTransferOutput) MarshalJSON() ([]byte, error) {
	return json.Marshal(preparedBatchTransferOutputWire{p.Kind, notejson.FromSecret(p.Note), p.PrivacyPolicy, p.DisclosureMode, p.DisclosureTargetPubKey, notejson.DecimalField(p.UserDisclosureBlinding), notejson.DecimalField(p.FullDisclosureBlinding)})
}

func (p *PreparedBatchTransferOutput) UnmarshalJSON(raw []byte) error {
	var w preparedBatchTransferOutputWire
	if err := strictjson.Decode(raw, &w); err != nil {
		return err
	}
	note, err := w.Note.SecretNote()
	if err != nil {
		return err
	}
	user, err := notejson.ParseDecimalField(w.User)
	if err != nil {
		return err
	}
	full, err := notejson.ParseDecimalField(w.Full)
	if err != nil {
		return err
	}
	*p = PreparedBatchTransferOutput{Kind: w.Kind, Note: note, PrivacyPolicy: w.PrivacyPolicy,
		DisclosureMode: w.DisclosureMode, DisclosureTargetPubKey: w.Target, UserDisclosureBlinding: user, FullDisclosureBlinding: full}
	return nil
}
