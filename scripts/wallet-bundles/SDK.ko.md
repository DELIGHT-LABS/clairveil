# Clairveil 지갑 Go 모듈

[English version](SDK.md)

Maroo v0.11.1 테스트넷의 Clairveil v0.6.1용 로컬 빌드다.
정확한 소스 커밋과 원본 manifest 해시는 `BUILD.json`에 있다.
기존 `v0.6.1` 태그에는 이 지갑 API가 없다. 이 ZIP에는 지갑에 필요한 Go 패키지만 들어 있다.

## 시작하기

Go 1.26.12 이상에서 아래 두 파일 중 하나를 새 디렉터리에 푼다.

| 파일 | 용도 |
|---|---|
| `wallet-go.zip` | 기존 지갑 바인딩 모듈에 로컬 경로로 연결한다. Go 의존성 캐시가 필요하다. |
| `wallet-go-offline.zip` | `vendor/`가 들어 있다. 이 모듈에서 직접 오프라인 테스트와 바인딩 빌드를 할 때 쓴다. |

`wallet-go/`가 지갑 Go 모듈의 형제 디렉터리인 경우 지갑의 `go.mod`에 아래 항목을 넣는다.

```go
require github.com/DELIGHT-LABS/clairveil v0.0.0
replace github.com/DELIGHT-LABS/clairveil => ../wallet-go
```

이 설정은 해당 모듈 전체에 적용된다. 이미 전체 Clairveil 노드를 가져오는 모듈에서는 같은
변경이 반영된 전체 소스 경로를 사용한다. Go는 의존 모듈의 `vendor/`를 상속하지 않는다.
독립 오프라인 빌드는 압축을 푼 `wallet-go/`가 주 모듈이어야 한다.

[사용 예제](consumer.go.txt)는 실제로 별도 지갑 모듈에서 빌드한 Go 코드다.
지갑은 시드 보관, 사용자 승인, 신뢰된 체인 조회, 스캔·입력 선택, 바인딩, 기기 자원 관리,
외부 트랜잭션 서명·제출을 담당한다. SDK는 감사 암호화, 소유자 서명 연동, witness 준비,
증명과 검증, V2 메시지 생성을 처리한다. 시드나 실제 witness는 기록하지 않는다.

## 번들 선택

`mobile-raw.zip` 또는 `mobile-compressed.zip`을 풀면 `index.json`과 네 개의 조각 ZIP이 나온다.
릴리스 해시를 확인하고 해당 형식의 `common.zip`과 필요한 회로 ZIP을 같은 새 디렉터리에 푼다.
`raw`는 PK 점 압축을 미리 풀었고, `compressed`는 저장 공간을 절약한다. 둘 다 기존 VK를 쓴다.
`Load`는 raw, `LoadCompressed`는 compressed를 읽는다. 사용 후 `Close`한다.

- [거래 준비와 제출, 일회성 외부 prover](../../x/privacy/client/sdk/wallet/README-kr.md)
- [로컬 증명과 VK 검증](../../x/privacy/client/sdk/localprover/README-kr.md)
- [모바일 하드웨어와 브라우저 Worker 조건](../../x/privacy/crypto/WALLET-kr.md)

기본은 로컬 실행이다. 외부 prover에 동의하면 해당 거래의 전체 witness가 전달된다.
사용자가 ‘이번만 재단 이용’을 선택할 때만 지갑이 `ProveWithOnce`를 호출한다.
지원되지 않는 기기의 거래 준비 단계는 외부 증명으로 대체할 수 없다.

## 오프라인 검증

오프라인 ZIP의 `wallet-go/`에서 실행한다. 아래 환경 변수에는 압축을 푼 raw 파일의 경로를 지정한다.
빈 디렉터리나 최상위 ZIP의 경로를 지정하면 테스트가 실패한다.

```sh
export GOWORK=off GOPROXY=off
export CLAIRVEIL_WALLET_TEST_RAW=/absolute/path/to/raw-files
go test -mod=vendor -count=1 ./...
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -mod=vendor -tags=clairveil_wallet ./...
GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go build -mod=vendor -tags=clairveil_wallet ./...
GOOS=js GOARCH=wasm go build -mod=vendor -tags=clairveil_wallet ./...
```

이 명령들은 라이브러리를 검사한다. 앱용 AAR·XCFramework·WASM 엔트리 및 Worker는
지갑별 바인딩에서 만든다. 검증에는 합성 공개 벡터만 사용한다.
하위 문서의 `make` 명령은 Core 전체 저장소에서 실행하는 릴리스 검증용이다.
