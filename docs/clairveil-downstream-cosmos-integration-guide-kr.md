# Clairveil Downstream Cosmos SDK 통합 가이드

이 문서는 `github.com/DELIGHT-LABS/clairveil/x/privacy`를 실제 Cosmos SDK 기반 체인에 가져다 붙일 때 확인해야 하는 구현 체크리스트입니다. Clairveil standalone repo는 privacy 기능을 독립적으로 개발, 테스트, 문서화하는 core이고, 실제 체인은 이 모듈을 import해서 자기 app wiring, EVM, policy, precompile, 운영 정책과 연결합니다.

## 1. 통합 모델

권장 모델은 아래처럼 역할을 나누는 것입니다.

- Clairveil repo는 `x/privacy`, proto, Go SDK helper, conformance fixture, prover contract, reference daemon을 제공합니다.
- Downstream 체인은 `x/privacy`를 import하고 자신의 `app.go`, genesis, CLI/API, 테스트넷 설정에 연결합니다.
- EVM, policy module, precompile, fee policy, 권한 정책은 downstream 체인에서 구현합니다.
- Clairveil reference daemon인 `clairveild`는 “모듈이 단독으로 완주되는지”를 검증하는 호스트이며, downstream app을 대체하지 않습니다.
- Batch chain core는 production `MsgBatchTransfer` 처리 경로와 네 번째 circuit을 제공합니다. Batch reference integration은 reference Go SDK, bounded remote prover, typed wallet/payroll, batch CLI/tutorial surface를 추가합니다. Concrete package와 fixture를 import하고 proto만 보고 downstream JS/product contract를 추론하면 안 됩니다.

## 2. Go module 의존성

초기 개발 중에는 로컬 `replace`를 쓰면 빠릅니다.

```go
require github.com/DELIGHT-LABS/clairveil v0.6.1

replace github.com/DELIGHT-LABS/clairveil => ../clairveil
```

릴리스 태그를 쓰기 시작하면 `replace`를 제거하고 특정 버전 또는 commit pseudo-version으로 고정합니다.

```bash
go get github.com/DELIGHT-LABS/clairveil@<tag-or-commit>
go mod tidy
```

Cosmos SDK 버전, CometBFT 버전, gogoproto/grpc-gateway 버전은 downstream app과 Clairveil의 `go.mod`가 충돌하지 않는지 먼저 확인해야 합니다. 충돌이 크면 module import보다 먼저 dependency alignment commit을 따로 만드는 편이 안전합니다.

### Go SDK 호출 이관

- 저장한 루트 재료를 가져올 때는 `PrivacyRootVerifier`에 `PubKeyBytes() ([]byte, error)`를 구현해 서명 검증에 실제 사용하는 공개키를 반환하세요. `identity.VerifyRootSeedMaterial`이 성공한 뒤 `identity.DeriveRootSeedFromMaterial`을 호출하세요.
- 커스텀 V2 prover의 `AuditFieldArtifactProvider`에 `AuditFieldManifestHash() ([32]byte, error)`를 구현하세요. R1CS와 PK를 제공하는 동일 registry에서 검증하고 고정한 manifest 원본의 SHA-256을 사용하세요. 클라이언트는 같은 번들을 로드한 로컬 registry에서 `AuditFieldManifestHash()`를 호출해 준비 snapshot의 `ArtifactHash`를 채우세요. 응답을 직접 만들 때는 `provertransport.NewAuditFieldProofResponse(request, localHash, proof)`에 prover의 로컬 해시를 전달하세요.
- 전체 범위의 감사 보고서는 `collector.CollectCosmos(ctx, source)`로 수집하고, 성공한 결과를 `audit.BuildProvenanceReport(ctx, collection, verifier, secrets)`에 넘기세요. 범위, 체크포인트, 실행 목록은 한 수집 결과에 들어 있습니다.
- `PreparedCache`에는 동일한 `*Prepared`를 한 항목에만 등록하세요. `Take`로 빌린 객체는 캐시에서 무효화될 수 있으므로 이후 준비 객체 연산의 실패를 처리하세요.
- `identity.ComputeRootSeed`가 주소·공개키·서명 중 하나가 빠져 `nil`을 반환하거나 `identity.DeriveDomainSeed`가 빈 루트에서 `nil`을 반환하면 키 파생을 중단하세요. 새 복구 암호문에는 비어 있지 않은 secret으로 `crypto.Encrypt`를 호출하세요. `crypto.Decrypt`에 빈 secret을 전달하는 것은 이미 저장된 구형 암호문에서 노트를 복구하는 용도로만 허용됩니다.

## 3. Proto 계약

현재 transaction과 audit-query proto package는 아래입니다.

```text
clairveil.privacy.v2
```

Generated Go package는 `github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2`입니다. 보존된 V1 wallet scan/tree/reserve query와 legacy contract는 `clairveil.privacy.v1`, `github.com/DELIGHT-LABS/clairveil/x/privacy/types`를 사용합니다.

주요 proto 파일은 아래입니다.

```text
proto/clairveil/privacy/v2/tx.proto
proto/clairveil/privacy/v2/query.proto
proto/clairveil/privacy/v1/query.proto
proto/clairveil/privacy/v1/genesis.proto
```

Current V2 Msg service는 아래 message를 제공합니다.

```text
/clairveil.privacy.v2.Msg/Deposit
/clairveil.privacy.v2.Msg/Transfer
/clairveil.privacy.v2.Msg/Withdraw
/clairveil.privacy.v2.Msg/BatchTransfer
/clairveil.privacy.v2.Msg/ScheduleAuditKeyEpoch
/clairveil.privacy.v2.Msg/CancelPendingAuditEpoch
/clairveil.privacy.v2.Msg/SetPrivacyHalt
```

