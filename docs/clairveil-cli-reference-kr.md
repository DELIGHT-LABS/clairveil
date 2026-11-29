# Clairveil CLI 기능 문서

이 문서는 `clairveild`와 privacy 관련 companion binary의 사용자-facing 기능을 정리합니다.

예시는 모두 reference chain 기준입니다.

```text
chain-id: clairveil-local-1
denom: uclair
transparent prefix: clair
shielded prefix: clairs
```

## 1. 기본 규칙

대부분의 tx 명령은 Cosmos SDK 공통 tx flag를 함께 사용합니다.

```bash
--from alice
--keyring-backend test
--chain-id clairveil-local-1
--gas 9000000
--gas-prices 8500000000uclair
--yes
--output json
```

`--output json`은 tx broadcast response 또는 command-specific JSON을 machine-readable하게 받기 위한 기본 옵션입니다.

자동 dummy deposit과 준비용 self-transfer는 거래가 블록에 포함되어 성공한 뒤 재스캔하고 진행합니다. CLI는 제출한 transaction hash를 최대 2분간 확인하며, 실행 실패·RPC 오류·취소·timeout이면 준비를 중단하고 자동 재방송하지 않습니다. 이 확인에는 연결된 CometBFT 노드의 transaction indexing이 필요하며 별도 외부 인덱서는 필요하지 않습니다. Timeout 시 출력된 transaction hash와 지갑 상태를 확인한 뒤 재시도하세요. 일반 `PrivacyScan` 지갑 복구 방식은 유지됩니다.

## 2. Shielded identity

### show-address

transparent keyring account에서 full shielded address를 파생합니다.

```bash
clairveild tx privacy show-address \
  --from alice \
  --keyring-backend test \
  --output json
```

주요 출력:

| field          | 의미                                           |
| -------------- | ---------------------------------------------- |
| `from_address` | seed 파생의 기준이 된 transparent address      |
| `address`      | 공유 가능한 `clairs1...` full shielded address |
| `derived_from` | `transparent-keyring-root`                     |

상대가 private transfer를 보내려면 `address` 전체가 필요합니다.

### show-view-key

incoming note scan에 필요한 viewing key를 표시합니다.

```bash
clairveild tx privacy show-view-key \
  --from alice \
  --keyring-backend test \
  --output json
```

production wallet에서는 viewing key를 plaintext log나 analytics에 남기면 안 됩니다.

### show-disclosure-pubkey

recipient-encrypted disclosure와 sender self-view disclosure에 쓸 user disclosure public key를 표시합니다.

```bash
clairveild tx privacy show-disclosure-pubkey \
  --from auditor \
  --keyring-backend test \
  --output json
```

이는 V4 audit epoch key가 아닙니다. Fresh V4 initialization은 `--audit-config`에서 public initial audit key와 proof of possession을 입력받으며 offline secret에서 이를 파생하지 않습니다. 이 command는 user/self-view disclosure에만 사용하세요. Audit private key는 node initialization 외부에 둡니다.

### Audit-field V2 runtime 구성

Transaction을 prepare/prove하는 모든 V2 `tx privacy` command는 작은 audit configuration/key-history query에서 network nonce, 원래 initial height, active audit epoch/key, circuit identity를 자동으로 가져옵니다. Chain ID는 일반 Cosmos client 설정 또는 `--chain-id`를 사용합니다. 제거된 `--audit-network-nonce-hex`, `--audit-initial-height` flag를 전달하면 안 됩니다. Expiry와 prover 선택은 계속 명시적인 운영 제어입니다.

```bash
--audit-expiry 30m --audit-prover-timeout 30m
```

Verified bundle local proving에는 `--audit-prover-url`을 생략하고 remote proving에는 명시적으로 신뢰한 URL만 전달합니다. `transfer-batch-16x32`의 `--prover-url`은 `/v2/prover/audit-field` V2 alias이며 `--audit-prover-url`과 충돌하면 안 됩니다.

### Audit provenance 수집과 검증

`clairveil-auditor`는 닫힌 block 범위의 `block`과 `block_results`를 읽고, 실제 성공 privacy transaction 원본과 실행 결과만 하나의 atomic local JSON cache에 보존합니다. 이어 original message proof를 구성된 circuit identity로 검증하고, 보존한 epoch key로 복호화해 deposit-rooted note lineage를 만듭니다. 전체 chain replay를 수행하지 않으며 PrivacyScan을 audit ledger로 사용하지 않습니다.

