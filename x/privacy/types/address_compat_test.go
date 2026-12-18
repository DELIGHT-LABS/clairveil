package types

import (
	"testing"

	"github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	sdkbech32 "github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/stretchr/testify/require"

	clairveiltypes "github.com/DELIGHT-LABS/clairveil/types"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/address"
)

func TestPortableAddressMatchesCosmosSDK(t *testing.T) {
	require.Equal(t, "clairs", clairveiltypes.ShieldedBech32Prefix)
	require.Equal(t, clairveiltypes.ShieldedBech32Prefix, ShieldedBech32Prefix)
	require.Equal(t, ShieldedBech32Prefix, address.ShieldedBech32Prefix)

	spend := twistededwards.GetEdwardsCurve().Base
	var view twistededwards.PointAffine
	view.Double(&spend)
	spendBytes, viewBytes := spend.Bytes(), view.Bytes()
	want, err := sdkbech32.ConvertAndEncode(ShieldedBech32Prefix, append(spendBytes[:], viewBytes[:]...))
	require.NoError(t, err)
	got, err := address.EncodeShieldedAddressWithView(&spend, &view)
	require.NoError(t, err)
	require.Equal(t, want, got)
	var bundle *ShieldedAddressBundle
	bundle, err = address.DecodeShieldedAddressBundle(want)
	require.NoError(t, err)
	require.Equal(t, spendBytes, bundle.SpendPubKey.Bytes())
	require.Equal(t, viewBytes, bundle.ViewPubKey.Bytes())

	const hrp = clairveiltypes.Bech32PrefixAccAddr
	account, err := sdkbech32.ConvertAndEncode(hrp, spendBytes[:20])
	require.NoError(t, err)
	decoded, err := address.DecodeAccount(account, hrp)
	require.NoError(t, err)
	require.Equal(t, spendBytes[:20], decoded)
}
