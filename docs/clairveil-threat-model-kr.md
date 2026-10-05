# Clairveil Threat Model

이 문서는 Clairveil repository 자체의 보안 경계를 정리합니다. Clairveil은 production chain이 아니라 reusable `x/privacy` module, reference `clairveild`, companion `clairveil-proverd`, fixture, walkthrough, SDK handoff를 제공하는 standalone privacy core입니다. 실제 production chain, bespoke features 결합, validator 운영, audit epoch-key custody, remote prover 노출 정책은 Clairveil을 가져다 쓰는 downstream project가 결정하고 책임집니다.

> 현재 runtime 범위: live prover surface는 development-only `POST /v2/prover/audit-field`입니다. 아래 NoteV1, batch, `/v1/prover/*` 설명은 current deployment guidance가 아닌 보존 legacy threat-analysis context입니다.

## 1. 기본 가정

- 본 repo의 `clairveild`는 sample/reference chain입니다.
- 외부 프로젝트는 Clairveil을 fork 하거나 `x/privacy`, proto, Go SDK helper, fixture, prover contract를 import 해서 사용합니다.
- `clairveil-proverd`는 local daemon과 remote sidecar 양쪽 모델을 지원하는 reference companion prover입니다.
- local prover, remote prover, browser/WASM prover 중 어떤 배포 모델을 쓸지는 downstream wallet/chain이 결정합니다.
- Audit epoch private key의 custody, 접근 제어, governance rotation, incident response는 downstream production project의 책임입니다.
- 이 문서는 formal third-party audit report가 아니라 repo-grounded threat model입니다.

## 2. Architecture

```mermaid
flowchart LR
  Wallet["Web wallet / JS SDK / CLI"] -->|"query: tree, scan_events, nullifiers, audit config"| Node["clairveild or downstream chain"]
  Wallet -->|"tx: deposit, transfer, withdraw"| Node
  Wallet -->|"optional proof request"| Prover["clairveil-proverd local/remote"]
  Prover -->|"load proving artifacts"| Artifacts["ZK artifacts: R1CS/PK/VK/manifest"]
  Node --> Privacy["x/privacy keeper"]
  Privacy --> State["Commitments, roots, nullifiers, events"]
  Auditor["External auditor operator"] -->|"retained epoch private keys"| Wallet
  Privacy -->|"public initial key and epoch schedule"| Node
```

## 3. 주요 보호 대상

| Asset                                        | 왜 중요한가                                                                        | 본 repo의 처리                                                                                        |
| -------------------------------------------- | ---------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| User root seed, spend/view/disclosure secret | shielded note 소유권과 복호화 권한의 근원                                          | keyring 기반 derivation과 CLI/SDK helper를 제공하지만 production custody는 downstream 책임            |
| Local wallet note cache                      | note amount, randomness, nullifier, scan height를 담을 수 있음                     | JSON file을 `0600`으로 저장하고 corrupt file은 backup 후 reset                                        |
| Prepared transfer/withdraw prover payload    | proof 생성을 위해 note metadata, merkle path, signature, disclosure payload를 포함 | payload hash로 변경 감지, file mode `0600`, remote prover 전달 시 민감 데이터로 취급 필요             |
| Sender self-view disclosure payload          | sender가 보낸 transfer 상세를 복구하는 encrypted metadata                         | target pubkey를 event에 노출하지 않고 digest/payload만 저장, verification helper 제공                |
| Transfer view tag                           | signed canonical transfer effect에는 포함되지만 ownership 증거는 아닌 public 2-byte scan hint | tag를 untrusted hint로 취급하며 안전한 기본 wallet scan은 mismatch에서도 full decrypt 수행 |
| ZK proving/verifying artifacts               | proof 생성/검증 신뢰 기반 | consensus가 circuit set, VK hash, public-input schema digest를 고정하며 local verifier identity가 startup/readiness 전에 일치해야 함 |
| On-chain privacy state                       | commitments, historical roots, nullifiers, indexed privacy events                  | keeper가 canonical field validation, nullifier replay check, Merkle capacity/corrupt-state guard 수행 |
| Audit epoch private key                      | 해당 retained epoch의 V2 envelope 복호화 가능                                       | private-key custody는 downstream 책임, repo는 public key/PoP configuration과 external provenance verification 제공 |
| Prover bearer token                          | remote proof API 접근 제어                                                         | 명시적 loopback IP bind 외에는 env var bearer token 필수, production auth policy는 downstream 책임                      |