```bash
clairveil-auditor \
  --chain-id reviewed-chain-1 \
  --node tcp://127.0.0.1:26657 \
  --from-height 100 --to-height 500 \
  --cache /secure/audit/range-100-500.json \
  --audit-keyring-file /secure/audit/keyring.json \
  --audit-artifacts /absolute/path/to/reviewed-artifacts
```

Native audit keyring은 Linux와 macOS에서 지원합니다. Keyring은 lowercase 32-byte hex `{key_id, secret_key}` 쌍을 담은 `0600` version-1 JSON file이어야 합니다. Configuration, nonce, initial height, public key history, circuit identity는 자동 query합니다. Report는 `collection_complete`와 `provenance_complete`를 분리하고 `last_processed_block`과 마지막 privacy execution 위치를 각각 표시합니다. Block/result, 실행 event, epoch key, 복호화 가능한 envelope, deposit root 중 하나라도 없으면 `AUDIT_INCOMPLETE`이며 empty lineage나 balance 0으로 표시하지 않습니다. 같은 cache를 다시 사용하면 empty block을 포함해 마지막 atomic 저장 block 다음부터 재개합니다.

Report의 `RootDeposits`는 0 금액 입력까지 포함한 note 연결 이력을 유지합니다. `FundingRootDeposits`는 양수 입력으로 전달된 자금 출처를 별도로 표시합니다. 예를 들어 10인 A와 0인 B를 소비한 양수 출력의 연결 root는 A/B이고 자금 출처는 A뿐입니다. 0 금액 출력에는 funding root가 없습니다. `DepositFunder`는 deposit endpoint 정보이므로 0 deposit의 주소를 실제 원금 제공자로 해석하면 안 됩니다. 0 금액 deposit/입력 기록이 누락되어도 `AUDIT_INCOMPLETE`이며, 빈 funding root가 누락 이력을 정당화하지 않습니다.

Collector는 선택한 CometBFT RPC endpoint를 block/result source로 신뢰하며 light client가 아닙니다. 독립적으로 인증한 block history가 필요한 deployment는 이 작은 collector 바깥에서 trust boundary를 제공해야 합니다. Replay input, runtime archive, persistent audit server는 만들지 않습니다.

