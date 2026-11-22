package provertransport

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/DELIGHT-LABS/clairveil/internal/inputlimit"
	privatefile "github.com/DELIGHT-LABS/clairveil/internal/privatefile"
	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
	privacybatchtransfer "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/batchtransfer"
	privacydeposit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/deposit"
	privacytransfer "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/transfer"
	privacywithdraw "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/withdraw"
)

const (
	TransferProofRequestVersion       = "v2"
	TransferProofResponseVersion      = "v2"
	WithdrawProofRequestVersion       = "v2"
	WithdrawProofResponseVersion      = "v2"
	BatchTransferProofRequestVersion  = "v1"
	BatchTransferProofResponseVersion = "v1"
	DepositProofRequestVersion        = "v1"
	DepositProofResponseVersion       = "v1"
)

type DepositProofRequest struct {
	Version string                                      `json:"version"`
	Payload privacydeposit.PreparedDepositProverPayload `json:"payload"`
}

type DepositProofResponse struct {
	Version string                              `json:"version"`
	Proof   privacydeposit.PreparedDepositProof `json:"proof"`
}

type TransferProofRequest struct {
	Version string                                  `json:"version"`
	Payload privacytransfer.PreparedTransferPayload `json:"payload"`
}

type TransferProofResponse struct {
	Version string                                `json:"version"`
	Proof   privacytransfer.PreparedTransferProof `json:"proof"`
}

type WithdrawProofRequest struct {
	Version string                                        `json:"version"`
	Payload privacywithdraw.PreparedWithdrawProverPayload `json:"payload"`
}

type WithdrawProofResponse struct {
	Version string                                `json:"version"`
	Proof   privacywithdraw.PreparedWithdrawProof `json:"proof"`
}

type BatchTransferProofRequest struct {
	Version string                                            `json:"version"`
	Payload privacybatchtransfer.PreparedBatchTransferPayload `json:"payload"`
}

type BatchTransferProofResponse struct {
	Version string                                          `json:"version"`
	Proof   privacybatchtransfer.PreparedBatchTransferProof `json:"proof"`
}

func NewDepositProofRequest(payload privacydeposit.PreparedDepositProverPayload) (*DepositProofRequest, error) {
	request := DepositProofRequest{Version: DepositProofRequestVersion, Payload: payload}
	if err := ValidateDepositProofRequest(request); err != nil {
		return nil, err
	}
	return &request, nil
}

func ValidateDepositProofRequest(request DepositProofRequest) error {
	if request.Version != DepositProofRequestVersion {
		return fmt.Errorf("unsupported deposit proof request version %q (expected %q)", request.Version, DepositProofRequestVersion)
	}
	return privacydeposit.ValidatePreparedDepositProverPayload(request.Payload)
}

func BuildDepositProofResponse(
	request DepositProofRequest,
	artifacts privacydeposit.DepositArtifactProvider,
	runner privacydeposit.DepositProofRunner,
) (*DepositProofResponse, error) {
	if err := ValidateDepositProofRequest(request); err != nil {
		return nil, err
	}
	proof, err := privacydeposit.BuildPreparedDepositProof(request.Payload, artifacts, runner)
	if err != nil {
		return nil, err
	}
	return &DepositProofResponse{Version: DepositProofResponseVersion, Proof: *proof}, nil
}

func ValidateDepositProofResponse(request DepositProofRequest, response DepositProofResponse) error {
	if response.Version != DepositProofResponseVersion {
		return fmt.Errorf("unsupported deposit proof response version %q (expected %q)", response.Version, DepositProofResponseVersion)
	}
	if err := ValidateDepositProofRequest(request); err != nil {
		return err
	}
	return privacydeposit.ValidatePreparedDepositProof(request.Payload, response.Proof)
}

func DecodeDepositProofRequestJSON(payloadBytes []byte) (*DepositProofRequest, error) {
	var request DepositProofRequest
	if err := strictjson.Decode(payloadBytes, &request); err != nil {
		return nil, fmt.Errorf("invalid deposit proof request JSON: %w", err)
	}
	return &request, nil
}

func DecodeDepositProofResponseJSON(payloadBytes []byte) (*DepositProofResponse, error) {
	var response DepositProofResponse
	if err := strictjson.Decode(payloadBytes, &response); err != nil {
		return nil, fmt.Errorf("invalid deposit proof response JSON: %w", err)
	}
	return &response, nil
}