Audit runtime은 V1 Msg service를 등록하지 않으며 legacy 호출은 `legacy privacy service is disabled`로 실패합니다. Governance는 audit-management message 세 개를 실행할 수 있지만 asset message 네 개의 governance 실행은 명시적으로 차단됩니다.

Live V2 audit query는 아래입니다.

```text
GET /clairveil/privacy/v2/audit/configuration
GET /clairveil/privacy/v2/audit/key_schedule
GET /clairveil/privacy/v2/audit/keys/{epoch}
```

V1 Query service는 wallet scan/tree/reserve/asset read를 위해 계속 등록되며 아래 HTTP gateway path를 제공합니다.

```text
GET /clairveil/privacy/v1/nullifier/{nullifier}
GET /clairveil/privacy/v1/tree_state
GET /clairveil/privacy/v1/commitment/{commitment_hex}
GET /clairveil/privacy/v1/events
GET /clairveil/privacy/v1/scan_events
GET /clairveil/privacy/v1/merkle_path/{commitment_hex}
GET /clairveil/privacy/v1/disclosure_config
GET /clairveil/privacy/v1/circuit_config
GET /clairveil/privacy/v1/reserve/{denom=**}
GET /clairveil/privacy/v1/nullifiers
POST /clairveil/privacy/v1/nullifiers
GET /clairveil/privacy/v1/assets/by_denom/{canonical_denom=**}
GET /clairveil/privacy/v1/assets/by_id/{asset_id_hex}
POST /clairveil/privacy/v1/privacy_scan
POST /clairveil/privacy/v1/commitment_paths_at_root
```

Downstream repo가 별도 proto generation pipeline을 갖고 있다면 `proto/clairveil/privacy/v1/*.proto`와 `proto/clairveil/privacy/v2/*.proto`를 모두 포함시키고, stale generated file이 남지 않도록 한 commit에서 generation 결과까지 같이 갱신해야 합니다.

`scan_events`는 `(height, sequence)` cursor를 사용합니다. `limit`은 scan cursor page budget을 제한하므로, filter 때문에 `events=[]`, `has_more=true`인 page가 올 수 있습니다. Wallet client는 이 경우를 sync 완료로 보지 말고 `next_height`, `next_sequence`로 cursor를 전진시켜 계속 스캔해야 합니다.

`privacy_scan`은 Deposit, native 2x2 JoinSplit, BatchJoinSplit16x32, zero-output withdraw summary를 위한 typed state projection입니다. Lexicographic cursor `(height, global_sequence, output_index)`, `privacy-sequence-v1`, `privacy-scan-v2`를 사용합니다. `commitment_paths_at_root`는 exact root/height snapshot 하나에서 최대 16개 path를 반환하며 remote 사용은 query provider에게 input linkage를 노출할 수 있습니다.

EVM audit precompile에서는 호출의 SDK gas meter를 담은 context로 `Keeper.GetMeteredAuditScanPageV2(ctx, after, outputLimit, eventLimit, byteLimit, eventTypes)`를 호출합니다. Keeper는 암호 연산 직전에 가스를 차감하며, 페이지에 일부 출력만 담기는 이벤트도 모든 출력을 검증합니다. 필터로 제외된 이벤트, 커서가 완료된 이벤트, 이벤트·출력 한도를 채운 뒤 확인하는 다음 이벤트는 구조와 commitment index를 검사합니다. gRPC/LCD는 기존 `GetPrivacyScanPageV2`의 전체 검증을 사용합니다. Precompile에서 `*keeper.PrivacyScanInputError`의 `Field`와 `Value`를 ABI 오류로 변환하고 응답 매핑과 인코딩 비용을 차감합니다.

Downstream web/mobile client는 batch `nullifiers` check에 POST JSON body binding을 사용하되, 요청당 1000개 단위로 chunk해야 합니다. GET은 작은 compatibility call을 위해 유지하지만, 큰 nullifier batch는 일반적인 URL 길이 제한을 넘기 쉽습니다.

아래 NoteV1 field 설명은 보존 V1 fixture와 inner circuit relation을 설명하며 current transaction wire가 아닙니다. Current V2 asset message는 `proto/clairveil/privacy/v2/tx.proto`에 정의된 `AuditAuthorization`, proof/expiry, structured output effect를 사용합니다.

Legacy `MsgWithdraw`에는 output note 필드가 없습니다. 보존 V1 fixture를 다루는 client는 더 오래된 `new_note_commitment`, `encrypted_note` 값을 dummy output note bytes로 보내지 말고 제거해야 합니다.

Legacy `MsgTransfer` fixture는 encrypted output note 2개와 2-byte `view_tags` 2개를 포함합니다. 이 tag는 untrusted local-scan hint이며 server-filterable ownership tag가 아닙니다. 안전한 기본 wallet sync는 product가 recovery/rescan을 갖춘 fast mode를 명시적으로 켜지 않는 한 tag mismatch에서도 full decrypt를 수행해야 합니다.

보존 V1 `MsgBatchTransfer` fixture는 proof, historical root, ordered nullifier, structured output을 포함합니다. Current V2는 같은 asset transition을 V2 output effect와 mandatory `AuditAuthorization`으로 표현하므로 wire field는 compiled V2 proto를 따릅니다. Legacy public-input schema SHA-256은 V2 message schema가 아니라 역사적 conformance evidence입니다.

## 4. App wiring 체크리스트

Current audit runtime은 `privacy.AppModuleBasic{AuditRuntime: true}`와 `ConfigureAuditRuntime`를 포함한 audited reference path로 wiring해야 합니다. Plain legacy `NewKeeper`/`AppModuleBasic{}` setup은 V2 service를 등록하지 않습니다. `app.NewAuditFieldApp`은 reference host 구현입니다. Downstream app은 자신의 `InitChainer`를 유지하고 V4 초기화에는 public `privacy.RunAuditGenesis`, `privacy.ComputeAuditGenesisAnchor` helper를 사용해야 합니다. 아래 snippet은 공통 Cosmos module-account/store scaffolding만 보여줍니다.

