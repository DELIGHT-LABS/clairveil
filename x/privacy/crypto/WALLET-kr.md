# v0.6.1 테스트넷용 비밀 연산 실행 조건

[English version](WALLET.md)

`CheckWalletProfile()`로 준비 단계의 지원 여부를 먼저 확인한다.
`ErrUnsupportedSecretProfile`이면 거래 준비를 중단한다. 원격 증명으로 전환해도 비밀 연산은
지갑에 남는다. 이미 생성된 witness를 받는 prover와 공개 검증기는 별도로 동작한다.

| 빌드 | 거래 준비 조건 |
|---|---|
| 기본 | 기존 Darwin·Linux amd64/arm64 정책 적용 |
| `-tags=clairveil_wallet` + Android·iOS arm64 | AES·PMULL·DIT가 모두 감지된 경우 허용 |
| `-tags=clairveil_wallet` + js/wasm | 보안 컨텍스트의 교차 출처 격리 전용 Worker와 WebCrypto 필요 |
| `purego` 또는 필수 CPU 기능 비활성화 | 거부 |

지갑 태그는 테스트넷용으로 명시적으로 선택한다. 감사자 키 가져오기·생성, 감사 복호화,
감사 키 소유 증명에는 기존 네이티브 검사를 유지한다. 체인 바이너리에는 태그가 필요 없다.
앱과 바인딩이 한 프로세스에 포함될 때 태그는 해당 Go 빌드 전체에 적용된다.

브라우저에서는 `COOP: same-origin`과 `COEP: require-corp` 등으로
`crossOriginIsolated`가 참이도록 구성한다. Worker는 지갑이 소유하는 코드와 신뢰한
입력만 실행한다. 비동기 WebCrypto를 호출할 수 있게 JS 이벤트 핸들러는 Go 고루틴을 시작한 뒤
즉시 반환한다. 키는 AES-GCM 연산 한 가지 용도의 추출 불가 WebCrypto 키로 가져온다.
시드에서 파생한 키와 ECIES 공유점에서 파생한 키 모두 같은 암호문 형식을 유지한다.
WebCrypto를 쓸 수 없으면 Go 소프트웨어 AES로 대체하지 않는다.

BN254 비밀 연산은 기존 고정 폭 구현을 사용한다. 브라우저 JIT에서 네이티브 DIT와 동등한
타이밍 특성은 보장되지 않는다. 격리 검사도 악성 지갑 코드나 이미 침해된 JS 환경을
탐지할 수 없다. 검증은 합성 거래로 수행하며 실사용 키를 도입하기 전에는 대상 런타임의
부채널과 잔존 메모리를 별도로 평가한다. 원본 시드와 비밀 입력을 로그·저장소로 내보내지 않는다.
