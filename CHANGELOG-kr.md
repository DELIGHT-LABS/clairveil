# 변경 기록

Clairveil의 주요 변경 사항은 이 파일에 기록합니다.

[Release versioning rules](CONTRIBUTING-kr.md#release-versioning-rules)는 repository maintainer instructions에서 관리합니다. Release 내용과 검증 범위는 [selected-path manifest](scripts/release-pack-paths.txt)와 [required-file manifest](scripts/release-pack-required-files.txt)가 정의합니다.

## v0.7.0 - 2026-11-30

### Suite 3 및 downstream 호환성

- Suite 3은 HorizenLabs BN254 Poseidon2 상수를 고정하고 회로 집합 `privacy-note-v1-u128-audit-field-v2`를 사용합니다. 레퍼런스 노드는 새 Suite 3 privacy genesis로 시작합니다. 기존 Suite 2 privacy 상태를 유지하는 체인은 바이너리 교체와 함께 업그레이드 높이에 실행할 상태 전이를 직접 구현해야 합니다.
- 네 회로에 맞는 새 R1CS·proving key·verifying key와 동일한 manifest를 배포합니다. 검증인에게는 manifest와 verifying key가 필요합니다. 기존 감사 키 쌍을 유지하려면 Suite 3 `KeyID`를 파생하고 네트워크·epoch·활성화 높이에 맞는 소유 증명을 새로 생성합니다. 준비한 증명 작업은 다시 생성하고 새 privacy 상태의 지갑·스캔 캐시를 분리합니다. V2 API, envelope 배치, 개별 회로 ID와 PI23 스키마의 인터페이스는 호환됩니다. [운영 가이드](docs/clairveil-operations-guide-kr.md)
- Go 모듈은 `github.com/DELIGHT-LABS/clairveil v0.7.0`으로 고정하고 Go 1.26.11 이상으로 빌드합니다. 호스트는 신뢰한 epoch 1의 `ExpectedInitialAuditKey`를 설정하고 복원 시 키 이력과 준비금 담보를 검증합니다. 미사용 denom의 준비금 행이 생략된 구형 V4 export에는 별도로 신뢰한 준비금 체크포인트가 필요합니다. 공개 `app.NewAnteHandler`가 수수료 검사와 차감을 수행하므로 이 함수를 쓰는 호스트는 수수료의 중복 차감 여부를 확인해야 합니다. [Cosmos 통합 가이드](docs/clairveil-downstream-cosmos-integration-guide-kr.md)

### Keeper, prover 및 클라이언트

- `NewAuditAppModule`로 런타임 초기화 전에 감사 서비스를 등록하고 DB나 스냅샷을 로드한 뒤 런타임을 복원할 수 있습니다. EVM 스캔은 `GetMeteredAuditScanPageV2`로 암호 연산 전 가스를 차감합니다. 스캔 페이지가 바이트 한도에 도달해도 다음 조회에 필요한 커서가 보존됩니다.
- HTTP prover는 숫자 loopback IP 이외의 주소에 bind할 때 `CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN`을 요구합니다. 토큰을 설정하면 health·readiness·metrics 경로에도 적용됩니다. 커스텀 prover는 로컬에서 검증한 아티팩트 manifest에 응답을 결합합니다. [Prover HTTP API](docs/clairveil-proverd-http-api-kr.md)
- 지갑은 chain ID와 genesis hash로 스캔 캐시를 구분합니다. CLI는 단계별 배치의 만료 설정을 적용하고 공개용 개인키를 직접 입력할 때 `--disclosure-privkey-stdin`을 사용합니다. 실제 급여 정산은 거래와 지급별 증거를 대조하고, 모순된 영수증을 검토 대상으로 보존하며 부분 정산을 이어갑니다. `clairveil-payrolld`는 `-mode live` 또는 `-mode simulated`를 명시하고 모드별 장부를 분리해야 합니다. [CLI 사용법](docs/clairveil-cli-reference-kr.md)

### 릴리스 범위

- 공개 상태는 `PUBLICATION_READY_EXPERIMENTAL`이며 아티팩트는 개발용입니다. 운영용 trusted setup, 외부 암호감사, downstream 배포 검증은 별도 단계입니다. 취약점 정책은 Cosmos SDK의 로컬 ASCII 키 armor에 한해 조건부 예외 `GO-2026-5932` 한 건을 유지합니다. [보안 정책](SECURITY-kr.md)

## v0.6.1 - 2026-09-27

### Changed

- v0.6.0의 uint128 전환에 v0.5.2/v0.5.3 유지보수 변경과 이후 CLI 수정을 통합했습니다. Shielded note/disclosure 금액과 각 operation의 보존되는 입력·출력 합계는 `2^128-1` 이내입니다. Wallet·payroll·audit·누적 deposit/withdraw 총액은 임의 정밀도를 유지하고, 현재 pool liability와 bank 잔액에는 기존 256-bit 상한을 유지합니다.
- Native note 필드는 checked `Amount128` 연산을 사용합니다. Note/disclosure 금액은 `privacy-fixed-v2`의 16-byte big-endian이며, local wallet 파일은 version `3`과 decimal string 금액을 사용합니다. CLI note JSON도 문자열 금액을 사용하고 `list-notes`는 `spendable_by_asset`을 제공하며 `total_spendable`은 spendable 자산이 하나일 때만 표시합니다.
- Circuit set은 `privacy-note-v1-u128-audit-field-v1`과 네 `*-audit-field-u128-v1` circuit ID입니다. v0.5.x 대비 uint128 전환으로 artifact와 public-input schema hash가 바뀝니다. v0.6.0 대비 uint128 public-input schema는 같지만, 0 deposit 회로 제약과 새 setup artifact로 artifact identity가 바뀝니다. Prover route `/v2/prover/audit-field`, envelope version `v1`, PI23 순서·개수는 유지합니다.
- CLI `--auto-dummy` 준비를 같은 denom의 0 금액 V2 deposit으로 변경했습니다. Shielded input을 소비하지 않으며 재스캔, local/remote proving과 거래 수수료는 유지합니다.

### Added

- 폐기할 context에서 실제 asset 검증·실행을 수행하는 trusted host용 `Keeper.WithAuditAssetSimulation`과 임시 provenance, host의 폐기 책임을 유지합니다.
- Auditor의 note·withdrawal 결과에 `FundingRootDeposits`를 유지해 양수 가치의 자금 출처와 전체 `RootDeposits` 연결 이력을 구분합니다. 0 note의 이력과 기록 누락 검사도 유지합니다.

### Fixed

- Native V2 deposit과 `Keeper.DepositWithFunderV2`는 0 금액을 허용합니다. 실제 bank 송금만 생략하며 proof·audit payload, endpoint·reserve 검사, gas, note·scan 생성과 실패 시 원자적 롤백은 유지합니다. Withdraw는 계속 양수여야 하며 0 deposit의 Creator/funder 정보는 자금 출처를 의미하지 않습니다.
- CLI의 고정 8초 준비 대기를 재스캔 전 transaction hash의 블록 포함·실행 성공 확인으로 바꿨습니다. 최대 2분 대기하며 취소할 수 있습니다. 연결 노드의 transaction index가 필요하고 실패·timeout 시 자동 재방송하지 않습니다.
- Payroll 잔액이 충분해도 operation 상한 이내 입력 조합을 만들 수 없으면 note preparation 필요로 보고하고 합계가 넘치는 입력 후보는 건너뜁니다. Fixture 검증, prover benchmark manifest, CLI 초기화 안내와 양쪽 언어 문서를 금액·artifact 계약에 맞추고 오래된 audit-field 주석을 수정했습니다.

### Removed

- 폐기된 선택적 JoinSplit artifact 생성기를 제거했습니다. 과거 NoteV1 rotation 검증은 두 artifact 디렉터리를 명시해야 하며, 현재 V2 묶음은 운영 가이드의 전체 development setup을 사용합니다.

### Handoff Notes

- `github.com/DELIGHT-LABS/clairveil v0.6.1`을 고정하고 기존 `uint64` 필드를 사용하던 SDK 코드를 `Amount128`에 맞춰 다시 빌드합니다. JS에서는 decimal string과 `bigint`를 사용하며 기존 공개 `big.Int` 입력은 유지합니다.
- Uint128과 0 deposit을 함께 지원하도록 이 source에서 새 전체 artifact bundle을 생성하고 fresh genesis에 manifest identity를 연결해야 합니다. v0.5.x와 v0.6.0 artifact 모두 호환되지 않습니다. 이전 wallet/scan cache와 prepared payload/proof job은 폐기해야 하며 구형 wallet/payload decoder나 in-place migration은 제공하지 않습니다.
- v0.6.1이 v0.6.0을 대체하며 v0.6.0 버전은 재사용하지 않습니다. v0.5.3 원본 tag, commit, Release와 asset은 유지합니다. 아래 과거 항목은 각 원본 릴리즈의 사실을 기록합니다.

### Known Risk

- Clairveil은 계속 `PUBLICATION_READY_EXPERIMENTAL`입니다. Audit-field artifact는 development-grade이며 formal trusted setup, 외부 ZK/security audit, signed production artifact 배포, 키 관리와 downstream production 검증은 이번 release 범위 밖입니다. [SECURITY-kr.md](SECURITY-kr.md)의 dependency exception도 유지합니다.

## v0.6.0 - 2026-09-26

### Changed

- Shielded note와 disclosure 금액을 unsigned 128-bit 정수로 확장했습니다. 공개 deposit/withdraw의 양수 조건을 유지하며 각 operation의 입력·출력 합계는 `2^128-1` 이내이고 서로 같아야 합니다.
- Native note 금액에 checked `Amount128` 연산을 적용하고 wallet·payroll·audit·누적 reserve 총액은 임의 정밀도를 유지합니다. 현재 pool liability와 bank 잔액에만 기존 256-bit 상한을 적용합니다.
- Note/disclosure 금액 인코딩을 `privacy-fixed-v2`의 16-byte big-endian으로, local wallet 파일을 decimal string 금액의 version `3`으로 변경했습니다. CLI note JSON도 문자열 금액을 사용하며 `list-notes`는 `spendable_by_asset`을 제공합니다. `total_spendable`은 spendable 자산이 하나일 때만 표시합니다.
- Audit circuit identity를 `privacy-note-v1-u128-audit-field-v1`과 네 `*-audit-field-u128-v1` circuit ID로 변경했습니다. Prover route `/v2/prover/audit-field`, envelope version `v1`, PI23 순서·개수는 유지하며 artifact와 public-input schema hash는 바뀝니다.

### Fixed

- Payroll 잔액이 충분해도 operation 상한 이내 입력 조합을 만들 수 없으면 note preparation 필요로 보고하고, 합계가 넘치는 입력 후보는 건너뜁니다.
- Static fixture 검증, prover benchmark manifest 처리, CLI 초기화 안내와 양쪽 언어 문서를 현재 금액·artifact 계약에 맞췄습니다.

### Handoff Notes

- `github.com/DELIGHT-LABS/clairveil v0.6.0`을 고정하고 기존 `uint64` 금액 필드를 사용하던 SDK 코드를 `Amount128`에 맞춰 다시 빌드합니다. JS에서는 decimal string과 `bigint`를 사용합니다. 기존 공개 `big.Int` 입력은 유지합니다.
- 새 circuit identity와 이에 맞춰 재생성한 artifact로 fresh genesis에서 시작합니다. 이전 wallet/scan cache와 prepared payload/proof job은 폐기해야 하며 구형 wallet/payload decoder나 in-place migration은 제공하지 않습니다.

### Known Risk

- Clairveil은 계속 `PUBLICATION_READY_EXPERIMENTAL`입니다. Audit-field artifact는 development-grade이며 formal trusted setup, 외부 ZK/security audit, signed production artifact 배포, 키 관리와 downstream production 검증은 이번 release 범위 밖입니다. [SECURITY-kr.md](SECURITY-kr.md)에 기록한 dependency exception도 유지합니다.

## v0.5.3 - 2026-09-27

### Fixed

- Native V2 deposit과 `Keeper.DepositWithFunderV2`의 0 입금을 복원했습니다. 실제 bank 송금만 생략하고 proof·audit payload 검증, endpoint·reserve 검사, gas 부과, note·scan 생성과 실패 시 원자적 롤백은 유지합니다. Withdraw는 계속 양수 금액을 요구합니다.
- Auditor의 note·withdrawal 결과에 `FundingRootDeposits`를 추가해 양수 가치의 출처와 전체 `RootDeposits` 연결 이력을 구분합니다. 0 note는 원금 출처로 표시하지 않으면서 이력과 기록 누락 검사를 유지합니다.
- 기존 자동 self batch transfer 방식을 유지하면서 CLI dummy note 안내를 수정했습니다.

### Handoff Notes

- v0.5.2 기반 유지보수 릴리즈이며 v0.6.0 변경은 포함하지 않습니다. Downstream은 `github.com/DELIGHT-LABS/clairveil v0.5.3`을 고정해야 합니다. Transaction wire와 persisted state schema는 유지되며 감사 보고서에는 `FundingRootDeposits` 필드가 추가됩니다.
- **ZK artifacts:** deposit 감사 회로의 non-zero 제약 제거로 R1CS/PK/VK 호환성이 바뀝니다. [운영 가이드](docs/clairveil-operations-guide-kr.md)에 따라 이 source에서 새 묶음을 생성하고 fresh genesis에 manifest identity를 연결해야 합니다. 기존 deposit artifact로는 0 입금을 증명할 수 없으며 in-place 회로 migration은 제공하지 않습니다. 개발용 artifact 사용 조건과 `PUBLICATION_READY_EXPERIMENTAL` 릴리즈 상태는 유지됩니다.

## v0.5.2 - 2026-09-26

### Added

- SDK flag나 transaction bytes 위조 없이 폐기할 context에서 실제 asset 검증·실행을 수행하는 trusted host용 `Keeper.WithAuditAssetSimulation`을 추가하고 임시 provenance와 host의 폐기 책임을 문서화했습니다.

## v0.5.1 - 2026-09-22

### Fixed

- Go module archive가 Windows 호환 module path 검사를 통과하도록 audit-field 보조 source 파일명을 바꾸고 security workflow를 Go `1.25.13` release toolchain과 정렬했습니다.
- Internal context marker는 private로 유지하면서 downstream V4 app 초기화에 사용할 public `privacy.RunAuditGenesis`와 `privacy.ComputeAuditGenesisAnchor` helper를 추가했습니다.

### Handoff Notes

- Downstream V4 app은 atomic `CacheContext` 안에서 public genesis helper를 사용하고 `github.com/DELIGHT-LABS/clairveil v0.5.1`을 고정해야 합니다. 회로, proof key, transaction wire migration은 필요하지 않습니다.

## v0.5.0 - 2026-09-22

### Added

- 현재 one-proof reservation, durable worker, reconciliation, policy, wallet, downstream acceptance contract를 통합한 영문/한글 reference payroll/control-plane handoff를 추가했습니다.

### Changed

- 역할별 문서 진입점을 추가하고 JS SDK handoff에 retry/failover 및 payroll/wallet contract를 보강했으며, testing/operations/maintenance/release-pack metadata에서 static, live one-proof, legacy regression, actual-capacity gate를 명시적으로 구분했습니다.
- Replay/archive 중심 audit runtime을 작은 public V4 genesis metadata, native Cosmos init/start/export/upgrade state, V2 asset/governance audit-management message, original successful transaction과 execution event에서 provenance를 파생하는 external auditor로 교체했습니다.
- Live proving을 `POST /v2/prover/audit-field`로 통합하고 NoteV1, V1 prover contract, batch/payroll code, fixture를 live fallback route가 아닌 역사적 compatibility evidence로 명시했습니다.
- `make release-check`를 CI, vulnerability, static legacy batch conformance, static/unit/synthetic readiness gate로 제한했습니다. Live V2와 capacity 증적은 별도로 문서화한 native harness에서 확보해야 합니다.

### Removed

- 깨진 localnet/E2E wrapper, 이에 의존하던 V1 localnet/latency benchmark entrypoint, legacy live payroll script를 제거했습니다. Static fixture, simulation, benchmark consumer, historical report family는 current V2 실행 경로로 광고하지 않은 채 보존합니다.

### Fixed

- Native bootstrap, audit configuration/artifact wiring, nonce/initial-height/key/circuit 자동 조회에 맞춰 user-facing documentation을 교정했습니다.
- 구형 live smoke entrypoint를 제거하고 보존 static/simulation gate의 `RUN_LOCALNET`을 fail closed로 바꾸며 `release-check`와 live V2 증적을 분리했습니다. Static batch fixture gate는 계속 사용할 수 있습니다.

### Security

- `deposit`, `transfer`, `batch transfer`, `withdraw`에 proof-bound audit-field 검증과 원자적 적용을 추가했습니다. 거버넌스는 privacy 자산 거래를 실행할 수 없고 audit key 및 비상 관리 명령은 계속 실행할 수 있습니다.
- 신뢰된 `Keeper.DepositWithFunderV2` surface를 추가했습니다. `MsgDeposit.Creator`는 proof-bound provenance principal로 유지하고 검증된 downstream funder만 차감하며 delegated audit 수집에 필요한 bounded canonical message를 event에 남깁니다.
- Release toolchain을 Go `1.25.13`으로 올리고 grpc, x/text, webtransport, DTLS를 수정 버전으로 갱신했습니다. 이제 vulnerability gate에는 명시적으로 추적하는 downstream risk만 남습니다.

### Known Risk

- Clairveil은 계속 `PUBLICATION_READY_EXPERIMENTAL`이며 `PRODUCTION_RELEASE_READY`가 아닙니다. Formal trusted setup, 외부 ZK/security audit, signed production artifact distribution, chain-specific migration, production wallet storage, audit-key custody, downstream product validation은 이번 release 범위 밖입니다.
- 현재 audit-field artifact bundle은 development-grade입니다. EVM downstream은 wrapper decoding, receipt-success verification, caller/value/escrow binding, outer rollback boundary를 제공해야 하며 기본 `clairveil-auditor`에는 이 EVM 연결이 없습니다.

### Handoff Notes

- 이번 release는 V4 audit configuration과 현재 audit-field circuit identity를 사용합니다. 호환되지 않는 이전 genesis에서 업그레이드하는 downstream chain은 fresh genesis/reset을 사용하고 old note, scan, prepared-proof, artifact cache를 폐기한 뒤 rescan해야 합니다. Legacy in-place migration은 제공하지 않습니다.
- Delegated deposit을 사용하는 downstream은 신뢰된 adapter에서만 `DepositWithFunderV2`를 호출하고 `github.com/DELIGHT-LABS/clairveil v0.5.0`을 고정해야 합니다. Native `MsgDeposit` protobuf, CLI, 일반 `MsgServer.Deposit` 경로는 계속 사용할 수 있습니다.
- `make release-check`는 static, unit, synthetic, legacy conformance 증적을 제공합니다. Live V2와 capacity 증적은 별도로 문서화한 주장으로 유지됩니다.

## v0.4.0 - 2026-08-02

### Added

- Language-neutral, versioned `POST /v1/prover/deposit` API와 canonical general/deposit HTTP 문서, 전용 JSON Schema, Go conformance fixture를 추가했습니다.

### Changed

- 모든 proof route에서 제공된 `Content-Type`을 일관되게 검증하되 기존 `v1` client를 위해 누락 호환성을 유지하고, post-validation `proof_failed` response를 HTTP `400`에서 `500`으로 교정했습니다. 해당 failure를 request error로 분류하던 downstream client는 분류를 갱신해야 합니다.
- Deposit API와 common HTTP-policy 교정은 circuit artifact, chain transaction wire contract, success request/response version, `ErrorResponseVersion=v1`을 변경하지 않습니다.
- Architecture, remote prover, JS SDK handoff, client checklist, security review의 current-contract inventory를 네 proof route와 route-specific response binding에 맞게 정렬했습니다.

### Fixed

- 깨끗한 지원 환경에서 `make ci`와 `make release-check`를 차단하던 미선언 Python `jsonschema` 의존성을 제거했습니다. 이제 repository는 필수 Go toolchain으로 language-neutral Draft 2020-12 prover schema와 positive/negative conformance case를 검증합니다.
- Health/readiness route 및 circuit inventory를 configured `ProverSet`에서 산출하여 compatibility constructor가 사용할 수 없는 deposit 또는 batch capability를 광고하지 않게 했습니다.
- Proof request body를 읽기 전에 반복, comma-separated, empty 또는 그 밖의 ambiguous `Content-Encoding` field를 거부하고, 문서의 `make examples` command inventory를 Makefile과 정렬했습니다.

### Security

- Repository `govulncheck` gate의 reachable `GO-2026-6061`, `GO-2026-5158`를 해소하기 위해 `google.golang.org/grpc`를 `v1.82.1`, `go.opentelemetry.io/otel` core module을 `v1.44.0`으로 갱신했습니다.
- Policy-approved finding이 partial output에 있어도 scan/usage failure를 통과시키지 못하도록 JSON `govulncheck` policy wrapper가 모든 nonzero scanner status를 거부하게 강화했습니다.
- Example DApp의 direct `esbuild` development dependency를 `v0.28.1`로 갱신하고 committed browser bundle을 재생성하여 Windows development-server 경로의 `GHSA-g7r4-m6w7-qqqr`을 해소하고 `npm audit` 결과를 zero-finding으로 복원했습니다.

### Known Risk

- Clairveil은 계속 `PUBLICATION_READY_EXPERIMENTAL`이며 `PRODUCTION_RELEASE_READY`가 아닙니다. Formal trusted setup, 외부 ZK/security audit, signed production artifact distribution, chain-specific migration, production wallet storage, audit-key custody, downstream product validation은 이번 release 범위 밖입니다.
- Deposit proof request에는 민감한 witness data가 포함됩니다. Remote deployment는 production profile의 TLS/auth, bounded admission/body limit, timeout, redacted logging, `no-store`, process-isolation 지침을 유지해야 합니다.

### Handoff Notes

- `POST /v1/prover/deposit`을 도입하는 downstream client는 `MsgDeposit`을 조립하기 전에 response version, commitment, proof를 검증하고 encrypted note와 transaction metadata는 prover request 밖에 유지해야 합니다.
- 모든 proof-route client는 제공된 `Content-Type`이 `application/json`이 아니면 unsupported로 처리하고 post-validation `proof_failed`를 HTTP `500` server/proving failure로 분류해야 합니다. 기존 `v1` client의 `Content-Type` 누락은 계속 호환됩니다.
- `v0.3.1` 대비 fresh genesis, circuit artifact rotation, state migration, protobuf regeneration, success-envelope migration은 필요하지 않습니다.

## v0.3.1 - 2026-07-21

### Fixed

- 이미 공개된 `v0.3.0` tag에 누락된 한영 날짜 changelog heading을 추가하고 release documentation, supported-version reference, immutable release packaging metadata를 완성했습니다. `v0.3.0` 대비 Go, protobuf, runtime, state, circuit, wire-contract 변경은 없습니다.

### Handoff Notes

- 이미 `v0.3.0`을 pin한 downstream codebase는 변경 없이 계속 사용할 수 있습니다. `v0.3.1`은 문서화와 release preparation을 포함한 공개 배포이며 검증된 handoff pack과 GitHub release identity로 사용합니다. `v0.3.0` tag는 이동하거나 재사용하지 않습니다.

## v0.3.0 - 2026-07-21

### Added

- `msg.Creator` actor attribution을 유지하면서 explicit validated funder를 canonical deposit transition에서 debit하는 trusted in-process `Keeper.DepositWithFunder` integration surface를 추가했습니다.

### Changed

- Public `MsgDeposit` protobuf, gRPC, CLI, client wire format, actor-as-funder 동작과 기존 gas path를 그대로 유지하고, downstream caller가 core-local rollback과 outer SDK/EVM rollback boundary를 결합할 수 있도록 deposit mutation을 nested cache에서 실행합니다. Explicit-funder bank transfer 검증을 위한 추가 module-balance read는 trusted entry에만 적용합니다.

### Security

- Downstream adapter가 authenticated caller에서 actor를 derive하고 `privacy` module account와 다른 fixed escrow만 funder로 사용하며 deposit amount를 EVM `msg.value` 및 runtime native denom과 정확히 bind하고 이후 policy failure를 atomic하게 rollback해야 함을 문서화했습니다. Trusted Keeper API는 `privacy` module account funder를 거부하고 bank send 후 module balance 증가량을 정확히 검증해 self-transfer 또는 redirected send로 unbacked shielded deposit이 생성되지 않게 합니다.

## v0.2.0 - 2026-07-13

### Added

- Prepared payload/disclosure plaintext `v5`, proof/prover contract `v2`, chain ID, absolute expiry, final owner intent, canonical decoding, disclosure blinding을 포함한 transfer authorization contract를 추가했습니다.
- Domain-separated NoteV1 primitive, `privacy-fixed-v1`, `AssetRegistryV1`, typed scan/path snapshot, bounded prover admission, consensus-pinned circuit identity를 포함한 `privacy-note-v1`/state-version-2 기반을 추가했습니다.
- Production `BatchJoinSplit16x32` chain core와 `MsgBatchTransfer`를 추가하고, 이어서 Go SDK, `POST /v1/proofs/batch-transfer`, scanner, one-proof payroll, CLI, localnet tutorial을 batch integration용 reference surface로 추가했습니다.
- v0.1.0 reference payroll 기반을 durable file/SQLite/PostgreSQL store, live daemon/reconciliation flow, rehearsal evidence, capacity tooling, public-claim eligibility gate로 확장했습니다.
- English/Korean 시작 가이드, 아키텍처, 문서 index, 계획 상태 문서를 추가하고 누락된 영문 payroll/bulk handoff 문서 세 개를 복원했습니다.
- Release-pack 문서/link/언어/tag/file 검증을 위한 `make docs-check`와 단일 required-file manifest를 추가했습니다.

### Changed

- 현재 호환성 기준을 `privacy-note-v1`, privacy state version 2, `privacy-fixed-v1`로 갱신했습니다. 기존 three-circuit development chain은 fresh genesis/reset이 필요하고 old artifact, proof job, prepared payload, note/reservation/scan cache를 폐기한 뒤 rescan해야 합니다.
- Release-pack membership을 `scripts/release-pack-paths.txt`와 `scripts/release-pack-required-files.txt`로 정의하고, superseded bulk phase-1 plan과 중복 working note를 handoff pack에서 제외했습니다.
- Release packaging에서 공개할 수 없는 full-commit CI snapshot과 공개 가능한 annotated exact-SemVer tag를 구분하고, release tag를 manifest commit 및 paired dated changelog heading에 결속하며, 이미 생성한 default archive를 교체하지 않고 검증하고, tracked release metadata와 post-tag external release note를 분리하도록 바꿨습니다.
- Legacy multi-message `transfer-batch`와 one-proof `transfer-batch-16x32`를 문서에서 구분하고 현재 query/prover surface 전체를 기록했습니다.

### Fixed

- Duplicate input/nullifier inflation, global nullifier/commitment collision, disclosure-blinding separation, structured batch-signing secret reuse, non-canonical BN254 alias, atomic rollback regression을 수정했습니다.
- Prover cancellation/failover와 payroll localnet cleanup 경계를 수정하고 CLI/environment 예제를 실제 flag/export checksum 동작과 맞췄습니다.
- Release identity 불일치, 불완전한 archive/checksum pair, fence/comment 안의 가짜 changelog heading, CommonMark link edge case, 존재하지 않는 fragment, 누락된 path manifest를 거부하도록 문서·handoff 검증을 강화하고 smoke port override와 rehearsal 결정을 문서 계약에 맞췄습니다.

### Security

- Security, protocol, chain-core, client-integration gates와 독립 공개 검증을 완료했고 unresolved Critical, High, security-relevant Medium은 없습니다. 처분은 production 승인이 아니라 `PUBLICATION_READY_EXPERIMENTAL`입니다.
- Consensus verifier identity, role-aware artifact loading, bounded proof verification/admission, secret-free validation error, privacy boundary를 넓히는 multi-prover failover의 explicit opt-in을 강제하고 문서화했습니다.

### Known Risk

- Formal trusted setup, 외부 ZK/security audit, signed production artifact distribution, chain-specific migration, production wallet storage, audit-key custody, downstream product validation은 현재 release state 범위 밖입니다.
- 문서화된 `govulncheck` exception은 downstream production project가 다시 평가해야 합니다. `SECURITY-kr.md`를 참고하세요.

### Handoff Notes

- 통합한 exact tag/commit의 문서를 읽고 `RELEASE-MANIFEST.txt`를 검증해야 합니다. 이전 code/artifact와 `HEAD` 문서를 섞으면 안 됩니다.
- External JS/TS/web product는 frozen Go reference contract를 port하고 storage, prover, scan, disclosure, batch end-to-end gate를 자체 통과해야 합니다.

## v0.1.0 - 2026-07-06

### Added

- Dependency-free Node audit-disclosure-key 예제를 추가했습니다.
- Client product, UX, risk-decision, API integration handoff 문서를 추가했습니다.
- Bounded shielded amount, deposit binding proof, reserve accounting query, 갱신된 ZK artifact contract를 추가했습니다.
- Cursor 기반 `scan_events`, batch nullifier query, transfer view tag와 schema/fixture contract를 추가했습니다.
- Scan optimization, sender self-view disclosure, downstream wallet/relayer용 relayed-withdraw handoff contract를 추가했습니다.
- Benchmark reporting, prover/localnet/user-latency/bulk load runner, public-capacity planning evidence를 추가했습니다.
- Note-reservation/reference payroll planner SDK, proof/multi-message broadcast worker, bounded prover pool, localnet transfer-batch harness, bulk benchmark, bulk-readiness gate를 추가했습니다.

### Changed

- `MsgWithdraw`에서 legacy output-note field를 제거했습니다. Client는 dummy output-note 값 없이 proto binding을 다시 생성해야 합니다.
- Scan cursor 저장, empty-page 전진, safe view-tag mismatch fallback, proto/schema/fixture 재생성 요구사항을 문서화했습니다.

### Fixed

- Canonical prover amount/artifact checksum validation, transfer output bound, reservation ownership/rollback, persisted reconciliation error, bulk-readiness failure handling을 보강했습니다.

## v0.0.0 - 2026-05-19

### Added

- 최초 standalone Clairveil privacy core, reference daemon, prover service, fixture, schema, CI, release handoff 문서를 공개했습니다.
- Apache-2.0 license/notice hygiene, release versioning, release note, handoff-pack verification, restore/security guidance, Korean public documentation을 추가했습니다.
- 기본 local reference chain을 위한 `make install`, `make init`을 추가하고 manual walkthrough와 initialization shortcut을 구분했습니다.