`app.NewAnteHandler`는 설정된 `ante.HandlerOptions.TxFeeChecker`, SDK fee 차감, 서명 검증, sequence 증가를 수행합니다. Host의 account/bank keeper와 `fee_collector` module account를 연결하고 host의 fee 정책에 맞게 checker를 설정해야 합니다. Checker가 nil이면 SDK 기본 minimum-gas-prices 검사는 CheckTx에 적용되며, 모든 합의 거래에 양수 fee를 강제하는 새 정책은 아닙니다. 공개 helper를 직접 사용하던 downstream에는 이전에 생략되던 fee 검사·차감이 적용되는 동작 변화가 있으며 reference app은 이미 이를 수행하여 기존 fee 동작을 유지합니다. 거래 수락과 잔액에 영향을 주므로 공개 helper를 사용하는 실행 중인 downstream 체인은 합의된 업그레이드 높이에서 적용해야 합니다. 외부 fee decorator를 함께 쓰고 있다면 중복 차감하지 않도록 제거하거나 조정해야 합니다. 자체 ante chain을 유지하는 host는 동등한 검사·차감을 제공해야 합니다.

V2는 `app/audit_wire.go`를 참고하여 **기본 SDK decoder 이전에** 원본 transaction bytes를 검사해야 합니다. 공개 helper의 V1 `BatchTransferRawFramingDecorator`나 decoded-message 크기 검사는 raw V2 검사를 대체할 수 없습니다. Governance proposal 내부의 privacy asset transaction을 금지하고 지원하지 않는 `Any` container를 거부하는 reference 정책을 유지하며, host의 custom wrapper는 명시적으로 검토해야 합니다. Keeper import만으로 decoder나 ante chain이 설치되지는 않습니다.

아래 import를 downstream app에 추가합니다.

```go
import (
	"github.com/DELIGHT-LABS/clairveil/x/privacy"
	privacykeeper "github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)
```

module account permission에 privacy module account를 추가합니다.

```go
var maccPerms = map[string][]string{
	privacytypes.ModuleName: nil,
}
```

store key에 privacy store를 추가합니다.

```go
keys := storetypes.NewKVStoreKeys(
	privacytypes.StoreKey,
)
```

app struct에 keeper를 추가합니다.

```go
type App struct {
	PrivacyKeeper privacykeeper.Keeper
}
```

keeper를 생성합니다.

```go
app.PrivacyKeeper = *privacykeeper.NewKeeper(
	appCodec,
	runtime.NewKVStoreService(keys[privacytypes.StoreKey]),
	app.GetSubspace(privacytypes.ModuleName),
	app.BankKeeper,
)
```

module manager에 AppModule을 추가합니다.

```go
app.ModuleManager = module.NewManager(
	privacy.NewAppModule(appCodec, app.PrivacyKeeper),
)
```

genesis order와 export order에 privacy module을 포함합니다.

```go
genesisModuleOrder := []string{
	privacytypes.ModuleName,
}

app.ModuleManager.SetOrderInitGenesis(genesisModuleOrder...)
app.ModuleManager.SetOrderExportGenesis(genesisModuleOrder...)
```

Basic module manager가 interface와 gRPC gateway route를 등록할 수 있어야 합니다.

```go
app.BasicModuleManager.RegisterInterfaces(interfaceRegistry)
app.BasicModuleManager.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
```

서비스 등록은 module manager를 통해 이뤄져야 합니다.

```go
if err := app.ModuleManager.RegisterServices(app.configurator); err != nil {
	panic(err)
}
```

### Genesis 전에 audit 서비스를 등록하는 호스트

이 가이드의 metered scan과 지연 등록 API는 Maroo #118·#114 변경이 포함된 Clairveil `release/v0.7.x` 커밋을 기준으로 합니다.

1. `privacytypes.AuditRuntimeStoreKey`를 마운트하고 `keeper.AuditRuntimeConfig.RuntimeStore`에 `runtime.NewKVStoreService(keys[privacytypes.AuditRuntimeStoreKey])`를 전달합니다. 모듈 매니저에 `privacy.NewAuditAppModule(appCodec, &app.PrivacyKeeper)`를 추가하고 평소처럼 서비스를 등록합니다. Precompile도 같은 Keeper 주소를 유지합니다. 호출마다 `view, ready := app.PrivacyKeeper.AuditRuntimeSnapshot()`으로 한 번 읽고 준비가 끝나면 그 `view`로 처리합니다. 이 방식은 마지막 state-sync 청크와 겹치는 조회에도 적용됩니다. 초기화 대기 중 V1 query와 V2 msg/query 호출은 `FailedPrecondition`을 반환합니다.
2. 신규 genesis 또는 승인된 업그레이드에서 호스트 principal adapter, 검증 아티팩트, 거버넌스 authority, 신뢰한 회로 identity와 epoch 1의 `ExpectedInitialAuditKey`, nonce와 최초 높이로 Keeper를 구성합니다. 호스트 캐시 안에서 아래 V4 초기화 절차를 실행합니다. `InitializeFreshAudit`와 `InitializeAuditMetadata`는 같은 캐시에 원래 nonce와 최초 높이를 저장합니다. Bank adapter와 앱 수명주기 훅은 호스트가 담당합니다.
3. 커밋된 DB 버전을 로드하거나 **마지막** 스냅샷 청크를 적용한 뒤, 실제 커밋 높이와 chain ID로 새 query context를 만듭니다. 이 내부 호출에는 무제한 SDK gas meter를 사용합니다. 미초기화 Keeper에 같은 스토어·adapter·authority·아티팩트와 신뢰한 회로 identity·최초 키를 전달해 `app.PrivacyKeeper.RestoreAuditRuntime(ctx, config)`를 호출합니다. Keeper가 저장된 nonce와 높이를 읽고 최초 키, PoP, genesis 출처, epoch 이력을 확인한 뒤 런타임을 활성화합니다. 신규 빈 DB는 InitChain 또는 스냅샷 완료를 기다립니다. `errors.Is(err, keeper.ErrAuditRuntimeMetadataMissing)`에 따른 업그레이드 준비는 호스트가 검증한 업그레이드 직전 높이에서만 수행합니다.
4. 기존 Maroo의 `audit_runtime` 마운트를 유지합니다. `0x01` 키의 버전 1 레코드에는 32바이트 nonce와 big-endian uint64 최초 높이가 들어 있어, 호환되는 DB와 스냅샷은 기존 바이트를 그대로 읽습니다. Clairveil v0.6.1을 사용하는 Maroo의 Suite 2 배포 상태는 새 키 ID·PoP·아티팩트를 사용하는 Suite 3 privacy genesis로 전환하는 별도 체인 절차가 필요합니다.

