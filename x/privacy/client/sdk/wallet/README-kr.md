# v0.6.1 지갑용 Go API

[English version](README.md)

대상은 Maroo v0.11.1 테스트넷과 고정된 Clairveil v0.6.1 회로다.
브라우저와 모바일에서는 [실행 조건](../../../crypto/WALLET-kr.md)을 먼저 확인한다.
이 패키지는 `localprover`를 포함하므로 전용 프로세스나 Worker에서 쓴다.
gnark 로거는 프로세스 전체에서 비활성화된다.

## 지갑에 연결하는 순서

1. 신뢰하는 체인에서 `AuditConfiguration`을 조회한다. 응답의 `state_height`에 고정해
   `AuditKeySchedule`과 활성 epoch의 `AuditKey`를 조회한다. 세 응답의 높이와
   바이트 필드를 그대로 `ChainState`에 넣어 `ActiveSnapshot(chainID, state)`을 호출한다.
   회로 식별자, 중단 여부, 키 소유 증명과 활성 시점이 맞아야 한다. 조회 결과의 출처 인증은
   지갑이 맡는다. 공격자가 만든 감사 키도 소유 증명을 만들 수 있다.
2. 지갑이 사용자에게 승인받은 금액과 수취인을 준비한다. 금액은 최소 단위 정수 문자열을
   `amount.Parse`로 읽는다. `AccountPrefix`는 신뢰한 네트워크 설정을 사용한다.
   Maroo는 `maroo`, shielded address는 `clairs`를 사용한다.
3. 지갑이 스캔한 노트와 인증 경로를 넘긴다. `SpendInput`의 `Index`는 0부터 시작한다.
   `Siblings`는 잎부터 32개, 각 32바이트 big-endian이다. 승인된 최신 루트와
   미사용 여부, 자산 등록 상태, 중복 예약은 지갑이 확인한다. SDK가 경로와 소유자, 자산, 금액을 검사한다.
4. 준비 직후 `defer p.Clear()`를 등록한다. 선택한 회로를 읽고 `ProveLocal`을 호출한다.
   증명 전후에 `SnapshotSource`를 다시 호출한다. 실패나 취소 시에도 준비 객체는 소진된다.
5. 제출 직전에 새 스냅샷으로 `msg.ValidFor(current, time.Now())`를 확인한다.
   `msg.TypeURL()`과 `msg.Value()`를 그대로 Cosmos Tx의 Any에 담는다. 지갑이
   수수료·계정 순번을 정하고 외부 트랜잭션 서명과 전송을 처리한다.

| 작업 | 준비 API | 범위 |
|---|---|---|
| 입금 | `PrepareDeposit(tx, rootSeed, memo)` | 기존 지갑과 동일한 32바이트 privacy root seed로 자신에게 입금 |
| 단순 이체 | `PrepareTransfer(tx, inputs, shieldedRecipient, memo, owner)` | 실제 입력 2개, 수취인 1명, 본인 잔돈 1개. all-private, 별도 self-view payload 생략 |
| 출금 | `PrepareWithdraw(tx, input, accountRecipient, owner)` | 한 노트 전액. 부분 출금은 지갑이 먼저 금액에 맞게 노트를 분할 |

금액이 0인 노트도 트리에 등록된 실제 노트여야 한다. 소프트웨어 키는 `OwnerFromSeed(rootSeed)`로
연결한다. 별도 서명기를 쓸 때는 `Owner{ShieldedAddress: ownAddress, Sign: signer}`를 넘긴다.
본인 주소는 지갑의 신뢰된 키에서 독립적으로 얻는다. 입력 노트나 경로 제공자가 알려준 주소를
쓰면 제3자 조회 키로 잔돈이 암호화될 수 있다. SDK는 입력마다 본인 지출 키와 조회 키를 모두
확인하고 본인 주소로 잔돈을 암호화한다. `OwnerSigner`는 최종 intent에 대한 로컬 서명 콜백이다.
시드를 prover에 전달하지 않는다. 지갑이 사용 후 시드 버퍼를 지우고 콜백을 보존하지 않는다.

## 로컬 입금 예제

