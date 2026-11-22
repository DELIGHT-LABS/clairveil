package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	"cosmossdk.io/math"
	privacymodule "github.com/DELIGHT-LABS/clairveil/x/privacy"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	privacydeposit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/deposit"
	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacywithdraw "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/withdraw"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacykeeper "github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	abci "github.com/cometbft/cometbft/abci/types"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	tmtypes "github.com/cometbft/cometbft/types"
	edwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"
)

// This is the complete application path with real SDK transactions and proofs.
// Reuse an externally built development bundle; never run setup in this test.
func TestAuditAppExportRestoreRealProofIntegration(t *testing.T) {
	dir := os.Getenv("CLAIRVEIL_P3_ARTIFACT_DIR")
	if dir == "" {
		t.Skip("set CLAIRVEIL_P3_ARTIFACT_DIR to a current development bundle")
	}
	registry, err := privacyzk.NewArtifactRegistry(privacyzk.ArtifactRegistryConfig{ArtifactDir: dir, CircuitSetID: privacyzk.AuditFieldCircuitSetID, RuntimeEnvironment: privacyzk.ZKRuntimeEnvironmentDevelopment})
	require.NoError(t, err)
	identity, err := registry.LocalCircuitSetIdentity()
	require.NoError(t, err)
	manifest, err := os.ReadFile(filepath.Join(dir, privacyzk.ArtifactManifestFile))
	require.NoError(t, err)
	const chainID = "audit-app-restore-1"
	nonce := [32]byte{0x49}
	network, err := auditfield.NetworkDigest(chainID, nonce)
	require.NoError(t, err)
	initial := auditAppTestKey(t, network, 23, 1, 0)
	config := privacykeeper.AuditRuntimeConfig{ArtifactDir: dir, ExpectedIdentity: identity, ExpectedInitialAuditKey: initial, NetworkNonce: nonce, InitialHeight: 1, Authority: authtypes.NewModuleAddress("gov").String()}
	newApp := func(db dbm.DB, scheduleKey bool) *ClairveilApp {
		a := NewAuditFieldApp(log.NewNopLogger(), db, nil, testAppOptions{}, config, baseapp.SetChainID(chainID))
		if scheduleKey {
			next := auditAppTestKey(t, network, 31, 2, 3)
			// Run the trusted governance handler during block execution, before
			// FinalizeBlock flushes its cache for the AppHash. Voting is outside
			// this lifecycle test; the normal app EndBlocker still runs.
			a.SetEndBlocker(func(ctx sdk.Context) (sdk.EndBlock, error) {
				if ctx.BlockHeight() == 2 {
					_, err := privacykeeper.NewAuditMsgServerImpl(a.PrivacyKeeper).ScheduleAuditKeyEpoch(ctx, &privacyv2.MsgScheduleAuditKeyEpoch{Authority: config.Authority, Epoch: 2, Suite: uint32(auditfield.AuditSuite), PublicKey: next.PublicKey, PossessionProof: next.PoP, ActivationHeight: 3})
					if err != nil {
						return sdk.EndBlock{}, err
					}
				}
				return a.EndBlocker(ctx)
			})
		}
		require.NoError(t, a.LoadLatestVersion())
		return a
	}
	db := dbm.NewMemDB()
	a := newApp(db, true)
	require.NoError(t, a.ValidateLoadedAuditState())
	actorKey := secp256k1.GenPrivKey()
	actor := sdk.AccAddress(actorKey.PubKey().Address())
	validatorKey := ed25519.GenPrivKey()
	validatorAddr := sdk.ValAddress(actor)
	validator, err := stakingtypes.NewValidator(validatorAddr.String(), validatorKey.PubKey(), stakingtypes.NewDescription("restore-test", "", "", "", ""))
	require.NoError(t, err)
	validator.Status = stakingtypes.Bonded
	validator.Tokens = sdk.DefaultPowerReduction
	validator.DelegatorShares = math.LegacyNewDecFromInt(validator.Tokens)
	validator.Commission = stakingtypes.NewCommission(math.LegacyZeroDec(), math.LegacyZeroDec(), math.LegacyZeroDec())
	genesis := GenesisState{}
	for name, mod := range a.BasicModuleManager {
		if name != privacytypes.ModuleName {
			if basic, ok := mod.(module.HasGenesisBasics); ok {
				genesis[name] = basic.DefaultGenesis(a.appCodec)
			}
		}
	}
	a.applyClairveilGenesisDefaults(genesis)
	staking := stakingtypes.DefaultGenesisState()
	staking.Params.BondDenom = "uclair"
	staking.Validators = []stakingtypes.Validator{validator}
	staking.Delegations = []stakingtypes.Delegation{{DelegatorAddress: actor.String(), ValidatorAddress: validatorAddr.String(), Shares: validator.DelegatorShares}}
	genesis[stakingtypes.ModuleName] = a.appCodec.MustMarshalJSON(staking)
	genesis[authtypes.ModuleName] = a.appCodec.MustMarshalJSON(authtypes.NewGenesisState(authtypes.DefaultParams(), authtypes.GenesisAccounts{authtypes.NewBaseAccountWithAddress(actor)}))
	bank := banktypes.DefaultGenesisState()
	bank.Balances = []banktypes.Balance{{Address: actor.String(), Coins: sdk.NewCoins(sdk.NewInt64Coin("uclair", 100))}, {Address: authtypes.NewModuleAddress(stakingtypes.BondedPoolName).String(), Coins: sdk.NewCoins(sdk.NewCoin("uclair", validator.Tokens))}}
	bank.Balances = append(bank.Balances, banktypes.Balance{
		Address: authtypes.NewModuleAddress(privacytypes.ModuleName).String(),
		Coins:   sdk.NewCoins(sdk.NewInt64Coin("uclair", 1), sdk.NewInt64Coin("uother", 10)),
	})
	genesis[banktypes.ModuleName] = a.appCodec.MustMarshalJSON(bank)
	fresh := privacytypes.GenesisStateV4{FormatVersion: 4, Mode: "FRESH", NetworkNonce: nonce[:], InitialHeight: 1, InitialAuditKey: initial, CircuitSetIdentity: identity, AssetRegistry: privacytypes.DefaultGenesis(identity).AssetRegistry, TreeCapacity: 1 << 32}
	fresh.AssetRegistry = append(fresh.AssetRegistry, &privacytypes.AssetRegistryEntryV1{
		CanonicalDenom: "uother",
		AssetId:        privacytypes.ComputeAssetIDV1("uother").FillBytes(make([]byte, 32)),
	})
	genesis[privacytypes.ModuleName], err = json.Marshal(fresh)
	require.NoError(t, err)
	raw, err := json.Marshal(genesis)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	params := tmtypes.DefaultConsensusParams().ToProto()
	req := &abci.RequestInitChain{ChainId: chainID, InitialHeight: 1, AppStateBytes: raw, Time: now, ConsensusParams: &params}

	// A valid but differently configured initial key must roll back every module.
	bad := newApp(dbm.NewMemDB(), false)
	other := fresh
	other.InitialAuditKey = auditAppTestKey(t, network, 29, 1, 0)
	genesis[privacytypes.ModuleName], err = json.Marshal(other)
	require.NoError(t, err)
	badRaw, err := json.Marshal(genesis)
	require.NoError(t, err)
	badReq := *req
	badReq.AppStateBytes = badRaw
	_, err = bad.InitChain(&badReq)
	require.ErrorContains(t, err, "initial audit key mismatch")
	badCtx := bad.GetContextForFinalizeBlock(nil)
	it := badCtx.KVStore(bad.keys[privacytypes.StoreKey]).Iterator(nil, nil)
	require.False(t, it.Valid(), "failed init must not publish privacy state")
	require.NoError(t, it.Close())
	require.Nil(t, bad.AccountKeeper.GetAccount(badCtx, actor))
	require.NoError(t, bad.Close())

	// Caller mutations after configuration must not change the runtime pin.
	config.ExpectedInitialAuditKey.KeyID[0] ^= 1
	config.ExpectedInitialAuditKey.PublicKey[0] ^= 1
	_, err = a.InitChain(req)
	config.ExpectedInitialAuditKey.KeyID[0] ^= 1
	config.ExpectedInitialAuditKey.PublicKey[0] ^= 1
	require.NoError(t, err)
	key, err := auditfield.ParseAuditKey(initial.PublicKey, initial.KeyID)
	require.NoError(t, err)
	snapshot := privacyaudit.Snapshot{Network: network, Epoch: 1, Key: key, StateHeight: 1, ArtifactHash: sha256.Sum256(manifest)}
	curve := edwards.GetEdwardsCurve()
	var spend, view edwards.PointAffine
	spend.ScalarMultiplication(&curve.Base, big.NewInt(11))
	view.ScalarMultiplication(&curve.Base, big.NewInt(13))
	sx, sy, err := privacycrypto.PublicPointFieldValues(spend)
	require.NoError(t, err)
	vx, vy, err := privacycrypto.PublicPointFieldValues(view)
	require.NoError(t, err)
	note, err := privacytypes.NewSecretNoteV1(sx, sy, vx, vy, amount.FromUint64(7), privacytypes.ComputeSecretAssetIDV1("uclair"), privacycrypto.FieldValueFromUint64(17), "")
	require.NoError(t, err)
	commitment, err := note.CommitmentV1()
	require.NoError(t, err)
	cm := commitment.Bytes()
	size, err := privacytypes.EncryptedEnvelopeV1Size(privacytypes.EnvelopeDepositNoteV1)
	require.NoError(t, err)
	cipher, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeDepositNoteV1, make([]byte, size-privacytypes.EncryptedEnvelopeV1HeaderSize))
	require.NoError(t, err)
	prepared, err := privacydeposit.PrepareAuditV2FromNormalNote(snapshot, actor.String(), "7uclair", *note, &privacyv2.OutputEffect{Commitment: cm[:], Ciphertext: cipher}, now.Add(time.Hour).Unix())
	require.NoError(t, err)
	full, err := privacydeposit.BuildAuditV2Witness(prepared, *note)
	require.NoError(t, err)
	deposit := auditAppProve(t, registry, identity, prepared, full, privacyzk.CircuitDepositAuditField)
	deliver := func(height int64, msg sdk.Msg) {
		var ctx sdk.Context
		if height == 1 {
			ctx = a.GetContextForFinalizeBlock(nil)
		} else {
			ctx = a.NewContextLegacy(true, tmproto.Header{ChainID: chainID, Height: height - 1})
		}
		account := a.AccountKeeper.GetAccount(ctx, actor)
		builder := a.txConfig.NewTxBuilder()
		require.NoError(t, builder.SetMsgs(msg))
		builder.SetGasLimit(50_000_000)
		mode := signing.SignMode_SIGN_MODE_DIRECT
		require.NoError(t, builder.SetSignatures(signing.SignatureV2{PubKey: actorKey.PubKey(), Data: &signing.SingleSignatureData{SignMode: mode}, Sequence: account.GetSequence()}))
		sig, err := clienttx.SignWithPrivKey(context.Background(), mode, authsigning.SignerData{Address: actor.String(), ChainID: chainID, AccountNumber: account.GetAccountNumber(), Sequence: account.GetSequence(), PubKey: actorKey.PubKey()}, builder, actorKey, a.txConfig, account.GetSequence())
		require.NoError(t, err)
		require.NoError(t, builder.SetSignatures(sig))
		tx, err := a.txConfig.TxEncoder()(builder.GetTx())
		require.NoError(t, err)
		response, err := a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Time: now.Add(time.Duration(height) * time.Second), Hash: bytes.Repeat([]byte{byte(height)}, 32), ProposerAddress: validatorKey.PubKey().Address(), Txs: [][]byte{tx}})
		require.NoError(t, err)
		require.Len(t, response.TxResults, 1)
		require.Zero(t, response.TxResults[0].Code, response.TxResults[0].Log)
	}
	deliver(1, deposit)
	_, err = a.Commit()
	require.NoError(t, err)
	t.Run("restore a collateralized outstanding deposit", func(t *testing.T) {
		exported, err := a.ExportAppStateAndValidators(false, nil, nil)
		require.NoError(t, err)
		req := abci.RequestInitChain{ChainId: chainID, InitialHeight: exported.Height, AppStateBytes: exported.AppState, Time: now.Add(2 * time.Second), ConsensusParams: &exported.ConsensusParams}
		t.Run("missing reserve rows", func(t *testing.T) {
			var modules GenesisState
			require.NoError(t, json.Unmarshal(exported.AppState, &modules))
			privacy, err := privacytypes.ParseFreshGenesisV4(modules[privacytypes.ModuleName])
			require.NoError(t, err)
			privacy.State.ReserveBalances = nil
			modules[privacytypes.ModuleName], err = json.Marshal(privacy)
			require.NoError(t, err)
			incomplete := req
			incomplete.AppStateBytes, err = json.Marshal(modules)
			require.NoError(t, err)
			rejected := newApp(dbm.NewMemDB(), false)
			defer rejected.Close()
			_, err = rejected.InitChain(&incomplete)
			require.ErrorContains(t, err, "reserve_balances missing")
		})
		restored := newApp(dbm.NewMemDB(), false)
		defer restored.Close()
		_, err = restored.InitChain(&req)
		require.NoError(t, err)
		reserve, err := restored.PrivacyKeeper.GetReserveSnapshot(restored.GetContextForFinalizeBlock(nil), "uclair")
		require.NoError(t, err)
		require.Equal(t, "7", reserve.Liability.String())
		require.Equal(t, "1", reserve.Surplus.String())
	})
	ctx := a.NewContextLegacy(true, tmproto.Header{ChainID: chainID, Height: 1})
	path, helper, root, err := a.PrivacyKeeper.GetPath(ctx, cm[:])
	require.NoError(t, err)
	signer := auditAppSpendSigner{}
	normal, err := privacywithdraw.PrepareSpendWithdraw(context.Background(), auditAppPath{&privacywithdraw.MerklePathResult{Root: root, Path: path, PathHelper: helper}}, signer, privacywithdraw.PrepareSpendWithdrawInput{Note: privacyscan.SecretFoundNote{Note: *note}, RecipientBytes: actor, ChainID: chainID, ExpiresAtUnix: now.Add(time.Hour).Unix()})
	require.NoError(t, err)
	prepared, err = privacywithdraw.PrepareAuditV2FromSpend(snapshot, normal, actor.String(), actor.String(), "7uclair")
	require.NoError(t, err)
	full, err = privacywithdraw.BuildAuditV2Witness(prepared, normal, signer.SignSpendIntent)
	require.NoError(t, err)
	withdraw := auditAppProve(t, registry, identity, prepared, full, privacyzk.CircuitSpendAuditField)
	deliver(2, withdraw)
	_, err = a.Commit()
	require.NoError(t, err)
	// Re-open the same committed database before invoking the real app exporter.
	// MemDB remains open while the first application is quiescent.
	reloaded := newApp(db, false)
	require.NoError(t, reloaded.ValidateLoadedAuditState())
	exported, err := reloaded.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(t, err)
	require.EqualValues(t, 3, exported.Height)
	var exportedModules GenesisState
	require.NoError(t, json.Unmarshal(exported.AppState, &exportedModules))
	exportedPrivacy, err := privacytypes.ParseFreshGenesisV4(exportedModules[privacytypes.ModuleName])
	require.NoError(t, err)
	require.Len(t, exportedPrivacy.State.Commitments, 1)
	require.Len(t, exportedPrivacy.State.Nullifiers, 1)
	require.Len(t, exportedPrivacy.State.MerkleRootSnapshots, 1)
	require.Empty(t, exportedPrivacy.State.PrivacyEvents)
	require.EqualValues(t, 2, exportedPrivacy.State.PrivacyGlobalSequence)
	require.Equal(t, "7", exportedPrivacy.State.ReserveBalances[0].TotalDeposited)
	require.Equal(t, "7", exportedPrivacy.State.ReserveBalances[0].TotalWithdrawn)
	require.Len(t, exportedPrivacy.State.ReserveBalances, 2)
	require.Equal(t, "uother", exportedPrivacy.State.ReserveBalances[1].CanonicalDenom)
	require.Equal(t, "0", exportedPrivacy.State.ReserveBalances[1].TotalDeposited)
	require.Equal(t, "0", exportedPrivacy.State.ReserveBalances[1].TotalWithdrawn)
	require.NotNil(t, exportedPrivacy.PendingAuditKey, "scheduled key must survive commit and reload")
	require.EqualValues(t, 2, exportedPrivacy.PendingAuditKey.Epoch)
	require.EqualValues(t, 3, exportedPrivacy.PendingAuditKey.ActivationHeight)

	restored := newApp(dbm.NewMemDB(), false)
	defer restored.Close()
	restoreReq := &abci.RequestInitChain{ChainId: chainID, InitialHeight: exported.Height, AppStateBytes: exported.AppState, Time: now.Add(3 * time.Second), ConsensusParams: &exported.ConsensusParams}
	t.Run("legacy sparse restore requires independent checkpoint before publishing", func(t *testing.T) {
		legacy, err := privacytypes.ParseFreshGenesisV4(exportedModules[privacytypes.ModuleName])
		require.NoError(t, err)
		legacy.State.ReserveBalances = legacy.State.ReserveBalances[:1]
		checkpoint, err := legacy.ReserveRestoreCheckpoint(chainID)
		require.NoError(t, err)
		legacyPrivacy, err := json.Marshal(legacy)
		require.NoError(t, err)
		var modules GenesisState
		require.NoError(t, json.Unmarshal(exported.AppState, &modules))
		modules[privacytypes.ModuleName] = legacyPrivacy
		request := *restoreReq
		request.AppStateBytes, err = json.Marshal(modules)
		require.NoError(t, err)

		unpinned := newApp(dbm.NewMemDB(), false)
		defer unpinned.Close()
		_, err = unpinned.InitChain(&request)
		require.ErrorContains(t, err, "requires a trusted reserve restore checkpoint")
		ctx := unpinned.GetContextForFinalizeBlock(nil)
		require.Nil(t, unpinned.AccountKeeper.GetAccount(ctx, actor))
		it := ctx.KVStore(unpinned.keys[privacytypes.StoreKey]).Iterator(nil, nil)
		require.False(t, it.Valid())
		require.NoError(t, it.Close())

		pinnedConfig := config
		pinnedConfig.TrustedRestoreReserveCheckpoint = checkpoint[:]
		pinned := NewAuditFieldApp(log.NewNopLogger(), dbm.NewMemDB(), nil, testAppOptions{}, pinnedConfig, baseapp.SetChainID(chainID))
		defer pinned.Close()
		require.NoError(t, pinned.LoadLatestVersion())
		_, err = pinned.InitChain(&request)
		require.NoError(t, err)
	})
	t.Run("restore requires collateral in the liability denom", func(t *testing.T) {
		short, err := privacytypes.ParseFreshGenesisV4(exportedModules[privacytypes.ModuleName])
		require.NoError(t, err)
		short.State.ReserveBalances[0].TotalWithdrawn = "5" // liability 2, uclair balance 1
		var modules GenesisState
		require.NoError(t, json.Unmarshal(exported.AppState, &modules))
		modules[privacytypes.ModuleName], err = json.Marshal(short)
		require.NoError(t, err)
		request := *restoreReq
		request.AppStateBytes, err = json.Marshal(modules)
		require.NoError(t, err)
		rejected := newApp(dbm.NewMemDB(), false)
		defer rejected.Close()
		_, err = rejected.InitChain(&request)
		require.ErrorIs(t, err, privacykeeper.ErrReserveUnderCollateralized)
		ctx := rejected.GetContextForFinalizeBlock(nil)
		require.Nil(t, rejected.AccountKeeper.GetAccount(ctx, actor))
		it := ctx.KVStore(rejected.keys[privacytypes.StoreKey]).Iterator(nil, nil)
		require.False(t, it.Valid())
		require.NoError(t, it.Close())
	})
	// Changing only public network metadata and its matching provenance anchor
	// must not import a snapshot whose key PoP still belongs to this runtime.
	changedNetwork, err := privacytypes.ParseFreshGenesisV4(exportedModules[privacytypes.ModuleName])
	require.NoError(t, err)
	changedNetwork.NetworkNonce[0] ^= 1
	changedAnchor, err := privacymodule.ComputeAuditGenesisAnchor(chainID, changedNetwork.NetworkNonce, changedNetwork.InitialHeight)
	require.NoError(t, err)
	changedNetwork.AuditKeyHistory[0].Origin.Anchor = changedAnchor[:]
	require.NoError(t, changedNetwork.Validate())
	var changedModules GenesisState
	require.NoError(t, json.Unmarshal(exported.AppState, &changedModules))
	changedModules[privacytypes.ModuleName], err = json.Marshal(changedNetwork)
	require.NoError(t, err)
	changedReq := *restoreReq
	changedReq.AppStateBytes, err = json.Marshal(changedModules)
	require.NoError(t, err)
	rejected := newApp(dbm.NewMemDB(), false)
	_, err = rejected.InitChain(&changedReq)
	require.ErrorContains(t, err, "exported privacy network identity mismatch")
	rejectedCtx := rejected.GetContextForFinalizeBlock(nil)
	it = rejectedCtx.KVStore(rejected.keys[privacytypes.StoreKey]).Iterator(nil, nil)
	require.False(t, it.Valid(), "rejected restore must not publish identity or privacy metadata")
	require.NoError(t, it.Close())
	require.Nil(t, rejected.AccountKeeper.GetAccount(rejectedCtx, actor))
	require.NoError(t, rejected.Close())

	// Even the original initial height must be rejected for an exported state.
	wrongReq := *restoreReq
	wrongReq.InitialHeight = 1
	wrongCtx := restored.NewContextLegacy(true, tmproto.Header{ChainID: chainID, Height: 1})
	_, err = restored.InitChainer(wrongCtx, &wrongReq)
	require.ErrorContains(t, err, "initial/restart height mismatch")
	_, err = restored.InitChain(restoreReq)
	require.NoError(t, err)
	restoredCtx := restored.GetContextForFinalizeBlock(nil)
	require.NoError(t, restored.PrivacyKeeper.ValidateLoadedAuditIdentity(restoredCtx))
	// JSON omits empty repeated fields; compare the complete protobuf state
	// with its nil/empty repeated-field equivalence intact.
	require.True(t, proto.Equal(exportedPrivacy.State, privacymodule.ExportGenesis(restoredCtx, restored.PrivacyKeeper)), "restored privacy state must match the exported protobuf state")
	metadata, err := restored.PrivacyKeeper.ExportAuditGenesisMetadata(restoredCtx)
	require.NoError(t, err)
	require.Equal(t, exportedPrivacy.AuditKeyHistory, metadata.AuditKeyHistory)
	require.Equal(t, exportedPrivacy.PendingAuditKey, metadata.PendingAuditKey)
	_, err = restored.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 3, Time: now.Add(3 * time.Second), Hash: bytes.Repeat([]byte{3}, 32), ProposerAddress: validatorKey.PubKey().Address()})
	require.NoError(t, err)
	metadata, err = restored.PrivacyKeeper.ExportAuditGenesisMetadata(restored.GetContextForFinalizeBlock(nil))
	require.NoError(t, err)
	require.EqualValues(t, 2, metadata.ActiveAuditEpoch)
	require.Nil(t, metadata.PendingAuditKey)
	_, err = restored.Commit()
	require.NoError(t, err)
	require.NoError(t, restored.ValidateLoadedAuditState(), "rotation must retain the configured initial key")
	require.NoError(t, reloaded.Close())
}

