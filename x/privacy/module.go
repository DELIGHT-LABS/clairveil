package privacy

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/grpc-ecosystem/grpc-gateway/runtime"

	"github.com/spf13/cobra"

	abci "github.com/cometbft/cometbft/abci/types"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/DELIGHT-LABS/clairveil/internal/auditinit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/cli"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	v2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
)

var (
	_ module.AppModule      = AppModule{}
	_ module.AppModuleBasic = AppModuleBasic{}
)

type AppModuleBasic struct{ AuditRuntime bool }

func (AppModuleBasic) Name() string { return types.ModuleName }

func (AppModuleBasic) RegisterLegacyAminoCodec(cdc *codec.LegacyAmino) {}

func (am AppModuleBasic) RegisterInterfaces(registry cdctypes.InterfaceRegistry) {
	if am.AuditRuntime {
		v2.RegisterInterfaces(registry)
		return
	}
	types.RegisterInterfaces(registry)
}

func (am AppModuleBasic) DefaultGenesis(cdc codec.JSONCodec) json.RawMessage {
	if am.AuditRuntime {
		panic("audit V4 privacy genesis requires a downstream InitChainer using RunAuditGenesis and validated GenesisStateV4 inputs")
	}
	identity, err := zk.LoadLocalCircuitSetIdentity()
	if err != nil {
		panic(fmt.Errorf("load default privacy circuit identity: %w", err))
	}
	return cdc.MustMarshalJSON(types.DefaultGenesis(identity))
}

func (am AppModuleBasic) ValidateGenesis(cdc codec.JSONCodec, config client.TxEncodingConfig, bz json.RawMessage) error {
	if am.AuditRuntime {
		_, err := types.ParseFreshGenesisV4(bz)
		return err
	}
	var data types.GenesisState
	if err := cdc.UnmarshalJSON(bz, &data); err != nil {
		return fmt.Errorf("failed to unmarshal %s genesis state: %w", types.ModuleName, err)
	}
	return data.Validate()
}

func (am AppModuleBasic) RegisterGRPCGatewayRoutes(clientCtx client.Context, mux *runtime.ServeMux) {
	if am.AuditRuntime {
		if err := v2.RegisterQueryHandlerClient(context.Background(), mux, v2.NewQueryClient(clientCtx)); err != nil {
			panic(err)
		}
	}
	if err := types.RegisterQueryHandlerClient(context.Background(), mux, types.NewQueryClient(clientCtx)); err != nil {
		panic(err)
	}
}

// GetTxCmd returns the root tx command for the privacy module.
func (AppModuleBasic) GetTxCmd() *cobra.Command {
	return cli.GetTxCmd()
}

// GetQueryCmd returns the root query command for the privacy module.
func (AppModuleBasic) GetQueryCmd() *cobra.Command {
	return cli.GetQueryCmd()
}

type AppModule struct {
	AppModuleBasic
	keeper *keeper.Keeper
}

func NewAppModule(cdc codec.Codec, k keeper.Keeper) AppModule {
	return AppModule{
		AppModuleBasic: AppModuleBasic{AuditRuntime: k.AuditRuntimeEnabled()},
		keeper:         &k,
	}
}

// NewAuditAppModule registers audit services even before the host configures
// or restores its keeper. The host must keep k at a stable address.
func NewAuditAppModule(cdc codec.Codec, k *keeper.Keeper) AppModule {
	return AppModule{AppModuleBasic: AppModuleBasic{AuditRuntime: true}, keeper: k}
}

func (AppModule) Name() string { return types.ModuleName }

func (am AppModule) RegisterServices(cfg module.Configurator) {
	if am.AuditRuntime {
		registerAuditService(cfg.MsgServer(), v2.Msg_serviceDesc, am.keeper, keeper.NewAuditMsgServerImpl)
		registerAuditService(cfg.QueryServer(), v2.Query_serviceDesc, am.keeper, keeper.NewAuditQueryServer)
		registerAuditService(cfg.QueryServer(), types.Query_serviceDesc, am.keeper, func(k keeper.Keeper) types.QueryServer { return k })
		return
	}
	types.RegisterMsgServer(cfg.MsgServer(), keeper.NewMsgServerImpl(*am.keeper))
	types.RegisterQueryServer(cfg.QueryServer(), *am.keeper)
}

func (am AppModule) IsAppModule() {}

func (am AppModule) IsOnePerModuleType() {}

func (am AppModule) InitGenesis(ctx sdk.Context, cdc codec.JSONCodec, data json.RawMessage) []abci.ValidatorUpdate {
	if am.AuditRuntime {
		if !auditinit.Active(ctx) {
			panic("audit genesis requires trusted application initialization")
		}
		return nil
	}
	var genesisState types.GenesisState
	cdc.MustUnmarshalJSON(data, &genesisState)
	InitGenesis(ctx, *am.keeper, genesisState)
	return []abci.ValidatorUpdate{}
}

func (am AppModule) ExportGenesis(ctx sdk.Context, cdc codec.JSONCodec) json.RawMessage {
	if am.AuditRuntime {
		k, ready := am.keeper.AuditRuntimeSnapshot()
		if !ready {
			panic("privacy audit runtime is not initialized")
		}
		gs := ExportGenesis(ctx, k)
		metadata, err := k.ExportAuditGenesisMetadata(ctx)
		if err != nil {
			panic(err)
		}
		metadata.State = gs
		if err := metadata.Validate(); err != nil {
			panic(err)
		}
		encoded, err := json.Marshal(metadata)
		if err != nil {
			panic(err)
		}
		return encoded
	}
	return cdc.MustMarshalJSON(ExportGenesis(ctx, *am.keeper))
}

func (AppModule) ConsensusVersion() uint64 { return 2 }
