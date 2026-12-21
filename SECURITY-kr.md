# 보안 정책

Clairveil은 reusable privacy-core 저장소입니다. 의심되는 취약점은 public issue로 보고하지 마세요.

English version: [SECURITY.md](SECURITY.md)

## 지원 버전

| Line | 상태 |
| --- | --- |
| `main` | 지원되는 development line. Fix는 여기에 먼저 반영 |
| 최신 `v0.4.x` tag | Security assessment 지원. Backport는 case-by-case이며 명시적으로 공지 |
| `v0.3.x`와 이전 commit | 미지원 |

Clairveil은 pre-v1 experimental software입니다. Tag가 production readiness나 무기한 maintenance를 약속하지 않습니다. Exact tag/commit을 pin하고 그 ref의 문서를 읽으며 release note에서 명시적으로 지원하는 backport를 확인하세요.

## 취약점 보고

GitHub private vulnerability reporting으로 private report를 보내주세요.

```text
https://github.com/DELIGHT-LABS/clairveil/security/advisories/new
```

Private advisory form을 사용할 수 없다면 exploit detail을 public issue에 올리지 마세요. 먼저 private channel로 maintainer에게 연락하고 coordinated disclosure 절차를 기다려주세요.

이 experimental project에는 계약상 response-time SLA가 없습니다. Maintainer는 private advisory에서 triage, remediation, credit, disclosure timing을 조율합니다. 조율이 끝나기 전에 세부 내용을 공개하지 마세요.

가능하면 아래 정보를 포함합니다.

- 영향받는 commit, tag, branch
- 영향받는 component: 예를 들어 `x/privacy`, `clairveil-proverd`, ZK artifact tooling, CLI, fixture/schema, Docker packaging
- 재현 절차 또는 proof of concept
- 예상 impact
- 문제가 downstream production deployment에만 영향을 주는지, standalone reference repo에만 영향을 주는지, 둘 다인지

## 범위

In scope:

- `x/privacy`의 consensus 또는 state-machine safety 문제
- proof verification, payload binding, disclosure, nullifier correctness 문제
- Clairveil code로 인한 private key, viewing key, disclosure key, wallet note, prepared payload, prover metadata 노출
- remote prover authentication, timeout, body-limit, response-binding 문제
- release artifact, Docker packaging, schema, conformance fixture의 supply-chain 문제

이 standalone repository의 out of scope:

- downstream validator 운영
- downstream EVM, policy module, precompile, wasm, IBC integration
- downstream audit private key custody
- production web wallet encrypted storage 선택
- 이 repo에 구현되지 않은 production artifact signing 또는 ceremony policy

Out of scope 영역도 production에서는 중요한 위험입니다. Downstream project의 threat model과 release checklist에서 별도로 다뤄야 합니다.

## 기본 보안 검증

Maintainer는 아래를 실행해야 합니다.

```bash
make vulncheck
make release-check
```

`make vulncheck`의 조건부 예외는 [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932) 한 건입니다. Cosmos SDK는 로컬 ASCII 키 아머 처리에 지원이 중단된 독립 모듈 `golang.org/x/crypto/openpgp`를 사용합니다. 스캐너가 수정 버전을 보고하지 않는 동안에만 `v0.1.0-deprecated`의 `armor`와 `errors` 패키지에 예외를 적용합니다. 상위 모듈 `golang.org/x/crypto`에서 같은 항목이 검출되면 검사는 실패합니다. Downstream 프로젝트는 각 배포 환경에서 도달 가능성과 영향을 평가해야 합니다.
