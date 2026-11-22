package app

import (
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
	privacymodule "github.com/DELIGHT-LABS/clairveil/x/privacy"
	privacykeeper "github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	abci "github.com/cometbft/cometbft/abci/types"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// initPrivacyChain retains normal Cosmos module initialization and adds only
// the small privacy genesis state needed by the fixed verifier/key lane. No
// replay request, binary/source bundle, or transition store is retained.
func (app *ClairveilApp) initPrivacyChain(ctx sdk.Context, req *abci.RequestInitChain) (response *abci.ResponseInitChain, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			response = nil
			err = fmt.Errorf("privacy initialization failed: %v", failure)
		}
	}()
	initial := req.InitialHeight
	if initial == 0 {
		initial = 1
	}
	if initial < 1 || ctx.ChainID() != req.ChainId {
		return nil, fmt.Errorf("initial chain/height mismatch")
	}
	var state GenesisState
	if err := strictjson.Decode(req.AppStateBytes, &state); err != nil {
		return nil, err
	}
	privacy, err := privacytypes.ParseFreshGenesisV4(state[privacytypes.ModuleName])
	if err != nil {
		return nil, err
	}
	if privacy.InitialHeight != app.PrivacyKeeper.AuditInitialHeight() {
		return nil, fmt.Errorf("privacy genesis initial height mismatch")
	}
	if (privacy.State == nil && privacy.InitialHeight != uint64(initial)) || (privacy.State != nil && privacy.RestartHeight != uint64(initial)) {
		return nil, fmt.Errorf("privacy genesis initial/restart height mismatch")
	}
	// Key provenance is bound to the immutable first-chain height, not the
	// later restart height carried by an ordinary exported genesis.
	anchor, err := privacymodule.ComputeAuditGenesisAnchor(req.ChainId, privacy.NetworkNonce, privacy.InitialHeight)
	if err != nil {
		return nil, err
	}
	cache, publish := ctx.CacheContext()
	if err := app.genesisTxHandler.bind(cache.MultiStore()); err != nil {
		return nil, err
	}
	bound := true
	defer func() {
		if bound {
			app.genesisTxHandler.unbind()
		}
	}()
	err = privacymodule.RunAuditGenesis(cache, func(init sdk.Context) error {
		if privacy.State == nil {
			if err := app.PrivacyKeeper.InitializeFreshAudit(init, privacy, anchor); err != nil {
				return err
			}
		} else {
			// Scan records validate their audit-key identity while the ordinary
			// privacy importer writes them, so install only the small management
			// metadata first. The ordinary importer then owns all privacy state.
			if err := app.PrivacyKeeper.SetCircuitSetIdentity(init, privacy.CircuitSetIdentity); err != nil {
				return err
			}
			if err := app.PrivacyKeeper.InitializeAuditMetadata(init, privacy, anchor); err != nil {
				return err
			}
			privacymodule.InitGenesis(init, app.PrivacyKeeper, *privacy.State)
		}
		if err := app.auditUpgradeKeeper.SetModuleVersionMap(init, app.ModuleManager.GetVersionMap()); err != nil {
			return err
		}
		var initErr error
		response, initErr = app.ModuleManager.InitGenesis(init, app.appCodec, state)
		if initErr != nil {
			return initErr
		}
		if err := app.auditValidateBank(init); err != nil {
			return err
		}
		if privacy.State == nil {
			if err := app.PrivacyKeeper.ValidateFreshAudit(init, privacy, anchor); err != nil {
				return err
			}
		} else {
			for _, balance := range privacy.State.ReserveBalances {
				reserve, err := app.PrivacyKeeper.GetReserveSnapshot(init, balance.CanonicalDenom)
				if err != nil {
					return err
				}
				if !reserve.Collateralized {
					return fmt.Errorf("%w: %s balance %s, liability %s", privacykeeper.ErrReserveUnderCollateralized, reserve.Denom, reserve.ModuleBalance, reserve.Liability)
				}
			}
		}
		return app.PrivacyKeeper.ValidateLoadedAuditIdentity(init)
	})
	if err != nil {
		return nil, err
	}
	app.genesisTxHandler.unbind()
	bound = false
	publish()
	return response, nil
}

// ValidateLoadedAuditState permits an uninitialized database only when no
// version was committed and the entire privacy store is empty.
func (app *ClairveilApp) ValidateLoadedAuditState() error {
	ctx := app.NewContextLegacy(true, tmproto.Header{ChainID: app.ChainID(), Height: app.LastBlockHeight()})
	if app.LastCommitID().Version == 0 {
		it := ctx.KVStore(app.keys[privacytypes.StoreKey]).Iterator(nil, nil)
		empty := !it.Valid()
		if err := it.Close(); err != nil {
			return err
		}
		if empty {
			return nil
		}
		return fmt.Errorf("uncommitted privacy store must be empty")
	}
	return app.PrivacyKeeper.ValidateLoadedAuditState(ctx)
}
