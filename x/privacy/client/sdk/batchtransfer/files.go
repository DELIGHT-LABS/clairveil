package batchtransfer

import (
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/internal/inputlimit"
	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
)

// DecodePreparedBatchTransferPayloadJSON decodes the versioned private payload
// without silently accepting unknown fields, duplicate keys, or trailing JSON.
// Callers must still validate the payload at the time it is proved or built.
func DecodePreparedBatchTransferPayloadJSON(payloadBytes []byte) (*PreparedBatchTransferPayload, error) {
	var payload PreparedBatchTransferPayload
	if err := strictjson.Decode(payloadBytes, &payload); err != nil {
		return nil, fmt.Errorf("invalid prepared batch transfer payload JSON: %w", err)
	}
	return &payload, nil
}

func ReadPreparedBatchTransferPayload(path string) (*PreparedBatchTransferPayload, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.RequestBytes)
	if err != nil {
		return nil, err
	}
	return DecodePreparedBatchTransferPayloadJSON(payloadBytes)
}

// DecodePreparedBatchTransferProofJSON applies the same strict framing rules as
// the prepared payload decoder. Payload-hash and expiry validation requires the
// matching payload and is performed by ValidatePreparedBatchTransferProofAt.
func DecodePreparedBatchTransferProofJSON(proofBytes []byte) (*PreparedBatchTransferProof, error) {
	var proof PreparedBatchTransferProof
	if err := strictjson.Decode(proofBytes, &proof); err != nil {
		return nil, fmt.Errorf("invalid prepared batch transfer proof JSON: %w", err)
	}
	return &proof, nil
}

func ReadPreparedBatchTransferProof(path string) (*PreparedBatchTransferProof, error) {
	proofBytes, err := inputlimit.ReadFile(path, inputlimit.ResponseBytes)
	if err != nil {
		return nil, err
	}
	return DecodePreparedBatchTransferProofJSON(proofBytes)
}