func auditAppTestKey(t *testing.T, network [32]byte, scalar int64, epoch, activation uint64) privacytypes.InitialAuditKeyV4 {
	t.Helper()
	secret, err := privacycrypto.ImportAuditSecretKeyBE32(big.NewInt(scalar).FillBytes(make([]byte, 32)))
	require.NoError(t, err)
	key, err := privacycrypto.AuditKeyFromSecret(secret)
	require.NoError(t, err)
	pop, err := privacycrypto.CreateAuditPoP96(secret, network, epoch, activation)
	require.NoError(t, err)
	proof, err := pop.Bytes()
	require.NoError(t, err)
	id := key.ID()
	return privacytypes.InitialAuditKeyV4{Epoch: epoch, Suite: auditfield.AuditSuite, KeyID: append([]byte(nil), id[:]...), PublicKey: key.Point().Bytes(), PoP: proof}
}

func auditAppProve(t *testing.T, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, prepared *privacyaudit.Prepared, full witness.Witness, id privacyzk.CircuitID) sdk.Msg {
	t.Helper()
	defer prepared.Clear()
	cs, err := registry.R1CS(id)
	require.NoError(t, err)
	pk, err := registry.ProvingKey(id)
	require.NoError(t, err)
	proof, err := groth16.Prove(cs, pk, full)
	require.NoError(t, err)
	var encoded bytes.Buffer
	_, err = proof.WriteTo(&encoded)
	require.NoError(t, err)
	require.NoError(t, prepared.VerifyProofForArtifact(registry, identity, prepared.Snapshot().ArtifactHash, encoded.Bytes()))
	msg, err := prepared.BuildMessage(encoded.Bytes())
	require.NoError(t, err)
	return msg
}

type auditAppPath struct {
	path *privacywithdraw.MerklePathResult
}

func (p auditAppPath) LookupMerklePath(context.Context, string) (*privacywithdraw.MerklePathResult, error) {
	return p.path, nil
}

type auditAppSpendSigner struct{}

func (auditAppSpendSigner) SignSpendIntent(intent *big.Int) ([]byte, error) {
	scalar, err := privacycrypto.ImportNonzeroScalarBE32(big.NewInt(11).FillBytes(make([]byte, 32)))
	if err != nil {
		return nil, err
	}
	var field [32]byte
	intent.FillBytes(field[:])
	return privacycrypto.SignOwnerIntent(field, scalar, rand.Reader)
}