### V4 genesis 초기화

Audit runtime을 켠 경우 전체 privacy genesis sequence를 `CacheContext`와 `privacy.RunAuditGenesis` 안에서 실행합니다. V4 metadata를 초기화하거나 load하고 marked context로 `ModuleManager.InitGenesis`를 호출한 뒤 결과를 검증하며, 모든 단계가 성공한 뒤에만 cache를 publish합니다. `internal/auditinit`을 import하거나 context marker를 다시 만들면 안 됩니다.

아래 예제는 privacy 초기화·검증 분기를 보여줍니다. `genesis`는 `privacytypes.ParseFreshGenesisV4`로 파싱한 V4 상태이고, `genesisState`는 전체 module genesis map입니다. Host `InitChainer`는 `app/audit_init.go`처럼 chain·최초/재시작 높이 검사, module version 초기화, 같은 cache에서의 genesis transaction 실행과 publish 전 bank 검증도 유지해야 합니다. Export 복원 시 anchor에는 원래의 `genesis.InitialHeight`를 사용합니다. Bank 초기화 후 `genesis.State.ReserveBalances`의 각 denom에 대해 `GetReserveSnapshot`을 호출하고, 오류가 발생하거나 `Collateralized == false`이면 복원을 중단합니다.

```go
cache, publish := ctx.CacheContext()
anchor, err := privacy.ComputeAuditGenesisAnchor(chainID, genesis.NetworkNonce, genesis.InitialHeight)
if err != nil {
	return nil, err
}
var response *abci.ResponseInitChain
if err := privacy.RunAuditGenesis(cache, func(init sdk.Context) error {
	if genesis.State == nil {
		if err := app.PrivacyKeeper.InitializeFreshAudit(init, genesis, anchor); err != nil {
			return err
		}
	} else {
		if err := app.PrivacyKeeper.SetCircuitSetIdentity(init, genesis.CircuitSetIdentity); err != nil {
			return err
		}
		if err := app.PrivacyKeeper.InitializeAuditMetadata(init, genesis, anchor); err != nil {
			return err
		}
		privacy.InitGenesis(init, app.PrivacyKeeper, *genesis.State)
	}
	response, err = app.ModuleManager.InitGenesis(init, appCodec, genesisState)
	if err != nil {
		return err
	}
	if genesis.State == nil {
		if err := app.PrivacyKeeper.ValidateFreshAudit(init, genesis, anchor); err != nil {
			return err
		}
	}
	return app.PrivacyKeeper.ValidateLoadedAuditIdentity(init)
}); err != nil {
	return nil, err
}
publish()
return response, nil
```

## 5. BankKeeper 요구사항

privacy module은 transparent 자산을 shielded pool module account로 이동시키고, withdraw 때 다시 recipient에게 보냅니다. 따라서 downstream `BankKeeper`는 최소 아래 메서드가 동작해야 합니다.

```go
GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
SendCoinsFromAccountToModule(ctx context.Context, sender sdk.AccAddress, recipientModule string, amt sdk.Coins) error
SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipient sdk.AccAddress, amt sdk.Coins) error
```

주의할 점은 아래입니다.

- `privacy` module account가 genesis에 생성되어야 합니다.
- deposit recipient module account가 blocked address 정책 때문에 송금을 거부당하면 안 됩니다.
- withdraw recipient는 일반 account address prefix를 따라야 합니다.
- downstream denom policy가 있다면 `uclair` 대신 실제 denom을 쓰되, CLI/tutorial/fixture도 함께 바꿔야 합니다.

### 5.1 Trusted deposit funding

In-process V2 EVM precompile 또는 policy adapter는 additive Keeper API를 호출해 proof-bound principal과 다른 고정 transparent escrow를 debit할 수 있습니다.

```go
resp, err := app.PrivacyKeeper.DepositWithFunderV2(ctx, msg, escrow)
```

이 API는 trusted Go integration surface이며 protobuf Msg service가 아닙니다. Public V2 `MsgDeposit` protobuf, gRPC, CLI, proof public input, 일반 `MsgServer.Deposit` path는 바뀌지 않습니다. `msg.Creator`는 인증된 caller, proof public target, provenance identity로 유지되고, 양수 입금에서 `funder`는 debit 및 `Lock` 대상 account입니다. Funder는 복제되며 canonical account여야 하고 `privacy` 및 governance module account와 달라야 합니다.

