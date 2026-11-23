# Clairveil 시작 가이드

> English version: [clairveil-getting-started.md](clairveil-getting-started.md)

Clairveil은 검토된 고정 privacy verifier artifact를 사용합니다. Node 초기화 중에 trusted setup material, replay bundle, audit private key를 생성하지 않습니다.

## 전제조건

Go `1.26.11`, Git, Make, Bash와 네 개의 필수 verifier artifact가 들어 있는 검토된 directory가 필요합니다. Artifact directory는 실행 중인 node에만 제공하며 genesis에 복사하지 않습니다.

검토된 작은 V4 구성 파일을 준비합니다. JSON 필드는 `chain_id`, base64 `network_nonce32`, `initial_height`, `initial_audit_key`, `circuit_set_identity`입니다. `initial_audit_key`에는 public key와 proof of possession만 들어갑니다(`epoch`, base64 `key_id`, `suite`, base64 `public_key`, base64 `pop`). Circuit identity는 local artifact manifest와 정확히 일치해야 합니다.

## 초기화와 시작

이 절은 **빈 home의 단독 개발 체인**을 위한 예제입니다. Python 3도 필요합니다. 두 경로를 먼저 실제 절대 경로로 바꾸고 repository root에서 실행하세요. Config는 새 체인용 public V4 config여야 하며 chain ID와 initial height에 대한 유효한 PoP와 artifact identity가 있어야 합니다. 기존 체인용 config를 임의로 수정해 재사용하지 마세요. `test` keyring은 개발 전용입니다. `uclair`가 bond denom이고 consensus power가 1 이상이 되려면 최소 `1000000uclair`를 위임해야 합니다.

```bash
# Run from the repository root after make build. Set these two reviewed paths.
export AUDIT_CONFIG=/absolute/path/to/fresh-audit-config.json
export AUDIT_ARTIFACTS=/absolute/path/to/reviewed-artifacts
export CLAIRVEIL_HOME="$(mktemp -d)"
printf 'Development home: %s\n' "$CLAIRVEIL_HOME"
export CHAIN_ID=$(python3 -c 'import json,os; print(json.load(open(os.environ["AUDIT_CONFIG"]))["chain_id"])')
export INITIAL_HEIGHT=$(python3 -c 'import json,os; print(json.load(open(os.environ["AUDIT_CONFIG"]))["initial_height"])')
./clairveild init node-1 --home "$CLAIRVEIL_HOME" --chain-id "$CHAIN_ID" \
  --initial-height "$INITIAL_HEIGHT" --audit-config "$AUDIT_CONFIG"
./clairveild keys add validator --home "$CLAIRVEIL_HOME" --keyring-backend test
./clairveild add-genesis-account validator 10000000uclair --home "$CLAIRVEIL_HOME" --keyring-backend test
./clairveild gentx validator 1000000uclair --home "$CLAIRVEIL_HOME" \
  --keyring-backend test --chain-id "$CHAIN_ID"
./clairveild collect-gentxs --home "$CLAIRVEIL_HOME"
./clairveild start --home "$CLAIRVEIL_HOME" --audit-config "$AUDIT_CONFIG" \
  --audit-artifacts "$AUDIT_ARTIFACTS" --p2p.laddr=tcp://127.0.0.1:26656
```

RPC가 준비되면 노드를 실행해 둔 채 저장소 루트의 다른 터미널에서 블록 높이를 5초 간격으로 조회하세요. 설정의 initial height 이상인 서로 다른 두 높이가 차례로 출력되면 연속 블록 생성을 확인한 것입니다. 첫 블록이 늦게 생성되면 같은 명령으로 관측을 이어가세요.

```bash
for sample in 1 2 3 4; do
  ./clairveild status --node tcp://127.0.0.1:26657 | python3 -c 'import json,sys; print(json.load(sys.stdin)["sync_info"]["latest_block_height"])'
  sleep 5
done
```

**기존 체인 합류:** 이 gentx 절차를 실행하지 마세요. 운영자가 제공한 신뢰된 genesis, 동일한 audit config 및 artifact와 peer 설정을 사용하고 해당 네트워크의 합류·검증인 등록 절차를 따릅니다.

