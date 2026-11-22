package types

import (
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComputeTransferDisclosureDigestBytes(t *testing.T) {
	commitment := validFieldBytes()
	amount := big.NewInt(10)
	assetID := big.NewInt(7)

	digest, err := ComputeTransferDisclosureDigestBytes(
		TransferPrivacyPolicyDiscloseAmountToFrom,
		TransferDisclosureRecipientOutputIndex,
		commitment,
		amount,
		assetID,
		big.NewInt(17),
		big.NewInt(19),
		big.NewInt(23),
		big.NewInt(29),
		big.NewInt(11),
		big.NewInt(13),
		big.NewInt(31),
		big.NewInt(37),
		big.NewInt(41),
	)
	require.NoError(t, err)
	require.Len(t, digest, expectedFieldElementBytes)
	require.NoError(t, validateFieldElementBytesStrict("digest", digest))
}

func TestComputeTransferDisclosureDigestBytesZerosHiddenFields(t *testing.T) {
	commitment := validFieldBytes()

	digestAllPrivate, err := ComputeTransferDisclosureDigestHex(
		TransferPrivacyPolicyAllPrivate,
		TransferDisclosureRecipientOutputIndex,
		commitment,
		big.NewInt(10),
		big.NewInt(7),
		big.NewInt(17),
		big.NewInt(19),
		big.NewInt(23),
		big.NewInt(29),
		big.NewInt(11),
		big.NewInt(13),
		big.NewInt(31),
		big.NewInt(37),
		nil,
	)
	require.NoError(t, err)

	digestWithDifferentSecrets, err := ComputeTransferDisclosureDigestHex(
		TransferPrivacyPolicyAllPrivate,
		TransferDisclosureRecipientOutputIndex,
		commitment,
		big.NewInt(999),
		big.NewInt(777),
		big.NewInt(123),
		big.NewInt(456),
		big.NewInt(789),
		big.NewInt(321),
		big.NewInt(654),
		big.NewInt(987),
		big.NewInt(111),
		big.NewInt(222),
		nil,
	)
	require.NoError(t, err)

	require.Equal(t, digestAllPrivate, digestWithDifferentSecrets)
	_, err = hex.DecodeString(digestAllPrivate)
	require.NoError(t, err)
}

func TestComputeTransferDisclosureDigestBytesRequiresPolicyInputs(t *testing.T) {
	commitment := validFieldBytes()

	_, err := ComputeTransferDisclosureDigestBytes(
		TransferPrivacyPolicyDiscloseAmount,
		TransferDisclosureRecipientOutputIndex,
		commitment,
		nil,
		big.NewInt(7),
		nil, nil, nil, nil,
		nil, nil, nil, nil,
		big.NewInt(41),
	)
	require.Error(t, err)

	_, err = ComputeTransferDisclosureDigestBytes(
		TransferPrivacyPolicyDiscloseTo,
		TransferDisclosureRecipientOutputIndex,
		commitment,
		nil,
		nil,
		nil, nil, nil, nil,
		nil, nil, nil, nil,
		big.NewInt(41),
	)
	require.Error(t, err)
}

func TestComputeAuditTransferDisclosureDigestBytes(t *testing.T) {
	commitment := validFieldBytes()

	digest, err := ComputeAuditTransferDisclosureDigestBytes(
		TransferDisclosureRecipientOutputIndex,
		commitment,
		big.NewInt(10),
		big.NewInt(7),
		big.NewInt(17),
		big.NewInt(19),
		big.NewInt(23),
		big.NewInt(29),
		big.NewInt(11),
		big.NewInt(13),
		big.NewInt(31),
		big.NewInt(37),
		big.NewInt(43),
	)
	require.NoError(t, err)
	require.Len(t, digest, expectedFieldElementBytes)
	require.NoError(t, validateFieldElementBytesStrict("audit digest", digest))
}

func TestComputeSelfViewTransferDisclosureDigestBytesSharesFullDigest(t *testing.T) {
	commitment := validFieldBytes()

	auditDigest, err := ComputeAuditTransferDisclosureDigestBytes(
		TransferDisclosureRecipientOutputIndex,
		commitment,
		big.NewInt(10),
		big.NewInt(7),
		big.NewInt(17),
		big.NewInt(19),
		big.NewInt(23),
		big.NewInt(29),
		big.NewInt(11),
		big.NewInt(13),
		big.NewInt(31),
		big.NewInt(37),
		big.NewInt(43),
	)
	require.NoError(t, err)

	selfViewDigest, err := ComputeSelfViewTransferDisclosureDigestBytes(
		TransferDisclosureRecipientOutputIndex,
		commitment,
		big.NewInt(10),
		big.NewInt(7),
		big.NewInt(17),
		big.NewInt(19),
		big.NewInt(23),
		big.NewInt(29),
		big.NewInt(11),
		big.NewInt(13),
		big.NewInt(31),
		big.NewInt(37),
		big.NewInt(43),
	)
	require.NoError(t, err)
	require.Len(t, selfViewDigest, expectedFieldElementBytes)
	require.NoError(t, validateFieldElementBytesStrict("self-view digest", selfViewDigest))
	require.Equal(t, auditDigest, selfViewDigest)
}

func TestComputeAuditTransferDisclosureDigestBytesRequiresFullAddresses(t *testing.T) {
	commitment := validFieldBytes()

	_, err := ComputeAuditTransferDisclosureDigestBytes(
		TransferDisclosureRecipientOutputIndex,
		commitment,
		big.NewInt(10),
		big.NewInt(7),
		nil,
		nil,
		nil,
		nil,
		big.NewInt(11),
		big.NewInt(13),
		big.NewInt(31),
		big.NewInt(37),
		big.NewInt(43),
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "sender shielded address")
}

func TestDisclosureDigestBlindingPreventsDictionaryMatch(t *testing.T) {
	commitment := validFieldBytes()
	args := func(blinding *big.Int) ([]byte, error) {
		return ComputeTransferDisclosureDigestBytes(
			TransferPrivacyPolicyDiscloseAmount,
			TransferDisclosureRecipientOutputIndex,
			commitment,
			big.NewInt(10),
			big.NewInt(7),
			nil, nil, nil, nil, nil, nil, nil, nil,
			blinding,
		)
	}

	first, err := args(big.NewInt(101))
	require.NoError(t, err)
	second, err := args(big.NewInt(102))
	require.NoError(t, err)
	require.NotEqual(t, first, second)

	_, err = args(nil)
	require.ErrorContains(t, err, "blinding")
	_, err = args(big.NewInt(0))
	require.ErrorContains(t, err, "non-zero")
}

func TestTransferDisclosureDigestsRequireUint128Amounts(t *testing.T) {
	max := MaxShieldedAmount()
	tooLarge := new(big.Int).Add(max, big.NewInt(1))
	commitment := validFieldBytes()
	asset, blinding := big.NewInt(7), big.NewInt(41)
	key := big.NewInt(17)

	for _, amount := range []*big.Int{big.NewInt(0), max, tooLarge, big.NewInt(-1)} {
		_, userErr := ComputeTransferDisclosureDigestBytes(TransferPrivacyPolicyDiscloseAmount,
			TransferDisclosureRecipientOutputIndex, commitment, amount, asset,
			nil, nil, nil, nil, nil, nil, nil, nil, blinding)
		_, fullErr := ComputeFullTransferDisclosureDigestBytes(TransferDisclosureRecipientOutputIndex,
			commitment, amount, asset, key, key, key, key, key, key, key, key, blinding)
		if amount.Sign() < 0 || amount.Cmp(max) > 0 {
			require.ErrorContains(t, userErr, "amount")
			require.ErrorContains(t, fullErr, "amount")
		} else {
			require.NoError(t, userErr)
			require.NoError(t, fullErr)
		}
	}
}