0 입금도 인증·endpoint 검사를 유지하지만 bank 송금과 `Lock`은 생략합니다. 이때 Creator/funder는 endpoint 정보이며 원금 제공을 의미하지 않습니다. Trusted adapter는 계속 `MsgDeposit.Amount == msg.value == 0`을 강제해야 하며 caller-to-escrow 원금 송금은 필요하지 않습니다. 양수 가치의 자금 출처는 `FundingRootDeposits`, 0 note까지 포함한 전체 연결 이력은 `RootDeposits`로 판단합니다.

Proof는 escrow funder를 직접 bind하지 않습니다. 따라서 trusted downstream adapter는 아래 invariant를 모두 강제해야 합니다.

- `msg.Creator`를 user-supplied calldata에서 받지 않고 original EVM caller/operator로부터 derive하고 인증하며, 양수 입금에서는 원래 원금 제공자의 identity로 유지합니다.
- `funder`에는 고정된 precompile escrow만 전달하고 caller-selected funder는 노출하지 않습니다.
- `MsgDeposit.Amount`가 runtime native denom 기준 `msg.value`와 정확히 같도록 강제하고, 양수 입금에서는 caller-to-escrow value 이동 완료를 인증합니다.
- Bank send restriction이 escrow-to-`privacy` module transfer를 redirect 또는 suppress하지 않게 합니다. Clairveil은 nested cache 안에서 escrow와 module의 정확한 balance delta를 검증합니다.
- Keeper API 호출 전에 downstream-specific EVM-to-Cosmos address mapping과 expected address length를 검증합니다.

V2 core는 verified transition이 nested apply cache에 도달하기 전에 일반 halt/epoch/gas/public-input/proof/reentrancy 검사를 그대로 재사용합니다. 검증 후에는 deposit bank endpoint만 escrow로 바뀌고 reserve, commitment, typed scan, event write는 atomic하게 유지됩니다. Delegated success event에만 bounded canonical V2 deposit protobuf와 escrow funder가 추가되며 native V2 event는 minimal 상태를 유지합니다. Typed scan state에는 계속 proof 또는 audit ciphertext를 넣지 않고 별도 audit ledger도 만들지 않습니다.

Clairveil success는 caller의 parent context에만 publish합니다. Downstream adapter는 caller-to-escrow value 이동, `DepositWithFunderV2`, event emission, 후속 policy check를 하나의 outer SDK/EVM rollback boundary 안에 둬야 합니다. Parent cache 폐기 시 balance, Clairveil state, event가 모두 사라져야 합니다. 이 repository는 특정 EVM precompile 구현이 event rollback을 제공한다고 주장하지 않으며 downstream wiring에서 별도로 검증해야 합니다.

External auditor가 delegated event를 읽을 때 downstream은 EVM wrapper를 이해하는 `sdk.TxDecoder`와 wrapper/receipt 성공 및 Creator/funder 연결을 인증하는 `VerifyDelegatedExecution` callback을 주입해야 합니다. Cosmos `Code == 0`만으로는 internal EVM call이 revert하지 않았다고 단정할 수 없습니다. Callback이 없거나 evidence를 거부하면 `CosmosTxSource`는 `AUDIT_INCOMPLETE`로 fail closed합니다. Wrapper message index 하나에서 성공한 internal deposit 여러 개는 `global_sequence`와 `execution_id`로 구분하며 native top-level V2 message는 계속 정확한 one-to-one event match가 필요합니다. Standalone downstream EVM decoder와 receipt wiring은 Clairveil 범위 밖입니다.

### Trusted host asset simulation

`eth_call` / `eth_estimateGas`를 위해 trusted in-process host는 **이미 격리되어 최종 폐기될 context**에 `ctx = app.PrivacyKeeper.WithAuditAssetSimulation(ctx)`를 적용할 수 있습니다. Private marker만 추가하며 `TxBytes`, `IsCheckTx`/`IsReCheckTx`, `ExecMode`, `MultiStore`, gas meter, `EventManager`를 그대로 보존합니다. Cache를 만들지 않으며 rollback이나 안전한 영속화를 보장하지 않습니다. 실제 delivery와 일반 CheckTx/ReCheckTx에는 marker를 넣으면 안 됩니다.

Asset 실행에만 빈 transaction bytes를 허용하고, 고정된 domain-separated 32-byte 임시 anchor와 Kind=1, 현재 높이를 사용합니다. Build/apply origin은 일치해야 하며 runtime, 초기화, 높이, governance, authorization, expiry, proof, principal, nullifier/tree, scan/event, gas 검사는 유지됩니다. Governance/key lifecycle origin 규칙은 바뀌지 않습니다. Asset 내부 cache publish는 같은 host simulation의 후속 Privacy 호출과 PCL after 검사에서 보입니다. Event/scan `TxHash`는 32 bytes를 유지하지만 임시 anchor는 **실제 transaction hash가 아닙니다**. Simulation state/event를 모두 폐기하고 영속 provenance로 게시하지 않아야 합니다.

Maroo는 기존 EthCall `commit=false`, EstimateGas 후보 cache, `simulate:true` 경계를 재사용하며 최종 폐기는 host가 책임집니다. SDK flag나 transaction bytes 위조는 필요하지 않습니다. Downstream EVM/PCL 연결 및 rollback 검증은 host의 책임입니다.

## 6. V4 audit configuration과 key epoch

Current initialization은 `--audit-config`로 작은 public V4 configuration을 입력받습니다. 여기에는 `chain_id`, `network_nonce32`, `initial_height`, public `initial_audit_key`(`epoch`, `key_id`, `suite`, `public_key`, `pop`), `circuit_set_identity`가 들어갑니다. Audit private key, replay archive, runtime bundle은 들어가지 않습니다. `clairveild init`은 이 public metadata를 검증해 쓰고, `start`와 `export`는 같은 configuration과 `--audit-artifacts`를 요구합니다.