## 4. Trust Boundary

| Boundary                          | 신뢰하지 말아야 하는 입력                                                                               | 방어                                                                                                                                    |
| --------------------------------- | ------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| Wallet/CLI to chain tx            | malformed proof/point/signature, duplicate/reused nullifier/commitment, wrong root/chain/expiry/recipient/output/disclosure | canonical decoder, local/global uniqueness, historical-root 재계산, `TransferIntentV2`/`SpendIntentV2`, gas-precharged Groth16 verification |
| Query client to chain             | invalid hex, missing commitment, corrupted tree state, malformed scan cursor/nullifier batch                          | query validation, `Internal` error for invalid Merkle state, bounded event pagination, cursor projection versioning                     |
| Wallet to prover                  | oversized JSON, stale/tampered authority-equivalent witness payload, endpoint correlation | payload/proof hash, body limit, 명시적 loopback IP bind 외에는 bearer auth 필수, default single endpoint/no failover; failover는 explicit opt-in |
| Prover/validator to artifact files | missing/tampered/stale R1CS/PK/VK | exact consensus identity 비교; validator는 VK만 필요하고 prover는 R1CS/PK를 lazy load하며 env checksum은 identity를 override하지 못함 |
| Restore/migration to Merkle state | partial `MerkleNode/*`, missing leaf, oversized rebuild                                                 | fixed-capacity guard, missing leaf/node explicit failure, `docs/clairveil-operations-guide-kr.md#5-merkle-복구-검증` requiring sampled path verification |
| Downstream chain integration      | wrong public initial audit key/PoP, wrong denom/prefix, missing V1/V2 query routes, custom policy conflict | integration guide, reference app, conformance fixture, walkthrough |

## 5. Threat Table