```go
func deposit(ctx context.Context, tx wallet.Transaction, rootSeed []byte,
    dir string, refresh wallet.SnapshotSource) (*wallet.Message, error) {
    p, err := wallet.PrepareDeposit(tx, rootSeed, "")
    if err != nil { return nil, err }
    defer p.Clear()
    prover, err := localprover.Load(dir, p.CircuitID())
    if err != nil { return nil, err }
    defer prover.Close()
    return p.ProveLocal(ctx, prover, refresh)
}
```

점 압축 원본에는 `LoadCompressed`, 브라우저의 가상 파일 시스템에는 `LoadFromFS` 또는
`LoadCompressedFromFS`를 사용한다. [번들 형식](../localprover/README-kr.md)과 맞아야 한다.
지갑 구현에서 증명 실패, 메모리 부족, 취소를 구분하고 자동으로 외부 전송하지 않는다.
`context` 취소 시 실행이 끝난 결과를 버린다. gnark 계산을 즉시 멈추려면 지갑이
해당 Worker 또는 전용 프로세스를 종료한다. Go와 JS의 모든 메모리 복사본 삭제는 보장되지 않는다.

로컬 검증은 저장소 루트에서 `make wallet-verify`로 실행한다.
합성 입력을 이용해 입금 두 번, 두 잎 이체, 잔돈 출금 경로를 검사한다.
기존 체인 버전의 메시지 재인코딩, PI23, Groth16 검증, 감사 복호화도 함께 대조한다.
원본 keeper와 테스트용 은행 상태에서 네 건을 순서대로 적용하고 잔액과 재사용 거부를 검사한다.

## 지갑에서 prover를 교체할 때

기본 경로는 위의 `ProveLocal`이다. 별도 구현은 `prover.Executor`의
`ProveAuditField(context.Context, prover.Request) (*prover.Response, error)`를 구현한다.
지갑이 자체 로컬 엔진이나 사용자가 승인한 외부 서비스를 한 건씩 선택한다.
Go SDK는 서버 주소와 승인 상태를 저장하지 않는다.

```go
// executor와 refresh는 지갑이 제공한다. 외부 전송은 이 거래에 대한 동의가 필요하다.
defer p.Clear()
vk, err := localprover.LoadVerifier(commonDir, p.CircuitID())
if err != nil { return nil, err }
return p.ProveWithOnce(ctx, executor, vk, refresh)
```

- 외부 실행은 사용자가 해당 거래에서 ‘이번만 재단 이용’을 선택한 뒤에만 호출한다.
  전체 witness에 입력 노트의 금액·난수·경로와 감사 암호화 난수, 수신 키, 거래 관계가
  포함된다. 시드와 지출 비밀키는 포함되지 않는다. 외부 서비스는 이를 볼 수 있다.
  SDK의 응답 검증만으로 서버의 보관·복제를 막을 수 없다.
- 실패한 로컬 증명을 다시 시도할 때는 새로 준비한다. 명시적 승인 없이 자동 재전송,
  리디렉션, 로그·분석·크래시 보고서 전송을 하지 않는다. 네트워크·인증 설정과 서버 신뢰
  판단은 지갑이 관리한다. 준비 단계의 `ErrUnsupportedSecretProfile`은 외부 증명으로 해결되지 않는다.
- `Request`는 빌려 쓰는 메모리다. 콜백이 끝나기 전에 읽기를 완료한다. 기존 개발용
  `POST /v2/prover/audit-field`는 `json.Marshal(request)`로 직렬화한 V1 요청을 사용한다.
  JSON 사본도 사용 후 지운다. 응답은 1 MiB 이하로 제한하고 `prover.DecodeResponseJSON`으로
  읽는다. 자체 구현은 `request.Reply(proof)`로 응답을 만들 수 있다.
- SDK가 응답의 회로, manifest, PI23을 원래 준비한 값과 비교하고 로컬 VK로 증명을 검증한다.
  `Reply`와 `BoundProof`는 단독으로 증명 검증을 수행하지 않는다.
- Cosmos SDK를 이미 사용하는 Go 프로그램은 `provertransport.ProvePreparedAuditFieldWith`에
  `*localprover.Prover` 또는 승인된 `HTTPProverClient`를 전달할 수 있다.