`init`은 chain ID와 initial height가 구성 파일과 일치하는지 확인하고 initial audit key, network nonce, circuit identity, canonical asset registry가 든 fresh V4 privacy genesis를 씁니다. `start`는 같은 구성을 local verifier artifact와 대조합니다. Runtime archive, source bundle, offline secret 입력은 없습니다.

`clairveild export`에도 같은 두 flag를 사용하세요. Export에는 일반 privacy state와 작은 V4 metadata가 함께 들어가며, 일반 Cosmos 초기화 경로로 다시 import할 수 있습니다. Zero-height export와 partial-module export는 의도적으로 지원하지 않습니다.

## Audit provenance

`clairveil-auditor`에 닫힌 block 범위, 일반 Cosmos chain ID, owner-only retained audit-key JSON file, reviewed verifier artifact directory를 전달합니다. Tool은 작은 public configuration과 key history를 query하고 atomic original-tx/result cache에서 재개한 뒤, 수집한 message를 검증·복호화하며 collection completeness와 lineage completeness를 분리해 보고합니다. 자세한 내용은 [CLI reference](clairveil-cli-reference-kr.md#audit-provenance-수집과-검증)를 참고하세요.

`clairveil-proverd`의 기본 `127.0.0.1:8080` bind는 빈 bearer token을 허용합니다. 다른 bind는 명시적 loopback IP인 경우를 제외하고 `CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN`이 필수이며 공백만 있는 token은 거부됩니다. Token 설정 시 health/readiness/metrics probe도 `Authorization: Bearer <token>`을 전달해야 합니다. Docker Compose는 token을 필수로 받고 healthcheck에 전달합니다. [Prover 운영](clairveil-operations-guide-kr.md#6-prover-운영)을 참고합니다.

로컬 V2 batch payload 파일의 상한은 8 MiB, V2 batch/withdraw proof artifact는 1 MiB, audit collector cache는 256 MiB입니다. 입력은 읽는 동안 크기가 유지되는 regular file이어야 합니다. 선택적 `CLAIRVEIL_PRIVACY_LATENCY_TRACE_FILE`은 현재 사용자 소유의 기존 `0700` 디렉터리 안에 지정하며 trace 파일도 현재 사용자 소유의 regular file이어야 하며 `0600`으로 append합니다. 파일이나 바로 위 부모 디렉터리가 symlink이면 거부합니다. 잘못된 경로는 명령 시작 전에 실패합니다. 이후 trace 기록 실패는 성공 broadcast 응답으로 제출이 확인되지 않았다면 오류로 반환합니다. `prepare-withdraw` 내부의 준비용 self-transfer나 dummy deposit을 포함해 제출이 확인되었다면 기존 결과(준비된 payload 출력 포함)와 txhash를 유지하고 stderr에 trace 실패를 알립니다. Generate-only·simulation·auxiliary signing·사용자 취소만으로는 제출이 확인되지 않습니다.

## 검증

```bash
go test ./app ./cmd/clairveild/cmd ./x/privacy/keeper ./x/privacy/client/cli
make build
```

이 development-oriented workflow를 production trusted setup으로 사용하지 마세요. Operator key를 보호하고 disposable development home을 지우기 전에 내용을 검토하세요.

## 8. Legacy BatchJoinSplit16x32 reference

보존된 V1 contract 문서와 fixture는 compatibility/regression reference입니다. 기존 `/v1/proofs/batch-transfer` route는 current prover가 제공하지 않으며 fallback endpoint도 아닙니다. Current V2는 `clairveil.privacy.v2.MsgBatchTransfer`와 `POST /v2/prover/audit-field`를 사용합니다. Legacy fixture 결과를 V2 audit provenance나 capacity evidence로 사용하면 안 됩니다. 역사적 circuit relation은 [BatchJoinSplit16x32 reference](clairveil-batch-joinsplit-16x32-kr.md)에 설명되어 있습니다.