func NewBatchTransferProofRequest(payload privacybatchtransfer.PreparedBatchTransferPayload) (*BatchTransferProofRequest, error) {
	return NewBatchTransferProofRequestAt(payload, time.Now())
}

func NewBatchTransferProofRequestAt(payload privacybatchtransfer.PreparedBatchTransferPayload, now time.Time) (*BatchTransferProofRequest, error) {
	request := BatchTransferProofRequest{Version: BatchTransferProofRequestVersion, Payload: payload}
	if err := ValidateBatchTransferProofRequestAt(request, now); err != nil {
		return nil, err
	}
	return &request, nil
}

func ValidateBatchTransferProofRequest(request BatchTransferProofRequest) error {
	return ValidateBatchTransferProofRequestAt(request, time.Now())
}

func ValidateBatchTransferProofRequestAt(request BatchTransferProofRequest, now time.Time) error {
	if request.Version != BatchTransferProofRequestVersion {
		return fmt.Errorf("unsupported batch transfer proof request version %q (expected %q)", request.Version, BatchTransferProofRequestVersion)
	}
	return privacybatchtransfer.ValidatePreparedBatchTransferPayloadMetadataAt(&request.Payload, now)
}

func BuildBatchTransferProofResponse(
	request BatchTransferProofRequest,
	artifacts privacybatchtransfer.BatchJoinSplitArtifactProvider,
	runner privacybatchtransfer.BatchJoinSplitProofRunner,
) (*BatchTransferProofResponse, error) {
	return BuildBatchTransferProofResponseAt(request, artifacts, runner, time.Now())
}

func BuildBatchTransferProofResponseAt(
	request BatchTransferProofRequest,
	artifacts privacybatchtransfer.BatchJoinSplitArtifactProvider,
	runner privacybatchtransfer.BatchJoinSplitProofRunner,
	now time.Time,
) (*BatchTransferProofResponse, error) {
	if err := ValidateBatchTransferProofRequestAt(request, now); err != nil {
		return nil, err
	}
	proof, err := privacybatchtransfer.BuildPreparedBatchTransferProofAt(&request.Payload, artifacts, runner, now)
	if err != nil {
		return nil, err
	}
	return &BatchTransferProofResponse{Version: BatchTransferProofResponseVersion, Proof: *proof}, nil
}

func ValidateBatchTransferProofResponse(request BatchTransferProofRequest, response BatchTransferProofResponse) error {
	return ValidateBatchTransferProofResponseAt(request, response, time.Now())
}

func ValidateBatchTransferProofResponseAt(request BatchTransferProofRequest, response BatchTransferProofResponse, now time.Time) error {
	if response.Version != BatchTransferProofResponseVersion {
		return fmt.Errorf("unsupported batch transfer proof response version %q (expected %q)", response.Version, BatchTransferProofResponseVersion)
	}
	if response.Proof.Version != privacybatchtransfer.PreparedBatchTransferProofVersion {
		return fmt.Errorf("unsupported prepared batch transfer proof version %q", response.Proof.Version)
	}
	if response.Proof.RequestPayloadHash != request.Payload.PayloadHash {
		return fmt.Errorf("batch transfer proof response payload hash mismatch")
	}
	if err := ValidateBatchTransferProofRequestAt(request, now); err != nil {
		return err
	}
	return privacybatchtransfer.ValidatePreparedBatchTransferProofAt(&request.Payload, &response.Proof, now)
}

func DecodeBatchTransferProofRequestJSON(payloadBytes []byte) (*BatchTransferProofRequest, error) {
	var request BatchTransferProofRequest
	if err := strictjson.Decode(payloadBytes, &request); err != nil {
		return nil, fmt.Errorf("invalid batch transfer proof request JSON: %w", err)
	}
	return &request, nil
}

func DecodeBatchTransferProofResponseJSON(payloadBytes []byte) (*BatchTransferProofResponse, error) {
	var response BatchTransferProofResponse
	if err := strictjson.Decode(payloadBytes, &response); err != nil {
		return nil, fmt.Errorf("invalid batch transfer proof response JSON: %w", err)
	}
	return &response, nil
}

func ReadBatchTransferProofRequestFile(path string) (*BatchTransferProofRequest, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.RequestBytes)
	if err != nil {
		return nil, err
	}
	return DecodeBatchTransferProofRequestJSON(payloadBytes)
}