| Threat                                       | Impact                                                           | Current mitigation                                                                                                              | Downstream requirement                                                                                              |
| -------------------------------------------- | ---------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| Reuse an already spent note                  | Double spend attempt                                             | `MsgTransfer` and `MsgWithdraw` reject used nullifiers before state update                                                      | Keep keeper logic unchanged or preserve equivalent invariant during integration                                     |
| 한 transfer 안에서 input/nullifier 또는 output commitment 반복 | input value inflation 또는 state ambiguity | circuit distinctness와 canonical local-set 검사가 global lookup/state write보다 먼저 실행 | circuit/host 검사를 모두 보존 |
| deposit/transfer/genesis import 사이 commitment 재사용 | leaf identity와 scan/state corruption | global commitment index 하나와 duplicate-rejecting append/import | migration도 global uniqueness 검증 |
| transfer output/disclosure/chain/expiry 치환 | owner 의도와 다른 지출 | 단일 owner signature가 final effect-bound `TransferIntentV2`를 인증하고 keeper가 chain/payload digest 재계산 | prover output으로 intent를 재구성하지 않음 |
| withdraw expiry 연장, cross-chain replay, recipient 치환 | unauthorized transparent release | `SpendIntentV2`가 current-context chain domain, raw recipient digest, expiry를 묶고 `block_time >= expiry`에서 거부 | raw recipient byte와 absolute expiry를 그대로 보존 |
| Submit proof for unknown root                | Spend from non-existing tree state                               | keeper checks historical root before proof acceptance                                                                           | Preserve historical root store through migration and snapshot restore                                               |
| Fill or overflow Merkle tree                 | Undefined root/path behavior or consensus risk                   | fixed depth 32 capacity guard, batch capacity check for 2-output transfer, explicit overflow failure                            | Monitor `leaf_count`, `remaining_leaves`, usage thresholds; plan new pool/circuit before exhaustion                 |
| Restore partial Merkle state                 | Path or append may silently use zero sibling if state is corrupt | required leaf/node checks on path/append/rebuild; `docs/clairveil-operations-guide-kr.md#5-merkle-복구-검증` requires sampled path recomputation | Restore `Leaf/*`, `MerkleNode/*`, `CommitmentIndex/*`, `HistoricalRoot/*`, and verify samples before resuming       |
| V2 audit authorization 누락/위조             | Auditor가 asset transition을 검증·복호화할 수 없음                | V2 asset validation이 active epoch/key와 bound authorization envelope를 요구 | Public key/PoP를 initialize하고 governance-controlled epoch history를 보존 |
| 작은 disclosure space dictionary attack 또는 disclosure/note secret separation 위반 | offline metadata recovery 또는 이후 linkability | versioned plaintext가 CSPRNG blinding을 전달하고 `DISCLOSURE-BLINDING-SEPARATION` V1이 slot별 user-vs-note, full-vs-note, full-vs-user inequality와 exact sentinel을 정의하며 production circuit/native/prepared/structured pre-sign validation이 `DBS_*` vector를 거부 | decrypt 후와 signing/proving 전에 검증하고 rotated JoinSplit VK identity를 pin하며 old proof job을 폐기함 (`DISCLOSURE-BLINDING-SEPARATION` 구현 완료) |
| Expose sender self-view target pubkey        | Observers can cluster sender transactions                         | self-view event omits target pubkey and stores only digest/payload                                                              | Do not add static sender disclosure pubkey to downstream event/indexer schemas                                      |
| Treat view tag mismatch as authoritative     | exact byte는 인증되지만 ownership derivation은 circuit constraint가 없는 tag 때문에 wallet이 자기 note를 놓칠 수 있음 | SDK safe default는 tag mismatch에서도 full decrypt하고 skip 동작은 explicit fast mode로만 허용                                  | Web/mobile wallet은 skip-on-mismatch mode를 켜기 전에 recovery/rescan 지원을 유지해야 함                           |
| Expose remote prover without auth/rate limit | DoS, cost abuse, metadata leakage                                | sample service supports body limits, read timeouts, 명시적 loopback IP bind 외에는 bearer auth 필수                                                        | Put remote prover behind TLS, mandatory auth, network ACL, quota/rate limit, monitoring                             |
| Remote prover learns proof payload data      | Privacy metadata exposure to prover operator                     | architecture keeps proof generation separable but payload is still sensitive                                                    | Prefer local prover for high privacy, or treat remote prover as a trusted service with contractual/logging controls |
| ZK artifact tamper/substitution | consensus split 또는 attacker-controlled setup | genesis/state가 ordered descriptor, VK SHA-256, public-input schema SHA-256을 고정하고 mismatch startup/readiness 차단 | signed release와 reproducible provenance도 추가 |
| Compromise audit epoch private key           | 해당 retained epoch envelope를 attacker가 읽을 수 있음            | repo does not custody production private keys | Use HSM/KMS or equivalent, least privilege, governance rotation, break-glass, audit logs |
| Compromise sender disclosure private key     | Sent-transfer self-view payloads become readable by attacker     | self-view uses the same derived disclosure key custody boundary as other disclosure flows                                       | Protect disclosure keys with the same secure storage policy as spend/view material                                  |

## 6. Code Evidence

