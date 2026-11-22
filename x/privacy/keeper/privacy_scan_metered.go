package keeper

import (
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

// PrivacyScanInputField identifies a field of QueryPrivacyScanRequest.
type PrivacyScanInputField string

const (
	PrivacyScanFieldAfter           PrivacyScanInputField = "after"
	PrivacyScanFieldOutputLimit     PrivacyScanInputField = "output_limit"
	PrivacyScanFieldEventLimit      PrivacyScanInputField = "event_limit"
	PrivacyScanFieldMaxEncodedBytes PrivacyScanInputField = "max_encoded_bytes"
)

// PrivacyScanInputError identifies an invalid page argument and its supplied value.
type PrivacyScanInputError struct {
	Field PrivacyScanInputField
	Value string
	cause error
}

func (e *PrivacyScanInputError) Error() string { return e.cause.Error() }
func (e *PrivacyScanInputError) Unwrap() error { return e.cause }

// The zero value performs full validation with the existing keeper gas behavior.
type privacyScanValidation struct {
	meter      storetypes.GasMeter
	skipCrypto bool
}

const (
	privacyScanPointGas     uint64 = 200_000
	privacyScanMiMCFieldGas uint64 = 5_000
	// ParseAuditKey checks Point64 twice and hashes its domain, suite and point.
	privacyScanAuditKeyGas       = 2*privacyScanPointGas + 60 + 12*uint64((len(auditfield.AuditKeyDomain)+2+auditfield.PointSize+31)/32)
	privacyScanTransferDomainGas = 60 + 12*uint64((len(types.TransferUserDisclosureV2FieldDomain)+31)/32)
	privacyScanBatchDomainGas    = 60 + 12*uint64((len(types.FieldDomainV1ByteDomain)+4+len(types.BatchUserDisclosureV2DomainLabel)+31)/32)
)

func scanDisclosurePointsGas(policy uint32) uint64 {
	var gas uint64
	if policy&types.TransferPrivacyPolicyDiscloseFrom != 0 {
		gas += 2 * privacyScanPointGas
	}
	if policy&types.TransferPrivacyPolicyDiscloseTo != 0 {
		gas += 2 * privacyScanPointGas
	}
	return gas
}
