# Clairveil JSON Schema

영문: [README.md](README.md)

이 machine-readable contract는 wallet-facing fixture와 canonical prover HTTP API를 설명하며 protocol verification을 대체하지 않습니다.

| Schema | 목적 |
| --- | --- |
| `clairveil-js-wallet-contract.schema.json` | `x/privacy/client/sdk/conformance/testdata`의 wallet conformance fixture shape |
| `clairveil-proverd-http-api.schema.json` | 현행 audit-field fixture와 보관된 general HTTP·deposit fixture의 Draft 2020-12 스키마 |

Wallet fixture 검증:

```bash
npm --prefix examples/js-sdk-fixture-validator run validate
```

Prover fixture 검증:

```bash
make docs-check
go test ./x/privacy/client/sdk/conformance -count=1
```

`make docs-check`는 `TestProverHTTPSchemaContract`를 실행합니다. 이 테스트는 Go 라이브러리
`github.com/santhosh-tekuri/jsonschema/v6`로 fixture와 잘못된 입력 예시를 검사합니다.
Go conformance test는 fixture 값과 실제 상수·동작 규칙의 일치 여부를 검사합니다.

Schema는 field, type, version, address/hash format, fixed array, cursor/version
field, amount/coin string, route/envelope/error 구조를 검사합니다. Payload/disclosure
digest 재계산, 복호화, Merkle path, cursor 전진, reservation 동작, proof는 검증하지
않으며 SDK와 Go test가 이를 강제합니다.

[현행 prover route](../clairveil-proverd-http-api-kr.md#현재-route)는 입금 증명도 처리합니다.
NoteV1, batch, disclosure-blinding, fixed-payload normative vector는 `x/privacy/client/sdk/conformance/testdata`에 있으며, gate는 [테스트 가이드](../clairveil-testing-guide-kr.md)에서 선택합니다.