- `x/privacy/keeper/msg_server.go`: chain/intent witness 재계산, uniqueness/root/expiry 검증, proof gas precharge, failure state atomicity
- `x/privacy/keeper/tree.go`: defines `MerkleDepth`, `MaxMerkleLeaves`, capacity guard, rebuild bound, missing leaf/node checks.
- `x/privacy/keeper/grpc_query.go`: tree/audit/disclosure/circuit/scan/nullifier query를 노출하고 invalid tree state에는 internal error를 반환합니다.
- `x/privacy/types/intent.go`: non-reduced SHA-256 limb, chain/recipient/payload digest, ordered set, `TransferIntentV2`/`SpendIntentV2` contract
- `x/privacy/types/msg.go`: canonical field, local/global commitment/nullifier invariant, view tag, disclosure 구조 검증
- `x/privacy/types/disclosure_blinding.go`, `x/privacy/client/sdk/transfer/payload.go`: secret-free `DBS_*` error contract 정의, separated 2x2 blinding 생성, proving 전 prepared reuse 거부, output/disclosure/ciphertext 확정 후 single owner signature 생성
- `x/privacy/client/sdk/scan/service.go`: view tag를 non-authoritative scan hint로 취급하고 cursor/batch query fallback을 지원합니다.
- `x/privacy/client/sdk/withdraw/prover_payload.go`: validates withdraw prover payload metadata, asset denom/hash, recipient bytes, expiry, and payload hash.
- `x/privacy/client/sdk/disclosure/disclosure.go`: recomputes disclosure digest and verifies asset denom against asset id.
- `x/privacy/client/sdk/proverservice/service.go`: health/readiness, bearer auth(빈 token은 명시적 loopback IP bind에서만 허용), request body limit, server timeout을 제공하는 reference HTTP service입니다.
- `x/privacy/zk/identity.go`, `manifest.go`, `schema.go`: local VK-only verifier identity와 consensus 비교, exact public-input schema 고정

## 7. Residual Risk

- 현재 V2 proof의 audit plaintext/note 관계 및 Aux bytes 결속은 수신자 recovery ciphertext의 복호화 가능성을 보장하지 않습니다. 수신 완료는 수신자가 복호화한 note의 commitment를 출처가 인증된 확정 on-chain output과 대조하고 wallet에 반영한 뒤에만 표시합니다. 체인 거래 성공이나 audit 복호화 성공만으로 이 조건을 대체할 수 없습니다.
- 커스텀 note randomness/reader와 활성 user/full disclosure blinding에는 충분한 entropy의 독립적인 CSPRNG 입력이 필요합니다. 형식·nonzero·inequality·비재사용 검사는 entropy를 입증하지 않으며 비활성 user disclosure의 zero sentinel은 유지합니다. Note secret/randomness를 network 사이에 재사용하면 안 됩니다. 거래의 network binding과 달리 note commitment/nullifier에는 chain domain이 없으며 변경에는 별도 note-version migration이 필요합니다.
- Suite 3는 공개 reference Poseidon2 상수를 고정합니다. 두 field tag를 쓰는 SAFE 초기화와 전체 KDF/AE 구성의 전문 암호 검토는 미완료이며 reference KAT와 단위 테스트는 보안 분석을 대신하지 않습니다. 정확한 검토·version 경계는 [회로 가이드](clairveil-circuits-kr.md)에 있습니다.
- 회로 변경으로 R1CS/PK/VK가 바뀌면 bundle·manifest·consensus identity를 함께 갱신해야 합니다. 기존 상태의 identity를 보존하며 전환하는 절차는 미완료이며 `audit_upgrade.go`의 PreBlocker 연결은 identity rotation 구현이 아닙니다. DB identity를 자동 덮어쓰지 말고 기존 체인 전환은 별도 합의된 migration을 요구합니다.
- Production MPC ceremony와 source→R1CS→PK/VK provenance 검증은 미완료 배포 조건입니다. `clairveil-setup --development`의 single-party setup과 manifest checksum 일치는 이를 대신하거나 audited-source 동등성을 증명하지 않습니다.
- BatchJoinSplit16x32를 포함해 repo가 생성하는 artifact는 development 전용이며 formal trusted setup, production artifact release, external audit를 수행하지 않았습니다.
- `clairveil-proverd` is a reference service. Remote production deployment still needs TLS termination, mandatory authentication, rate limits, abuse monitoring, and secret management.
- Local wallet files and prepared payloads are plaintext JSON with restrictive file permissions. This is acceptable for reference CLI/development, but production wallets should encrypt at rest.
- Health/readiness routes expose service metadata. This is low sensitivity for local samples, but remote deployments should keep them private or behind authenticated internal networks.
- The reference app intentionally excludes downstream EVM, policy module, precompile, IBC, wasm, and chain-specific governance/security policy.