Host는 `ConfigureAuditRuntime`에 `ExpectedInitialAuditKey: config.InitialAuditKey`를 반드시 전달해야 합니다. Runtime은 epoch 1의 epoch·ID·suite·public key를 복사해 고정하고, 저장된 PoP는 chain ID·network nonce·원래 initial height에 대해 별도로 검증합니다. Config와 저장 상태의 PoP bytes 자체가 같을 필요는 없습니다. Fresh와 restore 모두 cache publish 전에 `ValidateLoadedAuditIdentity`를 통과해야 합니다.

커밋된 DB에서 `LoadHeight` 또는 `LoadLatestVersion`이 성공하면 실제 chain ID와 로드한 높이의 context로 `app.PrivacyKeeper.ValidateLoadedAuditState(ctx)`를 호출합니다. 이 함수는 감사 키의 전체 이력과 genesis anchor를 검증합니다. 초기화 전 예외는 committed version이 0이고 privacy store 전체가 비어 있을 때만 허용합니다. 일부 metadata만 있는 version 0 상태와 metadata가 누락된 committed DB는 거부하며 DB를 자동 수정하지 않습니다. 기준 app의 `ValidateLoadedAuditState`가 이 경계를 구현합니다. 정상 key rotation 후에도 config는 최초 키를 유지합니다.

Export context에도 실제 chain ID를 설정합니다. V4의 `State`는 `ValidateAuditV4`로 검증하는 projection-only 형식이며 `PrivacyEvents`는 비어 있어야 합니다. Legacy `GenesisState.Validate`의 event/summary 일대일 계약은 유지됩니다. Audit import는 trusted genesis scope에서 구성된 네 V2 verifier와 snapshot을 검증합니다. Export를 복원할 때 요청 `InitialHeight`는 `RestartHeight`와 같아야 하며, pending activation이 그 높이와 같으면 첫 `BeginAuditBlock`에서 한 번 활성화됩니다. 더 미래의 activation은 pending으로 유지됩니다.

Genesis 뒤에는 governance가 V2 management message 세 개로 future key epoch를 schedule하고 pending epoch를 cancel하거나 privacy halt를 변경합니다. Client는 V2 audit configuration, key schedule, epoch history를 query합니다. 현재 활성 키는 V2 `AuditKeySchedule`에서 조회합니다. V1 `AuditConfig`는 별도로 저장된 V1 호환 설정을 반환합니다. `show-disclosure-pubkey`는 user/self-view disclosure helper이며 initial audit key 생성에 사용하면 안 됩니다.

### V4 export 복원과 reserve 체크포인트

새 V4 export는 등록된 모든 denom의 reserve 행을 기록합니다. 미사용 denom도 `0/0`으로 기록됩니다. 기본 복원은 입력의 자산 등록부와 reserve 행을 대조하므로 등록부가 보존된 백업에서 reserve 행 하나가 빠져도 거부합니다. 등록부와 해당 reserve 행을 함께 삭제했거나, 누계를 바꾸고 유효한 담보를 맞춘 입력은 구조 검사만으로 구별할 수 없습니다. V4 scan 요약에는 denom과 금액이 없으며, 은행 잔액에는 잉여금이 포함될 수 있습니다.

이전 V4 exporter는 미사용 denom의 행을 생략했습니다. 이처럼 행이 일부 생략된 기존 백업은 신뢰하는 원 체인의 동일 높이 자료에서 별도로 구한 reserve 체크포인트로 복원할 수 있습니다. 체크포인트를 설정하면 모든 행이 있는 입력에도 같은 대조를 적용합니다. 새 체인 초기화에는 체크포인트가 필요 없습니다.

1. 신뢰하는 원본 V4 export에서 `clairveild validate /path/to/source-genesis.json --print-reserve-checkpoint`를 실행해 마지막 줄의 64자리 16진수 값을 별도로 보관합니다. 이전 형식의 원본을 보유하지 않은 경우에는 인증한 원 DB나 아카이브의 커밋 높이 `restart_height - 1`에서 새 export를 만들어 사용할 수 있습니다. 새 exporter가 `0/0` 행을 채운 체크포인트는 기존 sparse 파일의 값과 다르므로, 새 export의 체크포인트를 사용할 때는 그 새 export를 복원 후보로 사용합니다. 복원 후보에서 계산한 값만으로 원본의 완전성을 입증할 수 없습니다.
2. `clairveild validate /path/to/restore-genesis.json --trusted-reserve-checkpoint HEX`로 동일한 값을 대조합니다. 노드의 `--audit-config` JSON에 `"trusted_restore_reserve_checkpoint": "HEX"`를 넣으면 실제 초기화 시에도 불일치 또는 필수 체크포인트 부재로 복원이 중단됩니다. 별도 호스트는 동일한 32바이트 SHA-256 다이제스트를 `AuditRuntimeConfig.TrustedRestoreReserveCheckpoint`로 전달합니다.
3. 체크포인트가 고정하는 투영은 `clairveil/v4/reserve-restore/checkpoint/v1` 도메인, chain ID와 `network_nonce32`의 네트워크 다이제스트, `initial_height`, `restart_height`, 정렬된 자산 등록부의 각 `canonical_denom`과 `asset_id`, 정렬된 reserve 행의 각 `canonical_denom`, `total_deposited`, `total_withdrawn`입니다. bank 잔액, scan record, 키 이력, 나머지 genesis 모듈은 투영에 포함되지 않습니다. 전체 genesis의 진본성은 신뢰하는 원 체인 자료로 별도 확인해야 합니다.

### 6.1 Audit private key custody

Clairveil은 public initial key/PoP를 입력받고 original successful transaction과 execution event를 검증하는 external auditor를 제공합니다. Audit private key의 생성, 보관, 접근 통제, epoch 회전, 사고 대응은 downstream production project의 책임입니다.