func ReadBatchTransferProofResponseFile(path string) (*BatchTransferProofResponse, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.ResponseBytes)
	if err != nil {
		return nil, err
	}
	return DecodeBatchTransferProofResponseJSON(payloadBytes)
}

func (r BatchTransferProofRequest) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func (r BatchTransferProofRequest) WriteJSONFile(path string) error {
	payloadBytes, err := r.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return writePrivateFile(path, payloadBytes)
}

func (r BatchTransferProofResponse) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func (r BatchTransferProofResponse) WriteJSONFile(path string) error {
	payloadBytes, err := r.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return writePrivateFile(path, payloadBytes)
}

func writePrivateFile(path string, payloadBytes []byte) error {
	return privatefile.Write(path, payloadBytes)
}

func NewTransferProofRequest(payload privacytransfer.PreparedTransferPayload) (*TransferProofRequest, error) {
	return NewTransferProofRequestAt(payload, time.Now())
}

func NewTransferProofRequestAt(payload privacytransfer.PreparedTransferPayload, now time.Time) (*TransferProofRequest, error) {
	if err := ValidateTransferProofRequestAt(TransferProofRequest{
		Version: TransferProofRequestVersion,
		Payload: payload,
	}, now); err != nil {
		return nil, err
	}
	return &TransferProofRequest{
		Version: TransferProofRequestVersion,
		Payload: payload,
	}, nil
}

func ValidateTransferProofRequest(request TransferProofRequest) error {
	return ValidateTransferProofRequestAt(request, time.Now())
}

func ValidateTransferProofRequestAt(request TransferProofRequest, now time.Time) error {
	if request.Version != TransferProofRequestVersion {
		return fmt.Errorf("unsupported transfer proof request version %q (expected %q)", request.Version, TransferProofRequestVersion)
	}
	if err := privacytransfer.ValidatePreparedTransferPayloadMetadataAt(request.Payload, now); err != nil {
		return err
	}
	return nil
}

func BuildTransferProofResponse(
	request TransferProofRequest,
	artifacts privacytransfer.JoinSplitArtifactProvider,
	runner privacytransfer.JoinSplitProofRunner,
) (*TransferProofResponse, error) {
	return BuildTransferProofResponseAt(request, artifacts, runner, time.Now())
}

func BuildTransferProofResponseAt(
	request TransferProofRequest,
	artifacts privacytransfer.JoinSplitArtifactProvider,
	runner privacytransfer.JoinSplitProofRunner,
	now time.Time,
) (*TransferProofResponse, error) {
	if err := ValidateTransferProofRequestAt(request, now); err != nil {
		return nil, err
	}
	proof, err := privacytransfer.BuildPreparedTransferProofAt(request.Payload, artifacts, runner, now)
	if err != nil {
		return nil, err
	}
	return &TransferProofResponse{
		Version: TransferProofResponseVersion,
		Proof:   *proof,
	}, nil
}

func ValidateTransferProofResponse(request TransferProofRequest, response TransferProofResponse) error {
	return ValidateTransferProofResponseAt(request, response, time.Now())
}

func ValidateTransferProofResponseAt(request TransferProofRequest, response TransferProofResponse, now time.Time) error {
	if response.Version != TransferProofResponseVersion {
		return fmt.Errorf("unsupported transfer proof response version %q (expected %q)", response.Version, TransferProofResponseVersion)
	}
	if err := ValidateTransferProofRequestAt(request, now); err != nil {
		return err
	}
	return privacytransfer.ValidatePreparedTransferProofAt(request.Payload, response.Proof, now)
}

func DecodeTransferProofRequestJSON(payloadBytes []byte) (*TransferProofRequest, error) {
	var request TransferProofRequest
	if err := strictjson.Decode(payloadBytes, &request); err != nil {
		return nil, fmt.Errorf("invalid transfer proof request JSON: %w", err)
	}
	return &request, nil
}

func ReadTransferProofRequestFile(path string) (*TransferProofRequest, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.RequestBytes)
	if err != nil {
		return nil, err
	}
	return DecodeTransferProofRequestJSON(payloadBytes)
}

func (r TransferProofRequest) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func (r TransferProofRequest) WriteJSONFile(path string) error {
	payloadBytes, err := r.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return writePrivateFile(path, payloadBytes)
}