## 8. Downstream Security Gate

Before a downstream project treats Clairveil as production-ready, it should at minimum complete:

1. Decide prover topology: browser/WASM, local daemon, remote sidecar, or hybrid.
2. Define remote prover authentication, TLS, rate limit, timeout, logging, and data-retention policy.
3. Define wallet storage encryption and seed/key derivation custody policy.
4. Audit epoch private-key custody, governance rotation, incident response를 정의합니다.
5. Manifest/startup check로 consensus `privacy-note-v1-u128-audit-field-v2` identity를 고정·검증하고 signed artifact release metadata를 사용합니다.
6. Run Clairveil conformance fixtures against the downstream JS/TS SDK.
7. Downstream prefix, denom, public V4 audit configuration, V1 wallet/V2 audit query route로 local node e2e를 실행합니다.
8. Add chain-specific threat model for EVM, policy module, precompile, relayer, and frontend integrations.
9. 사용자가 같은 private witness를 추가 endpoint에 보내는 것을 명시적으로 수락하지 않는 한 prover failover를 비활성화합니다.

## 9. NoteV1과 batch chain-core threat delta

### 9.1 Deposit wallet-to-prover 경계

`POST /v1/prover/deposit`의 wallet-to-prover trust boundary에는 receiver public key, amount, asset ID, randomness, commitment가 포함됩니다. Encrypted note, creator, denom, memo, seed, chain ID는 밖에 남습니다. Remote prover는 이 witness metadata를 correlate할 수 있으므로 body log, telemetry, retention, authentication, admission, readiness가 security control이며 automatic failover는 보호 대상 노출을 확대합니다. Exact contract는 [deposit API](clairveil-proverd-http-api-kr.md#deposit), 공통 transport control은 [general HTTP API](clairveil-proverd-http-api-kr.md)에 있습니다.

Active identity는 required descriptor `deposit-audit-field-u128-v1`, `spend-audit-field-u128-v1`, `joinsplit-2x2-audit-field-u128-v1`, `batch-joinsplit-16x32-audit-field-u128-v1`을 가진 `privacy-note-v1-u128-audit-field-v2`이고 canonical payload contract는 `privacy-fixed-v2`입니다. 이전 state, raw ciphertext, JSON note/disclosure plaintext, three-circuit artifact, proof job, wallet cache는 의도적으로 호환되지 않습니다. 재사용하면 cross-version alias와 stale-root risk가 생기므로 지원하는 전환 방식은 fresh genesis, artifact/cache 삭제, full rescan입니다.

새롭거나 더 명확해진 trust-boundary threat는 아래와 같습니다.

- `AssetRegistryV1`이 one-to-one denom/32-byte asset-ID mapping의 consensus-authoritative source입니다. Missing, collision, corrupt reverse entry에서는 fail closed해야 하며 client가 untrusted note byte에서 display denom을 만들면 안 됩니다.
- Unified scan order는 `(height, global_sequence, output_index)`입니다. Partial cursor persistence는 output을 skip 또는 duplicate할 수 있고 다른 root의 path를 사용하면 witness가 invalid합니다. Current-root path는 persisted incremental node만 읽으므로 online historical-rebuild budget을 소비하지 않습니다. Cached current root가 없으면 `FailedPrecondition`으로 fail closed하고 offline repair를 요구하며 query는 cached tree state를 rebuild하거나 쓰지 않습니다. Non-current historical path는 persisted root/count/height metadata를 요구하며 public query는 최대 1,024 leaves와 keeper당 동시 rebuild 2개만 허용하고 그 이상은 `ResourceExhausted`를 반환합니다. Online bound를 넘으면 current root 또는 trusted local historical index를 사용합니다. 별도 offline recovery/export bound는 `MaxMerkleRebuildLeaves`(1,048,576)입니다. Remote historical root/path request는 provider에게 wallet timing과 state interest를 노출하므로 privacy warning을 유지합니다.
- `BatchJoinSplit16x32`, `MsgBatchTransfer`, keeper handler는 live chain-core contract입니다. Circuit은 exact active prefix/sentinel, independent path, owner/key constraint, active-only distinctness, conservation, disclosure root, single owner signature를 enforce합니다. Keeper는 12개 public field를 다시 derive하고 global nullifier/commitment uniqueness, historical root, capacity를 검사하며 mismatch에서 fail closed합니다.
- Batch는 output slot별 `DISCLOSURE-BLINDING-SEPARATION`을 circuit에서 강제합니다. Production 2x2도 같은 output 0 relation을 circuit, native/prepared validator와 structured pre-sign boundary에서 강제하고 JoinSplit development R1CS/PK/VK identity를 회전했습니다. `DISCLOSURE-BLINDING-SEPARATION`과 security, protocol, chain-core, client-integration gates의 fresh closure는 완료됐습니다. SDK-wide cross-output/input freshness는 별도의 더 강한 정책이며 `BATCH-SIGNER-SECRET-FRESHNESS`이 structured-signer enforcement를 닫았고 구현은 signature release 전에 non-canonical BN254 alias도 거부하도록 보강됐습니다. 독립 공개 검증은 이 동작을 확인하고 unresolved security-relevant Medium 0건으로 PASS해 experimental source publication을 승인했습니다.
- Ante chain은 작은 message로 decode되는 duplicate-singular-field encoding까지 포함해 signed batch `Any.value`를 128 KiB로 제한합니다. 그 뒤 cheap bounded message/proof framing과 deterministic `BatchGasModelV1` precharge를 수행하고 semantic validation, artifact load, proof verification은 charge 이후에만 실행합니다. State write는 proof 성공 뒤 하나의 nested cache-context write로 commit하므로 injected scan failure와 2x2+batch/batch+batch nullifier conflict는 effect 전체를 rollback합니다.
- Batch ciphertext/disclosure byte는 `PrivacyScanOutputV2`에 한 번만 저장합니다. Minimal ABCI/indexed event는 payload를 중복하지 않고 effect ID, count, root, expiry, version, relayer, audit identity만 노출합니다. Corrupt/orphan/non-adjacent/version-mismatched typed record는 fail closed합니다.
- Role-aware loader는 불필요한 key 노출을 줄이지만 exact consensus identity는 계속 mandatory입니다. Reference admission bound는 circuit별 in-flight 1개와 queued 4개, positive 8 MiB body limit이며 0은 invalid입니다. Raw transport handler도 hard body cap은 유지하지만 service-level bearer auth, gzip wire/decompressed limit, health/readiness policy, server timeout은 우회합니다.
- Private witness disclosure는 operator가 늘 때 누적되므로 automatic prover failover를 끕니다. Client cancellation은 이미 실행 중인 in-process solver를 preempt하지 못해 admission과 memory가 계속 점유될 수 있습니다. Hard termination과 OOM containment에는 reference service 밖의 process isolation, limit, supervision이 필요합니다.

Live public-input 순서는 `MerkleRoot`, `ChainDomainHi`, `ChainDomainLo`, `ExpiresAtUnix`, `InputCount`, `OutputCount`, `NullifierRoot`, `CommitmentRoot`, `UserDisclosureRoot`, `FullDisclosureRoot`, `PayloadDigestHi`, `PayloadDigestLo`이고 schema SHA-256은 `5606327d69dcb06c00811f2135291d39a2ea1cedf554f114f7eb4a178098d333`입니다. 변경하려면 새 identity/schema와 security review가 필요합니다.

Batch reference Go SDK, bounded remote prover, typed scanner, one-proof payroll graph, batch CLI/tutorial은 이제 이 repository threat boundary 안에 있습니다. Downstream JS/TS product, formal setup, external audit, production artifact custody/distribution은 여전히 boundary 밖입니다. Raw handler나 ad hoc downstream variant를 노출하면 필요한 review 없이 private-witness/compatibility boundary를 넓히게 됩니다.