이 키는 일반 relayer key나 개발용 test key처럼 취급하면 안 됩니다. 유출되면 해당 chain의 mandatory audit disclosure로 암호화된 transfer metadata를 읽을 수 있습니다.

Production-like downstream chain은 최소 아래 정책을 정해야 합니다.

- audit private key 생성 ceremony와 승인자를 정합니다.
- key를 plaintext file, git, docker image, CI variable dump에 두지 않습니다.
- HSM, KMS, Vault, secure enclave, offline custody 중 하나를 선택합니다.
- 누가 어떤 조건에서 disclosure decrypt를 할 수 있는지 역할을 나눕니다.
- decrypt operation audit log와 접근 승인 기록을 남깁니다.
- key rotation과 compromised-key incident response 절차를 문서화합니다.
- local tutorial의 `--keyring-backend test` auditor key는 production custody 예시가 아니라는 점을 운영 문서에 명시합니다.

### 6.2 Wallet storage and prepared payload custody

Clairveil reference CLI는 local wallet note cache와 prepared payload/proof JSON을 `0600` file permission으로 저장합니다. 이것은 sample chain과 개발 환경에는 실용적인 기본값이지만, web wallet 또는 production wallet의 encrypted storage 정책을 대체하지 않습니다.

Downstream wallet은 아래 데이터를 privacy-sensitive local data로 분류해야 합니다.

- root seed 또는 root signer material
- spend/view/disclosure secret
- local note cache
- note amount, randomness, nullifier, merkle path
- prepared transfer payload
- prepared withdraw prover payload
- disclosure plaintext와 decrypted report

Web wallet 또는 external wallet SDK는 최소 아래를 정해야 합니다.

- browser storage에 그대로 plaintext note DB를 두지 않을지 결정합니다.
- password-derived key, platform keystore, hardware wallet, secure enclave, server-side KMS 등 storage encryption 방식을 선택합니다.
- prepared payload를 remote prover에 보낼 때 사용자가 어떤 metadata를 prover에 맡기는지 threat model에 포함합니다.
- telemetry, crash report, debug log에 payload body, bearer token, seed, disclosure plaintext가 들어가지 않게 redaction policy를 둡니다.

## 7. ZK artifact 런타임 설정

Node와 prover는 같은 identity-pinned artifact directory를 사용해야 합니다.

```bash
clairveild start \
  --audit-config /path/to/audit-config.json \
  --audit-artifacts /path/to/zk_artifacts

CLAIRVEIL_PRIVACY_ZK_ARTIFACT_DIR=/path/to/zk_artifacts clairveil-proverd
```

artifact checksum env 파일을 만들려면 아래 명령을 사용합니다.

```bash
go run ./cmd/clairveil-setup \
  --out /path/to/zk_artifacts --development

```

현재 development 순서는 `privacy-note-v1-u128-audit-field-v2`: `deposit-audit-field-u128-v1`, `spend-audit-field-u128-v1`, `joinsplit-2x2-audit-field-u128-v1`, `batch-joinsplit-16x32-audit-field-u128-v1`입니다. Validator는 exact consensus identity 비교 뒤 matching VK 네 개를 load하고 prover는 선택한 R1CS/PK pair를 lazy load합니다. `clairveil-setup`은 `--out`, `--development`만 지원합니다. 이전 `--circuit`/`--overwrite` 절차와 batch artifact measurement는 현재 runtime evidence가 아닌 legacy record입니다.

Node startup은 manifest와 consensus circuit identity를 자동으로 검증합니다. Generated checksum env file은 external release tooling에서 사용할 수 있지만 필수 `CLAIRVEIL_PRIVACY_ZK_PREFLIGHT_MODE` runtime switch는 없습니다.

## 8. CLI/API 연결

downstream daemon은 root command에 module tx/query command를 노출해야 합니다. privacy module의 `AppModuleBasic`은 아래 command를 제공합니다.

```go
privacy.AppModuleBasic{AuditRuntime: true}.GetTxCmd()
privacy.AppModuleBasic{AuditRuntime: true}.GetQueryCmd()
```

현재 사용자-facing tx CLI에서 확인해야 하는 주요 command는 아래입니다.

```text
tx privacy show-address
tx privacy show-view-key
tx privacy show-disclosure-pubkey
tx privacy deposit
tx privacy transfer
tx privacy decode-transfer-disclosure
tx privacy list-notes
tx privacy withdraw
tx privacy prepare-withdraw
tx privacy relay-withdraw
tx privacy transfer-batch
tx privacy transfer-batch-16x32
tx privacy prepare-batch-transfer
tx privacy prove-batch-transfer
tx privacy broadcast-batch-transfer
```

Current one-proof V2 batch submission은 `clairveil.privacy.v2.MsgBatchTransfer`와 공통 companion prover route `POST /v2/prover/audit-field`를 사용합니다. 기존 `/v1/proofs/batch-transfer` route와 V1 staged contract는 보존 문서/fixture이며 live fallback endpoint가 아닙니다. `transfer-batch`는 각각의 2x2 proof를 가진 독립적인 V2 `clairveil.privacy.v2.MsgTransfer` 여러 개를 하나의 Cosmos transaction으로 보냅니다.

현재 query CLI로 직접 노출된 command는 아래입니다.

```text
query privacy check-nullifier
query privacy reserve uclair
```

나머지 V1 wallet scan/tree/reserve/asset query는 gRPC/HTTP gateway로 제공됩니다. V2 audit runtime은 `audit/configuration`, `audit/key_schedule`, `audit/keys/{epoch}`를 별도로 제공합니다. Downstream chain에서 운영자 CLI가 필요하면 V1 wallet과 V2 audit contract를 한 version으로 합치지 말고 wrapper를 추가합니다.

## 9. Downstream 테스트 순서

### 9.1 Deposit proof 획득 경계

