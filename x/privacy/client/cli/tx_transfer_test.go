package cli

import (
	"math/big"
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"

	"github.com/spf13/cobra"

	"github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	"github.com/stretchr/testify/require"

	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestResolveTransferRecipientRejectsTransparentAddress(t *testing.T) {
	_, _, err := resolveTransferRecipient(testBech32Address())
	require.Error(t, err)
	require.Contains(t, err.Error(), "shielded address")
}

func TestResolveTransferRecipientDecodesShieldedBundle(t *testing.T) {
	curve := twistededwards.GetEdwardsCurve()

	var spendPubKey twistededwards.PointAffine
	var viewPubKey twistededwards.PointAffine
	spendPubKey.ScalarMultiplication(&curve.Base, big.NewInt(3))
	viewPubKey.ScalarMultiplication(&curve.Base, big.NewInt(7))

	addr, err := privacytypes.EncodeShieldedAddressWithView(&spendPubKey, &viewPubKey)
	require.NoError(t, err)

	resolvedSpend, resolvedView, err := resolveTransferRecipient(addr)
	require.NoError(t, err)
	require.Equal(t, spendPubKey.Bytes(), resolvedSpend.Bytes())
	require.Equal(t, viewPubKey.Bytes(), resolvedView.Bytes())
}

func TestSelectInputsFiltersDifferentDenomZeroNote(t *testing.T) {
	notes := []FoundNote{
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(10), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(0), AssetID: privacytypes.ComputeAssetIDV1("uatom")}), IsSpent: false},
	}

	_, total, isFinal, needZero := selectInputs(notes, "uclair", big.NewInt(10))
	require.Equal(t, int64(0), total.Int64())
	require.False(t, isFinal)
	require.True(t, needZero)
}

func TestSelectInputsUsesSameDenomPairOnly(t *testing.T) {
	notes := []FoundNote{
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(7), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(5), AssetID: privacytypes.ComputeAssetIDV1("uatom")}), IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(4), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), IsSpent: false},
	}

	inputs, total, isFinal, needZero := selectInputs(notes, "uclair", big.NewInt(10))
	require.False(t, needZero)
	require.True(t, isFinal)
	require.Equal(t, int64(11), total.Int64())
	require.Equal(t, 0, testSecretFieldBig(inputs[0].Note.AssetID).Cmp(privacytypes.ComputeAssetIDV1("uclair")))
	require.Equal(t, 0, testSecretFieldBig(inputs[1].Note.AssetID).Cmp(privacytypes.ComputeAssetIDV1("uclair")))
}

func TestSelectInputsFallsBackToPositivePairWhenSingleNoteNeedsZero(t *testing.T) {
	notes := []FoundNote{
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(11), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(10), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), IsSpent: false},
	}

	inputs, total, isFinal, needZero := selectInputs(notes, "uclair", big.NewInt(8))
	require.False(t, needZero)
	require.True(t, isFinal)
	require.Equal(t, int64(21), total.Int64())
	require.Equal(t, int64(10), privacytypes.Amount128BigInt(inputs[0].Note.Amount).Int64())
	require.Equal(t, int64(11), privacytypes.Amount128BigInt(inputs[1].Note.Amount).Int64())
}

func TestSelectInputsChoosesSmallestSufficientPairDeterministically(t *testing.T) {
	notes := []FoundNote{
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(11), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), Nullifier: "c", Height: 3, IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(5), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), Nullifier: "a", Height: 1, IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(7), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), Nullifier: "b", Height: 2, IsSpent: false},
	}

	inputs, total, isFinal, needZero := selectInputs(notes, "uclair", big.NewInt(12))
	require.False(t, needZero)
	require.True(t, isFinal)
	require.Equal(t, int64(12), total.Int64())
	require.Equal(t, int64(5), privacytypes.Amount128BigInt(inputs[0].Note.Amount).Int64())
	require.Equal(t, int64(7), privacytypes.Amount128BigInt(inputs[1].Note.Amount).Int64())
}