기본 `clairveil-auditor`에는 EVM wrapper용 `sdk.TxDecoder`와 `VerifyDelegatedExecution` 연결이 없으므로 delegated V2 deposit을 자체적으로 인증할 수 없습니다. Downstream integration이 wrapper decoding과 receipt-success verification을 모두 제공해야 합니다. [Downstream Cosmos Integration Guide §5.1](clairveil-downstream-cosmos-integration-guide-kr.md#51-trusted-deposit-funding)을 참고하세요.

## 3. Deposit

transparent coin을 shielded note로 넣습니다.

```bash
clairveild tx privacy deposit 10uclair \
  --from alice \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 3500000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

동작:

1. `alice`의 transparent keyring에서 shielded spend/view key를 파생합니다.
2. amount와 denom을 note commitment에 묶습니다.
3. transparent coin을 privacy module account로 보냅니다.
4. encrypted note event를 남깁니다.

주의:

- Native V2 deposit과 `DepositWithFunderV2`는 `0uclair` 직접 deposit을 허용합니다. 0 금액은 실제 bank 송금만 생략하며 funding endpoint 검증, gas/수수료, proof 검증, note 생성과 scan은 유지합니다. Withdraw 금액은 계속 양수여야 합니다.
- 2-input transfer planner가 큰 note 하나를 분할할 때 zero-value dummy note가 필요할 수 있습니다. `--auto-dummy=true`이면 CLI는 같은 denom의 0 금액 V2 deposit으로 본인 지갑에 dummy note를 만들고, 거래의 블록 포함·성공 확인과 재스캔 후 작업을 이어갑니다. Dummy 준비는 기존 shielded note를 소비하거나 원금을 이동하지 않으며, 거래 수수료는 발생합니다.
- 기록된 development deposit은 `2,868,008` gas를 사용했습니다. `2500000`은 out-of-gas(`code 11`)였으므로 예제는 `3500000`을 사용합니다. Downstream chain은 측정한 실행 결과로 자체 gas policy를 정해야 합니다.

## 4. Note scan

내 shielded wallet note를 chain event에서 복구합니다.

```bash
clairveild tx privacy list-notes \
  --from alice \
  --keyring-backend test \
  --node tcp://localhost:26657 \
  --json
```

주요 flag:

| flag              | 의미                                            |
| ----------------- | ----------------------------------------------- |
| `--json`          | machine-readable note list 출력                 |
| `--rescan-wallet` | local note cache를 지우고 genesis부터 다시 scan |

RPC가 genesis를 청크로 제공하면 지갑은 최대 256개 청크와 디코딩 후 총 256 MiB까지 읽습니다.

local wallet cache는 restrictive permission으로 저장되지만 production wallet encryption을 대신하지 않습니다.

## 5. Transfer

단일 transfer 명령은 user selective disclosure와 mandatory audit disclosure를 함께 처리합니다.

```bash
clairveild tx privacy transfer "$(cat out/bob-shielded-address.txt)" 7uclair \
  --from alice \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 9000000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

기본 동작:

- transfer 자체는 on-chain에서 private 상태를 유지합니다.
- audit disclosure는 항상 chain-configured audit key로 암호화되어 포함됩니다.
- sender self-view disclosure는 기본 포함되며 `--no-self-view`로 끌 수 있습니다.
- user disclosure는 기본값 `all-private` / `none`입니다.
- recipient는 full `clairs1...` shielded address여야 합니다.
- `--auto-dummy=true`가 기본값입니다.
- Proof 전 summary는 정확한 `chain id`와 absolute `owner intent expires at unix`를 출력합니다. Chain은 `block_time >= expires_at_unix`에서 거부합니다.

### selective disclosure flag

| flag                  | 값                                                                                             |
| --------------------- | ---------------------------------------------------------------------------------------------- |
| `--privacy-policy`    | `all-private`, `amount`, `to`, `amount-to`, `from`, `amount-from`, `from-to`, `amount-from-to` |
| `--disclosure-mode`   | `none`, `public`, `recipient-encrypted`                                                        |
| `--disclosure-pubkey` | recipient-encrypted mode에서 받을 사람의 disclosure pubkey hex                                 |
| `--no-self-view`      | sender self-view disclosure를 생략                                                             |
| `--expires-in`        | owner-intent validity window(seconds). Sign/prove 전에 absolute Unix expiry로 한 번 변환         |

Public amount disclosure 예:

```bash
clairveild tx privacy transfer "$(cat out/bob-shielded-address.txt)" 7uclair \
  --privacy-policy amount \
  --disclosure-mode public \
  --from alice \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 9000000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

Recipient-encrypted disclosure 예:

```bash
clairveild tx privacy transfer "$(cat out/bob-shielded-address.txt)" 10uclair \
  --privacy-policy amount-from-to \
  --disclosure-mode recipient-encrypted \
  --disclosure-pubkey "$(cat out/bob-disclosure.hex)" \
  --from alice \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 10000000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

### transfer-batch

여러 독립적인 `MsgTransfer`를 하나의 Cosmos tx envelope에 담아 broadcast합니다.

```bash
clairveild tx privacy transfer-batch "$(cat out/bob-shielded-address.txt)" \
  7uclair 8uclair 9uclair \
  --from alice \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 25000000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

현재 제한:

- bulk-transfer readiness와 localnet capacity test 용도입니다.
- `--privacy-policy`, `--disclosure-mode`, `--disclosure-pubkey`, `--no-self-view`는 batch 전체에 동일하게 적용됩니다. item별로 서로 다른 disclosure policy를 섞는 기능은 제공하지 않습니다.
- recursive split/merge planner를 실행하지 않습니다.
- 각 amount는 같은 batch 안에서 input note를 재사용하지 않고 spendable exact note 또는 pairable note로 이미 충족 가능해야 합니다.
- 선택된 transfer input에 dummy note가 필요하면 zero-value dummy note가 미리 존재해야 합니다.
- JSON output에는 `txhash`, `height`, `code`, `message_count`, 요청한 `amounts`, 그리고 message별 nullifier, output commitment, disclosure digest를 담은 `items` evidence가 포함됩니다.

### transfer-batch-16x32와 단계형 companion command

`transfer-batch-16x32`는 `MsgBatchTransfer` 하나와 `BatchJoinSplit16x32` proof 하나를 실행합니다. `--payment 'shielded-address,coin[,policy,mode,target-key]'`를 1..32회 반복해 output별 독립 disclosure를 지정하고, 필요하면 `--input-index`로 wallet note 1..16개를 고정하며, `--output-mode compact|exact32`를 선택합니다. Broadcast 전에 private prepared payload와 proof를 mode `0600`으로 저장합니다.

단계별 `prepare-batch-transfer`·`prove-batch-transfer`·`broadcast-batch-transfer` 명령은 V2 payload/proof 파일을 사용하며, 과거 `/v1/proofs/batch-transfer` endpoint는 legacy-only입니다. 읽기 입력은 regular file이어야 하고 전체 payload JSON의 상한은 8 MiB, 전체 proof JSON의 상한은 1 MiB입니다. `--prover-url`은 `/v2/prover/audit-field` V2 alias로 유지되며 failover나 redirect follow를 하지 않습니다. [legacy reference 경계](clairveil-getting-started-kr.md#8-legacy-batchjoinsplit16x32-reference)를 참고하세요.

## 6. Disclosure decode

transfer disclosure payload를 복호화하고 digest 검증 report를 만듭니다.

Public disclosure:

```bash
clairveild tx privacy decode-transfer-disclosure \
  --tx-hash "$(cat out/transfer-public.txhash)" \
  --disclosure-plane public \
  --node tcp://localhost:26657 \
  --report
```

Recipient disclosure:

```bash
clairveild tx privacy decode-transfer-disclosure \
  --tx-hash "$(cat out/transfer-recipient.txhash)" \
  --disclosure-plane recipient \
  --from bob \
  --keyring-backend test \
  --node tcp://localhost:26657 \
  --report
```

V2 체인 감사에는 [감사 provenance 수집과 검증](#audit-provenance-수집과-검증)의 `clairveil-auditor`를 사용합니다. `--disclosure-plane audit`은 과거 전송 이벤트에 담긴 개별 공개 payload를 읽는 옵션입니다.

Sender self-view disclosure:

```bash
clairveild tx privacy decode-transfer-disclosure \
  --tx-hash "$(cat out/transfer-recipient.txhash)" \
  --disclosure-plane self-view \
  --from alice \
  --keyring-backend test \
  --node tcp://localhost:26657 \
  --report
```

주요 flag:

| flag                   | 의미                                                |
| ---------------------- | --------------------------------------------------- |
| `--tx-hash`            | 과거 이벤트 또는 V2 전송 메시지 출력에서 disclosure 조회               |
| `--disclosure-plane`   | `auto`, `public`, `recipient`, `self-view`, `audit` |
| `--from`               | disclosure private key를 keyring에서 파생할 account |
| `--disclosure-privkey-stdin` | 보호된 stdin으로 64자리 hex 공개용 개인키를 전달함 |
| `--report`             | verification, summary, payload를 한 JSON으로 출력   |

`auto`는 거래 내 전송의 공개자료 후보를 순서대로 시도하고 복호화와 검증에 처음 성공한 자료를 반환합니다. 키는 `--from`의 키링 계정에서 파생하거나 보호된 파일 또는 파이프로 stdin에 전달합니다.

`--tx-hash` 조회는 성공한 거래의 공개 다이제스트와 일치해야 합니다. 암호문을 직접 전달하면 로컬 검증 결과가 출력되며 보고서의 `verification.on_chain_disclosure_digest_used`는 `false`입니다. 거래 보고서는 확인할 수 있는 메시지와 이벤트 인덱스를 포함합니다. 검증에 성공한 보고서는 `verification.verified=true`를 표시합니다.

## 7. Withdraw

shielded note를 transparent recipient에게 보냅니다.

```bash
clairveild tx privacy withdraw 11uclair \
  --recipient "$(cat out/alice-address.txt)" \
  --from bob \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 3500000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

withdraw는 exact-match note를 사용합니다. output note나 change note를 만들지 않습니다. 요청 amount와 같은 spendable note가 없으면 기본적으로 planner가 self-transfer로 exact-match note를 만들려고 시도합니다.

Proof 전에 CLI가 current `chain id`와 absolute `spend intent expires at unix`를 출력합니다. 이 값과 recipient, amount, asset, root, nullifier는 owner-signed/proof-bound입니다. `creator`는 fee payer라 relayer가 바꿀 수 있습니다.

주요 flag:

| flag              | 기본값         | 의미                                                  |
| ----------------- | -------------- | ----------------------------------------------------- |
| `--recipient`     | sender address | transparent recipient                                 |
| `--auto-plan`     | `true`         | exact-match note가 없을 때 planner 실행               |
| `--auto-dummy`    | `true`         | 같은 denom의 0 금액 V2 deposit으로 dummy 생성; 거래 수수료 발생 |
| `--rescan-wallet` | `false`        | note 선택 전 local cache reset 후 rescan              |

## 8. Relayed withdraw

사용자가 withdraw payload를 만들고 relayer가 대신 제출하는 흐름입니다.

사용자:

```bash
clairveild tx privacy prepare-withdraw 7uclair \
  --recipient "$(cat out/alice-address.txt)" \
  --from bob \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --out out/withdraw-payload.json \
  --output json
```

Relayer:

```bash
clairveild tx privacy relay-withdraw out/withdraw-payload.json \
  --from relayer \
  --keyring-backend test \
  --chain-id clairveil-local-1 \
  --gas 3500000 \
  --gas-prices 8500000000uclair \
  --yes \
  --output json
```

`prepare-withdraw` 주요 flag:

| flag           | 기본값         | 의미                               |
| -------------- | -------------- | ---------------------------------- |
| `--recipient`  | sender address | transparent recipient              |
| `--out`        | empty          | prepared payload file path         |
| `--expires-in` | default expiry | payload validity window in seconds |
| `--auto-plan`  | `true`         | exact-match note 자동 준비         |
| `--auto-dummy` | `true`         | 같은 denom의 0 금액 V2 deposit으로 dummy 생성; 거래 수수료 발생 |

Summary가 resolved absolute expiry와 chain ID를 출력하며 relay artifact는 같은 expiry를 `message.expires_at_unix`에 저장합니다. 해당 second 이상에서는 제출이 실패하고 relayer는 연장할 수 없습니다. Relay artifact에는 final message/proof·public input·artifact hash가 들어가며 private proving witness는 포함되지 않습니다. `relay-withdraw`는 1 MiB 이하 regular file만 읽습니다. Proving request에는 여전히 private witness가 포함되며 production wallet은 암호화 저장과 만료/삭제 정책을 가져야 합니다.

현재 파일 version은 withdraw relay의 `audit-withdraw-v2`, batch 준비의 `batch-transfer-audit-v2-payload-v1`, batch proof artifact의 `batch-transfer-audit-v2-proof-v1`입니다. 과거 transfer payload `v5`와 operation별 prover contract는 보존 legacy 형식이며 현재 V2 명령용 파일은 다시 생성합니다.

## 9. Query

직접 CLI wrapper가 있는 query:

```bash
clairveild query privacy check-nullifier <hex_nullifier> \
  --node tcp://localhost:26657

clairveild query privacy reserve uclair \
  --node tcp://localhost:26657
```

다른 query는 gRPC/HTTP gateway와 generated client로 사용할 수 있습니다. V1은 wallet scan/tree/reserve/asset query surface로 유지되고, live audit runtime configuration과 epoch history는 별도 V2 surface입니다.

| Query | Method | HTTP path |
| --- | --- | --- |
| tree state | GET | `/clairveil/privacy/v1/tree_state` |
| nullifier | GET | `/clairveil/privacy/v1/nullifier/{nullifier}` |
| batch nullifiers | GET, POST | `/clairveil/privacy/v1/nullifiers` |
| commitment info | GET | `/clairveil/privacy/v1/commitment/{commitment_hex}` |
| events | GET | `/clairveil/privacy/v1/events` |
| scan events | GET | `/clairveil/privacy/v1/scan_events` |
| Merkle path | GET | `/clairveil/privacy/v1/merkle_path/{commitment_hex}` |
| disclosure config | GET | `/clairveil/privacy/v1/disclosure_config` |
| circuit config | GET | `/clairveil/privacy/v1/circuit_config` |
| reserve | GET | `/clairveil/privacy/v1/reserve/{denom=**}` |
| asset by denom | GET | `/clairveil/privacy/v1/assets/by_denom/{canonical_denom=**}` |
| asset by ID | GET | `/clairveil/privacy/v1/assets/by_id/{asset_id_hex}` |
| typed privacy scan | POST | `/clairveil/privacy/v1/privacy_scan` |
| commitment paths at root | POST | `/clairveil/privacy/v1/commitment_paths_at_root` |

| V2 audit query | Method | HTTP path |
| --- | --- | --- |
| audit configuration | GET | `/clairveil/privacy/v2/audit/configuration` |
| audit key schedule | GET | `/clairveil/privacy/v2/audit/key_schedule` |
| audit key history entry | GET | `/clairveil/privacy/v2/audit/keys/{epoch}` |

## 10. Companion binary

### clairveil-setup

audit-field V2 artifact set과 identity-pinned manifest를 생성합니다. 필수 acknowledgement는 bundle이 development-grade임을 명시적으로 유지합니다. Generated R1CS/PK/VK binary는 source artifact가 아니며 이 command는 formal trusted setup ceremony가 아닙니다.

```bash
clairveil-setup --out artifacts/audit-field --development
```

출력 디렉터리는 존재하면 안 됩니다. 검토된 release bundle을 재생성하지 말고, 그와 일치하는 runtime config 및 artifact를 그대로 재사용하세요.

### clairveild privacy 구성

일반 server start와 export에는 같은 작은 V4 구성과 검토된 verifier artifact directory가 필요하며, 둘 중 하나가 없으면 오류입니다.

```bash
clairveild start \
  --audit-config /absolute/path/to/audit-config.json \
  --audit-artifacts /absolute/path/to/audit-field-artifacts

clairveild export \
  --audit-config /absolute/path/to/audit-config.json \
  --audit-artifacts /absolute/path/to/audit-field-artifacts
```

### clairveil-verify (legacy 전용)

이 binary는 과거 SHA-256-of-address seed, raw Base64 ciphertext, JSON `types.Note` 형식으로 생성한 legacy ciphertext를 확인할 때만 사용합니다.

```bash
clairveil-verify -enc '<BASE64_LEGACY_CIPHERTEXT>' -secret '<LEGACY_ADDRESS_OR_SEED>'
```

현행 keyring-signature root seed 및 `privacy-fixed-v2` typed envelope와 호환되지 않습니다. Derived scalar prefix와 복호화한 plaintext도 출력하므로 production secret이나 data에 사용하지 마세요. 현행 note는 `clairveild tx privacy list-notes`, typed `privacy_scan` flow, conformance fixture로 검증합니다.

### clairveil-proverd

Companion prover HTTP service를 실행합니다.

```bash
export CLAIRVEIL_PRIVACY_ZK_ARTIFACT_DIR=artifacts/audit-field
export CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN="$(openssl rand -hex 32)"

clairveil-proverd \
  -listen 127.0.0.1:8080 \
  -read-header-timeout 5s \
  -read-timeout 30s \
  -write-timeout 0s \
  -idle-timeout 2m \
  -max-request-bytes 8388608
```

Remote production profile은 [clairveil-operations-guide-kr.md](clairveil-operations-guide-kr.md#6-prover-운영)를 따릅니다.

`clairveil-proverd`는 audit-field V2만 제공하며 artifact directory가 필요합니다. 독립 실행 시 로컬 번들에서 도출한 identity를 기준으로 VK와 public-input schema를 검사합니다. 운영자는 이 identity를 대상 체인의 신뢰된 identity와 별도로 대조해야 합니다. 체크섬 환경 변수로 이 검사를 우회할 수 없습니다. Validator는 VK만 필요하고 `clairveil-proverd`는 proof 생성 시 R1CS/PK를 lazy load합니다. 빈 `CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN`은 명시적 loopback IP bind에서만 허용됩니다. Wildcard·비-loopback·hostname bind에는 token이 필수이고 공백만 있는 값은 거부합니다. Token이 설정되면 health/readiness/metrics probe를 포함한 모든 route에서 이를 요구합니다. Bundle은 development-grade로 남으며 prover endpoint failover는 기본 off이고 explicit privacy opt-in이 필요합니다.

### clairveil-payroll

Reference payroll product workflow를 로컬 파일과 JSON report 중심으로 실행합니다.

```bash
clairveil-payroll validate -input payroll.json -out validation.json
clairveil-payroll build-input-from-notes -template payroll-template.json -notes alice-notes.json -out payroll.json
clairveil-payroll prepare-notes -input payroll.json -out note-preparation.json
clairveil-payroll plan -input payroll.json -out plan.json
clairveil-payroll run -plan plan.json -state .clairveil-payroll/reservation-state.json -out confirmed-plan.json
clairveil-payroll status -plan plan.json -out status.json
clairveil-payroll status -state .clairveil-payroll/reservation-state.json -out state-status.json
clairveil-payroll scan-evidence -plan plan.json -state .clairveil-payroll/reservation-state.json -tx-query tx-query.json -out scanned-evidence.json
clairveil-payroll scan-evidence -plan plan.json -state .clairveil-payroll/reservation-state.json -tx-query tx-query.json -apply -out scanned-and-reconciled.json
clairveil-payroll reconcile -state .clairveil-payroll/reservation-state.json -evidence evidence.json -out reconcile.json
clairveil-payroll settle-transfer-batch -plan plan.json -state .clairveil-payroll/reservation-state.json -tx transfer-batch.json -recipient-before bob-before.json -recipient-after bob-after.json -out settle.json
clairveil-payroll seed-localnet-notes -genesis home/config/genesis.json -wallet-home home -owner-address clair1... -shielded-address clairs1... -count 1000 -amount 1 -denom uclair -notes-out alice-notes.json -out seed-localnet-notes.json
clairveil-payroll export-report -plan plan.json -state .clairveil-payroll/reservation-state.json -out payroll-report.json
```

`build-input-from-notes`는 `list-notes --json` 결과에서 spendable note를 읽어 자산 ID가 템플릿 denom과 일치하는 노트로 `treasury_notes`를 채웁니다. `scan-evidence`는 `clairveild query tx --output json` 결과 또는 같은 형태의 tx observation JSON을 읽어 `shielded_transfer` event, output commitment, disclosure digest, nullifier spent evidence를 payroll operation별 reconcile evidence로 변환합니다. `-apply`를 주면 스캔한 evidence를 즉시 durable reservation state에 반영합니다. V2에서는 조회한 거래 본문도 필요합니다. 스캐너는 이벤트의 메시지 인덱스로 서명된 메시지에서 두 입력 nullifier, 수취인 출력, 감사 envelope를 읽습니다. 제출 거래 식별자, 예상 commitment, 예상 감사 digest 중 하나라도 저장되어 있지 않은 지급은 건너뜁니다. `settle-transfer-batch`는 실제 `transfer-batch` tx 결과, message별 nullifier/output/disclosure evidence, 지급별 신규 수신 노트를 검증합니다. 노트의 수취인·자산·금액이 계획과 일치하고 노트에서 계산한 commitment가 해당 거래 출력과 일치해야 예약이 확정됩니다.

제출 해시와 이미 받은 지급 정보가 일치하면 일부 증거만 도착한 지급은 전체 영수증을 받을 때까지 대기합니다. `reconcile`은 저장한 CLI 스캔 결과와 Go SDK `EvidenceScanner`의 JSON 보고서를 읽으며, 빈 `evidence` 배열도 처리합니다. 실패 영수증은 정산할 입력마다 `-nullifiers`에 `used` 값을 명시해야 합니다. Go SDK를 직접 호출할 때 미사용으로 확인한 입력에는 `OperationEvidence.NullifierStatusKnown`을 `true`로 지정합니다. 조회 결과가 없는 입력의 예약은 유지됩니다. 실패 거래의 모든 입력이 미사용으로 확인되면 지급을 `Failed`로 확정합니다. 이미 소비된 입력이 있으면 재검토가 필요합니다. 입력의 소비 여부만 조회한 경우에는 어떤 거래가 소비했는지 확인할 영수증을 기다립니다. 같은 지급의 영수증이 서로 모순되면 다른 입력이 아직 정산을 기다리는 동안에도 장부에 충돌을 기록합니다. 재시도 후에도 내보낸 보고서에 검토가 필요한 지급으로 표시합니다. 수취인이 이미 사용해 `spent`로 표시된 노트도 지급의 수취 근거로 사용할 수 있습니다.

`seed-localnet-notes`는 localnet rehearsal helper입니다. localnet genesis commitment와 local wallet cache에 payroll용 amount note와 zero dummy note를 기록해 큰 restart/retry rehearsal에서 deposit 준비 시간을 줄입니다. Production note preparation 기능이 아니며 staging/testnet에서는 실제 deposit, split/merge, approval 기반 preparation flow를 사용해야 합니다.

`prepare-notes`와 `plan`은 `-store-dir .clairveil-payroll`을 받아 file-backed reference artifact store에도 결과를 저장할 수 있습니다. `run`, `scan-evidence`, `reconcile`, `settle-transfer-batch`는 durable reservation state 파일을 사용합니다. 간결한 실행 예제는 [reference payroll example](../examples/reference-payroll/README-kr.md)에 있습니다.

HMAC으로 색인한 입력은 `scan-evidence`, `settle-transfer-batch`, `clairveil-payrolld -mode live`에 `-nullifier-lookup-keys`를 전달합니다. 비공개 JSON 파일의 `index_keys` 객체는 키 버전별 base64 키 바이트를 담습니다. 이전에 원문으로 가져온 키 ID는 선택 항목인 `raw_key_ids` 배열에 지정할 수 있습니다.

### clairveil-payrolld

Reference payroll product의 scheduler/daemon 표면입니다.

```bash
clairveil-payroll run -mode simulated -plan plan.json \
  -state .clairveil-payroll/simulated-reservation-state.json

clairveil-payrolld \
  -mode simulated \
  -state .clairveil-payroll/simulated-reservation-state.json \
  -once \
  -out .clairveil-payroll/payrolld-report.json

clairveil-payrolld \
  -mode live \
  -state .clairveil-payroll/reservation-state.json \
  -plan .clairveil-payroll/payroll-plan.json \
  -tx-query .clairveil-payroll/tx-query.json \
  -interval 5s
```

`-mode simulated` 또는 `-mode live`를 명시해 daemon을 시작합니다. 시뮬레이션은 별도 파일에서 초기화합니다. `clairveil-payroll run`의 기본 저장소 모드는 live입니다. 기존 무표식 파일에 지급 성공이나 입력 지출이 없으면 live 모드에서 이어서 사용할 수 있습니다. 이러한 기록이 있는 무표식 파일은 조회할 수 있으며, 지급 보고서에는 검토 필요로 표시됩니다. 운영 이관 전에는 실제 체인 증거를 독립적으로 확인하고, 검증된 기록으로 별도 live 파일을 구성합니다. 지급 보고서의 `state_mode`에서 live, simulated, unclassified를 확인할 수 있습니다. 직원 귀속을 확인하려면 예약 시 작업에 저장한 직원 ID 바인딩이 필요합니다. 그 바인딩이 없는 이전 작업은 검토 필요로 표시됩니다.

`simulated` mode는 실제 proof 생성과 chain broadcast를 수행하지 않고, durable reservation state 위에서 proof ready, submitted, reconciled 상태 전이를 시뮬레이션합니다. 운영팀이 repo만으로 payroll workflow를 끝까지 확인할 때 사용합니다.

`live` mode는 long-running scheduler 표면입니다. 현재 CLI reference 구현은 `-tx-query` 파일을 tick마다 다시 읽어 `Submitted` 또는 `Unknown` 상태의 operation을 tx event/nullifier evidence로 reconcile합니다. proof 생성과 broadcast는 SDK의 `LiveOperationExecutor` 인터페이스에 production worker를 연결하거나, 외부 worker가 durable state를 `Submitted`까지 진행시키는 방식으로 붙입니다.

전체 demo는 아래처럼 실행합니다.

```bash
make reference-payroll-demo
```

대규모 payroll rehearsal simulation은 아래처럼 실행합니다.

```bash
make reference-payroll-rehearsal
```

Rehearsal은 0이 아닌 `RUN_LOCALNET`을 거절하는 legacy simulation입니다. Current V2 runtime용 checked-in live payroll target은 없습니다.

위 Make target은 repository-local demo와 legacy rehearsal simulation의 maintained runnable interface입니다.

## 11. Batch protocol compatibility

CLI가 생성하고 검사하는 V2 circuit set은 `privacy-note-v1-u128-audit-field-v2`입니다. Note, disclosure, encrypted envelope는 canonical `privacy-fixed-v2`을 사용합니다. Command는 raw ciphertext나 legacy JSON plaintext가 아니라 typed envelope를 emit/consume합니다. `AssetRegistryV1`이 canonical denom과 32-byte asset ID resolve의 authoritative source입니다. Upgrade 시 fresh genesis를 사용하고 local wallet/scan/proof cache와 old development artifact를 삭제한 뒤 검토된 일치 artifact를 재사용하고 rescan합니다. Legacy decode나 in-place state migration은 없습니다.

Wallet scan state는 전체 cursor `(height, global_sequence, output_index)`로 정렬됩니다. 모든 spend path는 선택한 root와 정확히 같은 snapshot에서 얻어야 합니다. Current-root path는 incremental node를 사용하므로 online historical-rebuild budget을 소비하지 않습니다. Non-current historical path는 persisted root/count/height metadata를 요구하며 public query는 최대 1,024 leaves와 keeper당 동시 rebuild 2개만 허용하고 그 이상은 `ResourceExhausted`를 반환합니다. Online bound를 넘으면 current root 또는 trusted local historical index를 사용합니다. 별도 offline recovery/export bound는 `MaxMerkleRebuildLeaves`(1,048,576)입니다. Remote historical root/path query는 wallet interest를 노출하므로 privacy warning을 유지하고 중요하면 local 또는 privacy-preserving infrastructure를 우선합니다.

`transfer-batch`는 여러 독립적인 V2 `clairveil.privacy.v2.MsgTransfer`와 각각의 2x2 proof를 하나의 Cosmos transaction에 담습니다. `transfer-batch-16x32`는 하나의 V2 `MsgBatchTransfer`와 16x32 proof를 사용합니다. 활성 public input 순서는 [PI23 계약](clairveil-proverd-http-api-kr.md#현재-route)을 따릅니다. 12개 입력은 [보존 NoteV1 형식](clairveil-batch-joinsplit-16x32-kr.md)입니다.

`clairveil-proverd`는 role-aware lazy artifact registry를 사용합니다. 기본 설정에서 네 V2 회로가 실행 슬롯 1개와 대기 슬롯 4개를 공유합니다. `-max-request-bytes` default는 `8388608`이고 0보다 커야 합니다. `0`은 invalid이며 limit을 비활성화하지 않습니다. Production `proverservice.Handler`를 노출합니다. Low-level raw transport handler도 hard cap은 있지만 service의 auth, gzip dual-limit, health/readiness, timeout policy는 없습니다. Automatic endpoint failover는 계속 비활성화합니다. Cancellation으로 caller가 중단되어도 in-process proof가 계속되며 slot을 유지할 수 있습니다. Hard cancellation이나 memory containment가 필요한 operator는 worker process를 isolate하고 terminate해야 합니다.