`/v1/prover/deposit`은 공식 current remote route가 아닌 보존 legacy 문서입니다. 유일한 live route는 [현재 HTTP API](clairveil-proverd-http-api-kr.md#현재-route)의 `POST /v2/prover/audit-field`입니다. Complete witness/PI23 경계는 V2 message 전 local artifact-identity verification을 요구하며 deployment는 ad-hoc handler 대신 auth/admission/no-store 공통 경계를 보존합니다.

처음부터 target chain의 모든 기능과 섞지 말고 아래 순서로 올리는 것을 권장합니다.

1. 수동 native V2 flow 또는 작동하는 다른 audited harness의 기록을 남깁니다. 현재 checkout에는 end-to-end native V2 증적을 제공하는 Make target이 없습니다.
2. Downstream app에 module import와 app wiring만 추가합니다.
3. Downstream node에서 `init`, genesis account, gentx, collect-gentxs, `start`가 되는지 확인합니다.
4. Public V4 audit configuration으로 initialize한 뒤 첫 block 이후 V2 `audit/configuration`, `audit/key_schedule`, `audit/keys/{epoch}`를 확인합니다.
5. Downstream CLI로 `show-address`, `deposit`, `list-notes`를 먼저 검증합니다.
6. gRPC/HTTP gateway로 `tree_state`, `events`, `scan_events`, `merkle_path`, `disclosure_config`, `circuit_config`, `reserve/{denom=**}`, `assets/by_denom/{canonical_denom=**}`, `assets/by_id`, `privacy_scan`, `commitment_paths_at_root`, `nullifier/{nullifier}`, `nullifiers`가 정상 응답하는지 확인합니다.
7. `transfer`와 `decode-transfer-disclosure`로 user disclosure와 audit disclosure를 검증합니다.
8. `withdraw`, `prepare-withdraw`, `relay-withdraw`로 direct/relayed withdraw를 검증합니다.
9. 마지막에 EVM/policy/precompile 연동 e2e를 추가하고 actor provenance, fixed escrow, exact `msg.value`/native-denom binding, trusted deposit 성공 뒤 outer rollback을 검증합니다.
10. Web wallet 또는 JS SDK가 local note storage encryption, remote prover timeout/auth, disclosure verification을 자체 테스트로 검증합니다.
11. Downstream `MsgBatchTransfer` adapter를 작성하기 전에 `TestBatchTransferDirectCoreIntegration`, `TestBatchTransferCoreRejectionsAndAtomicScanFailure`, `TestCrossMessageNullifierFailureRollsBackWholeCosmosTxCache`를 실행합니다.

## 10. 자주 깨지는 지점

- Proto package, generated Go package, service descriptor가 서로 어긋나면 Msg service registration 또는 signing에서 실패합니다.
- root command의 client context에 `TxConfig`가 설정되지 않으면 gentx/signing 계열 command가 깨질 수 있습니다.
- node 시작 직후 첫 블록 전에는 privacy tx가 `invalid height`로 실패할 수 있으므로 e2e harness는 첫 블록을 기다려야 합니다.
- Public initial audit key/PoP 또는 active epoch history가 없으면 V2 asset transaction이 valid audit authorization을 얻을 수 없습니다.
- Audit epoch private key를 개발용 keyring/test mnemonic 기준으로 운영하면 custody boundary가 무너집니다.
- web wallet이 note cache나 prepared payload를 plaintext browser storage와 telemetry에 남기면 shielded UX의 실질 privacy가 크게 약해집니다.
- module account 권한 또는 blocked address 정책이 잘못되면 deposit/withdraw bank transfer가 실패합니다.
- direct bank send 또는 manual top-up이 기록된 deposit/withdraw accounting과 맞지 않으면 `reserve/{denom=**}`이 `invariant_holds=false`를 반환합니다.
- downstream denom을 바꾸면 tutorial, smoke script, JS SDK fixture, conformance vector의 denom도 같이 바꿔야 합니다.
- Genesis/state가 아직 three-circuit descriptor만 pin하거나 local artifact에 batch VK가 없으면 startup/readiness가 실패해야 합니다. `MsgBatchTransfer`를 켜기 위해 identity check를 우회하면 안 됩니다.

## 11. 완료 기준

Downstream 통합은 아래가 모두 통과하면 1차 완료로 봅니다.

- downstream daemon이 privacy store, keeper, module, query gateway, tx command를 포함해서 build됩니다.
- genesis에 작은 V4 privacy metadata와 public initial audit key/PoP가 들어갑니다.
- local single-node에서 deposit, transfer, disclosure decode, withdraw가 모두 통과합니다.
- V1 wallet scan/tree/reserve/asset query와 별도 V2 audit configuration/key-schedule/key-history query가 정상 응답합니다.
- Four-circuit identity, batch development artifact readiness, direct core integration, deterministic gas, atomic rollback, typed scan/minimal-event test가 통과합니다.
- Integration record는 구현된 batch integration용 Go SDK/prover/wallet/payroll/CLI reference surface와 downstream product가 맡을 작업을 구분하고, formal production artifact는 제공되지 않음을 명시합니다.
- Audit epoch private-key custody와 governance rotation policy가 production 운영 문서에 반영되어 있습니다.
- wallet storage encryption과 remote prover privacy policy가 JS/TS SDK 또는 web wallet 설계 문서에 반영되어 있습니다.
- downstream 전용 EVM/policy/precompile 연동은 별도 테스트로 분리되어 있습니다.
- V2 EVM/policy adapter는 `DepositWithFunderV2`만 사용하고 Creator/value/fixed escrow를 인증하며 delegated collector decode/receipt verification과 outer state/event rollback을 입증합니다. Legacy V1 `DepositWithFunder` path는 audit runtime에서 계속 비활성입니다.