func TestSelectInputsChoosesLargestMergePairWhenNoFinalPairExists(t *testing.T) {
	notes := []FoundNote{
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(2), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), Nullifier: "a", Height: 1, IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(3), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), Nullifier: "b", Height: 2, IsSpent: false},
		{Note: testSecretNoteFixture(privacytypes.Note{Amount: big.NewInt(9), AssetID: privacytypes.ComputeAssetIDV1("uclair")}), Nullifier: "c", Height: 3, IsSpent: false},
	}

	inputs, total, isFinal, needZero := selectInputs(notes, "uclair", big.NewInt(20))
	require.False(t, needZero)
	require.False(t, isFinal)
	require.Equal(t, int64(12), total.Int64())
	require.Equal(t, int64(3), privacytypes.Amount128BigInt(inputs[0].Note.Amount).Int64())
	require.Equal(t, int64(9), privacytypes.Amount128BigInt(inputs[1].Note.Amount).Int64())
}

func TestParseExactTransferCoin(t *testing.T) {
	for _, input := range []string{"1.9uclair", "0.9uclair"} {
		_, err := parseExactTransferCoin(input)
		require.ErrorContains(t, err, "exact multiple")
	}
	for input, want := range map[string]string{"2uclair": "2uclair", "2.000uclair": "2uclair", "0.00uclair": "0uclair"} {
		coin, err := parseExactTransferCoin(input)
		require.NoError(t, err)
		require.Equal(t, want, coin.String())
	}
	source := sdkmath.LegacyMustNewDecFromStr("0.001")
	target := sdkmath.LegacyMustNewDecFromStr("0.000001")
	coin, err := exactTransferCoin(sdkmath.LegacyMustNewDecFromStr("1.002"), "uclair", source, target)
	require.NoError(t, err)
	require.Equal(t, "1002uclair", coin.String())
	_, err = exactTransferCoin(sdkmath.LegacyMustNewDecFromStr("0.000000000000000001"), "uclair", source, target)
	require.ErrorContains(t, err, "exact multiple")
}

func TestShieldedCommandExpiryFlags(t *testing.T) {
	now := time.Unix(1_800_000_000, 987654321)
	for _, tc := range []struct {
		name string
		cmd  func() *cobra.Command
		args []string
		want int64
		err  string
	}{
		{name: "transfer defaults", cmd: CmdTransfer, want: 1800},
		{name: "transfer audit", cmd: CmdTransfer, args: []string{"--audit-expiry=41s"}, want: 41},
		{name: "transfer legacy", cmd: CmdTransfer, args: []string{"--expires-in=51"}, want: 51},
		{name: "transfer matching flags", cmd: CmdTransfer, args: []string{"--audit-expiry=41s", "--expires-in=41"}, want: 41},
		{name: "transfer conflicting flags", cmd: CmdTransfer, args: []string{"--audit-expiry=41s", "--expires-in=51"}, err: "different validity windows"},
		{name: "transfer overflow", cmd: CmdTransfer, args: []string{"--expires-in=9223372036854775807"}, err: "supported duration"},
		{name: "prepare batch transfer defaults", cmd: CmdPrepareBatchTransfer, want: 1800},
		{name: "prepare batch transfer explicit seconds", cmd: CmdPrepareBatchTransfer, args: []string{"--expires-in=59"}, want: 59},
		{name: "withdraw defaults", cmd: CmdWithdraw, want: 1800},
		{name: "withdraw audit", cmd: CmdWithdraw, args: []string{"--audit-expiry=43s"}, want: 43},
		{name: "prepare withdraw audit", cmd: CmdPrepareWithdraw, args: []string{"--audit-expiry=47s"}, want: 47},
		{name: "prepare withdraw legacy", cmd: CmdPrepareWithdraw, args: []string{"--expires-in=53"}, want: 53},
		{name: "expiry within current second", cmd: CmdWithdraw, args: []string{"--audit-expiry=1ms"}, err: "Unix-second precision"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := tc.cmd()
			require.NoError(t, cmd.ParseFlags(tc.args))
			expiry, err := resolveAuditV2Expiry(cmd, now)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, now.Unix()+tc.want, expiry.Unix())
		})
	}
}