func DecodeTransferProofResponseJSON(payloadBytes []byte) (*TransferProofResponse, error) {
	var response TransferProofResponse
	if err := strictjson.Decode(payloadBytes, &response); err != nil {
		return nil, fmt.Errorf("invalid transfer proof response JSON: %w", err)
	}
	return &response, nil
}

func ReadTransferProofResponseFile(path string) (*TransferProofResponse, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.ResponseBytes)
	if err != nil {
		return nil, err
	}
	return DecodeTransferProofResponseJSON(payloadBytes)
}

func (r TransferProofResponse) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func (r TransferProofResponse) WriteJSONFile(path string) error {
	payloadBytes, err := r.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return writePrivateFile(path, payloadBytes)
}

func NewWithdrawProofRequest(payload privacywithdraw.PreparedWithdrawProverPayload, now time.Time) (*WithdrawProofRequest, error) {
	if err := ValidateWithdrawProofRequest(WithdrawProofRequest{
		Version: WithdrawProofRequestVersion,
		Payload: payload,
	}, now); err != nil {
		return nil, err
	}
	return &WithdrawProofRequest{
		Version: WithdrawProofRequestVersion,
		Payload: payload,
	}, nil
}

func ValidateWithdrawProofRequest(request WithdrawProofRequest, now time.Time) error {
	if request.Version != WithdrawProofRequestVersion {
		return fmt.Errorf("unsupported withdraw proof request version %q (expected %q)", request.Version, WithdrawProofRequestVersion)
	}
	return privacywithdraw.ValidatePreparedWithdrawProverPayloadMetadata(request.Payload, now)
}

func BuildWithdrawProofResponse(
	request WithdrawProofRequest,
	artifacts privacywithdraw.SpendArtifactProvider,
	runner privacywithdraw.SpendProofRunner,
	now time.Time,
) (*WithdrawProofResponse, error) {
	if err := ValidateWithdrawProofRequest(request, now); err != nil {
		return nil, err
	}
	proof, err := privacywithdraw.BuildPreparedWithdrawProof(request.Payload, artifacts, runner)
	if err != nil {
		return nil, err
	}
	return &WithdrawProofResponse{
		Version: WithdrawProofResponseVersion,
		Proof:   *proof,
	}, nil
}

func ValidateWithdrawProofResponse(request WithdrawProofRequest, response WithdrawProofResponse, now time.Time) error {
	if response.Version != WithdrawProofResponseVersion {
		return fmt.Errorf("unsupported withdraw proof response version %q (expected %q)", response.Version, WithdrawProofResponseVersion)
	}
	if err := ValidateWithdrawProofRequest(request, now); err != nil {
		return err
	}
	return privacywithdraw.ValidatePreparedWithdrawProof(request.Payload, response.Proof, now)
}

func DecodeWithdrawProofRequestJSON(payloadBytes []byte) (*WithdrawProofRequest, error) {
	var request WithdrawProofRequest
	if err := strictjson.Decode(payloadBytes, &request); err != nil {
		return nil, fmt.Errorf("invalid withdraw proof request JSON: %w", err)
	}
	return &request, nil
}

func ReadWithdrawProofRequestFile(path string) (*WithdrawProofRequest, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.RequestBytes)
	if err != nil {
		return nil, err
	}
	return DecodeWithdrawProofRequestJSON(payloadBytes)
}

func (r WithdrawProofRequest) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func (r WithdrawProofRequest) WriteJSONFile(path string) error {
	payloadBytes, err := r.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return writePrivateFile(path, payloadBytes)
}

func DecodeWithdrawProofResponseJSON(payloadBytes []byte) (*WithdrawProofResponse, error) {
	var response WithdrawProofResponse
	if err := strictjson.Decode(payloadBytes, &response); err != nil {
		return nil, fmt.Errorf("invalid withdraw proof response JSON: %w", err)
	}
	return &response, nil
}

func ReadWithdrawProofResponseFile(path string) (*WithdrawProofResponse, error) {
	payloadBytes, err := inputlimit.ReadFile(path, inputlimit.ResponseBytes)
	if err != nil {
		return nil, err
	}
	return DecodeWithdrawProofResponseJSON(payloadBytes)
}

func (r WithdrawProofResponse) MarshalIndentedJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

func (r WithdrawProofResponse) WriteJSONFile(path string) error {
	payloadBytes, err := r.MarshalIndentedJSON()
	if err != nil {
		return err
	}
	return writePrivateFile(path, payloadBytes)
}
