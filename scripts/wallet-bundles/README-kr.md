# Maroo v0.11.1 테스트넷 지갑 번들

[English version](README.md)

Clairveil v0.6.1의 기존 설정으로 입금·단일 2×2 이체·출금용 파일을 만든다.
저장소 루트에서 Python 3.11 이상과 Go를 사용한다. 외부 업로드는 없다.

```sh
make wallet-bundles WALLET_ARTIFACTS=/path/to/original WALLET_OUT=dist/wallet-test
(cd dist/wallet-test && shasum -a 256 -c SHA256SUMS)
```

원본 디렉터리는 기존 `privacy_zk_manifest.json`과 회로 파일이 있는 위치다.
출력에는 새 경로를 지정한다. [고정한 파일 정보](../../x/privacy/client/sdk/localprover/release.json)와
원본·변환본·ZIP 내부 파일이 일치해야 결과가 생성된다. 기존 출력은 덮어쓰지 않는다.
`rawkey`는 빌드 중에만 PK를 gnark 비압축 형식으로 변환한다.

| 경로 | 내용 |
|---|---|
| `mobile-compressed.zip`, `compressed/` | 원본 점 압축 PK와 DEFLATE로 묶은 부분 ZIP |
| `mobile-raw.zip`, `raw/` | 점 압축을 푼 PK와 STORE 방식의 부분 ZIP |
| 각 형식의 `index.json` | 원본 manifest 식별자, 조각별 회로·파일·크기·SHA-256 |
| `common.zip` | 기존 manifest와 VK 4개. 전체 회로 집합의 식별자를 보존한다. |
| `deposit.zip`, `transfer.zip`, `withdraw.zip` | 각 회로의 R1CS와 PK |

앱에 릴리스별 최상위 ZIP 또는 인덱스의 SHA-256을 고정한다. 같은 형식의
`common.zip`과 필요한 회로 조각만 검증해 새 디렉터리에 푼다. 설치 중 기존 경로를
덮어쓰지 않는다. 두 형식을 혼합하지 않는다. Manifest는 개발용 테스트넷 원본이며
그 안의 절대 경로는 설치 위치로 사용하지 않는다. 배치 증명용 PK와 R1CS는 포함하지 않는다.

## 지갑팀 전달용 Go 소스

Core 전체 저장소에서 `make wallet-sdk`를 실행하면 현재 로컬 커밋에서 휴대용 패키지를
추출하고 별도 소비자 모듈에서 다섯 대상을 빌드한다. Python 3.12 이상, Go 1.26.12 이상과
로컬 Go 의존성 캐시가 필요하다. 새 출력 위치는 `WALLET_SDK_OUT`으로 지정한다.
`wallet-go.zip`은 최소 소스이고 `wallet-go-offline.zip`은 vendor 소스를 포함한다.
사용법과 빌드한 예제는 각 ZIP의 `README.md`와 `example.go.txt`에 있다.
