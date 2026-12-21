# Local Prover Go API

[English version](README.md)

Maroo v0.11.1 테스트넷의 Clairveil v0.6.1 회로 3개에 한정한다.
[번들 생성 방법](../../../../../scripts/wallet-bundles/README-kr.md)에 따라 같은 디렉터리에
`common`과 선택한 회로 하나를 설치한다.

```go
import "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"

func prove(dir string, fullWitness, approvedPI []byte) ([]byte, error) {
    defer clear(fullWitness)
    p, err := localprover.Load(dir, localprover.Deposit)
    if err != nil {
        return nil, err
    }
    defer p.Close()
    return p.Prove(fullWitness, approvedPI)
}
```

- 회로 ID는 `Deposit`, `Transfer`, `Withdraw` 중 하나다. `Load`는 raw 전용이다.
  점 압축 원본은 `LoadCompressed`로 명시한다. 로딩 실패 시 자동 전환하지 않는다.
- `LoadFromFS`, `LoadCompressedFromFS`는 `fs.FS`를 받는다. 정확한 길이를 반환하고
  seek 또는 재열기가 가능해야 한다. 파일 전체를 검증하고 두 번째 읽기에서 블록별로 다시 대조한다.
- `fullWitness`는 gnark v0.14 전체 witness 직렬화 결과다. `approvedPI`는 승인한 거래에서
  독립적으로 계산한 23개의 32바이트 big-endian 필드다. 공개 witness 헤더를 포함하지 않는다.
  지갑은 입력 버퍼를 호출 중 변경하지 않고 종료 직후 지운다.
- `Prove`는 같은 인스턴스에서 직렬 실행되고 검증한 164바이트 proof를 반환한다.
  `Close`는 진행 중인 증명 종료 후 큰 키와 회로 참조를 놓는다. Go GC의 즉시 메모리 회수를 보장하지 않는다.
- 외부 증명은 `LoadVerifier` 또는 `LoadVerifierFromFS`로 common만 읽어
  `Verify(proof, approvedPI)`로 검사한다. 먼저 신뢰된 체인 조회 결과와 네트워크, 활성 키,
  만료 및 `ManifestHash()`를 대조한다. 검증 오류가 있으면 서명하지 않는다.
- gnark v0.14는 실패한 제약식에 비밀값을 출력할 수 있다. 이 패키지는 초기화 시
  프로세스 전역 gnark 로거를 비활성화한다. 전용 작업 환경에서 사용하고 로거를 재설정하지 않는다.
  실제 witness는 로그·크래시 보고서·디스크에 기록하지 않는다.

## 검증

저장소 루트에서 `make wallet-verify`를 실행한다. Python 3.12 이상과
로컬 Git 이력의 `v0.6.1` 커밋이 필요하다. 두 번들의 회로별 조각으로 증명을 만들고
임시 디렉터리에서 원래 검증기로 교차 검증한다. `testdata/*.json`은 공개 합성 자료이며
`fullWitness`, `expectedPI`, Android에서 생성한 `proof`, `verificationKey`를 base64로 담았다.
증명 바이트의 동일성 대신 검증 성공으로 판단한다.
