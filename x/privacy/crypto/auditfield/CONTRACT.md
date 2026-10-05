# Suite 3 독립 계약

이 패키지는 감사용 canonical DTO와 codec의 단일 소유자다. 상위 `crypto`, `types`, SDK를 import하지 않는다. 이 문서는 P0 독립 계약과 P1 native 암호 API의 경계를 설명한다. 체인 출처 인증은 상위 계층의 책임이다.

## 형식과 의존 경계

- `F32`는 BN254 Fr의 정확한 32-byte big-endian 값이며 `0 <= x < 21888242871839275222246405745257275088548364400416034343698204186575808495617`이다. 비정규 값을 reduction하여 수용하지 않는다.
- 감사 version 2, suite 3, plaintext schema 1, context version 2를 사용한다. kind는 deposit=1, withdraw=2, transfer2x2=3, batch16x32=4뿐이다.
- 각 kind의 input/output capacity는 0/1, 1/0, 2/2, 16/32다. Batch의 활성 count는 각각 1..16, 1..32이고 나머지는 capacity와 정확히 같다.
- Envelope는 `Header32 || Nonce16 || E.X32 || E.Y32 || cipher[n] || tag32`다. Header는 `SHA256("clairveil.audit.envelope.v1")[0:16] || u16be(2) || u16be(3) || kind || inputs || outputs || zero[9]`이다. plaintext field 수와 frame byte 수는 각각 6/336, 2/208, 13/560, 177/5808이다.
- `EnvelopeFrame`/`ParseEnvelopeFrame`은 길이, header, count, 예약 바이트, Fr 정규성과 E의 on-curve·prime subgroup·nonidentity를 검사한다. `Point64`는 검증된 점만 보유하고 `AuditKey`는 정규 Point64로 KeyID를 재계산한다.
- Context는 nonce-free Kind와 PI0..20을 소유한다. T는 `[2,3,kind] || PI0..20 || nonce128`의 25 fields다. nonce는 실제 frame에서 얻는다. Context 구조 검사는 registry, 메시지, proof 또는 체인 출처 인증을 대신하지 않는다.
- `EncodeAuxFrame`은 독립 구조 encoder다. 중첩 recovery/disclosure envelope header·plaintext metadata 검증은 완료하지 않았으며, 중첩 payload의 완전한 message 의미 검증은 P4 adapter와 결합해야 한다. Aux는 `u16be(1)||kind||activeOutputCount` 뒤에 output 순서대로 recovery ciphertext, view tag, policy, mode, user digest, user target, user payload, self digest, self payload를 인코딩한다. 가변 bytes는 `u32be(length)||bytes`, policy는 u32be, mode는 u8, digest는 F32다. Audit envelope, commitment, proof, creator, fee는 Aux에 넣지 않는다. Recipient-encrypted target은 정규 compressed point와 subgroup을 검증하며 mode/policy/digest 일관성을 검사한다. Fixed payload 길이는 deposit recovery 406, transfer/batch recovery 438, view tag 2, public disclosure 400, encrypted disclosure 480 bytes다. 실제 generated `OutputEffect` adapter는 P4 소유다.

공개 domain helper는 다음 정확한 식을 제공한다. LP는 u32be 길이 prefix다.

- `NetworkDigest`: SHA256(`clairveil.audit.network.v1 || LP(chain_id) || genesis_nonce32 || LP(set_id)`), chain ID는 비어 있지 않은 printable ASCII다.
- `PublicTargetDigest`: SHA256(`clairveil.audit.public-target.v1 || kind || LP(address_bytes)`), deposit/withdraw에만 사용하며 canonical 주소 변환은 message adapter가 맡는다.
- `AuditContext.ContextHash`: SHA256(`clairveil.audit.context.v2 || F32(T[0]) ... F32(T[24])`).
- `DigestFields`는 SHA256 digest를 손실 없이 uint128 Hi/Lo로 나눈다. KeyID domain은 정의하되 검증되지 않은 raw point의 KeyID 생성 API는 공개하지 않는다.

`AuditPlain`의 일반 fmt/Text/JSON 출력은 차단한다. 명시적인 `Fields()`는 방어 복사를 반환하는 비밀값 export 경계이며 로깅에 사용하지 않는다. Go heap/register/compiler copy의 완전한 zeroization은 보장하지 않는다.

## 공개 schema와 manifest

Set ID는 `privacy-note-v1-u128-audit-field-v2`이다. `zk.AuditFieldCircuitIDs`는 다음 네 descriptor만 반환한다.

| Circuit ID | PI23 schema SHA256 |
|---|---|
| `deposit-audit-field-u128-v1` | `80b74ba0aa18f13e9379bf18df7a7828f1d0ae997da8339dc47dc88a5306ca9c` |
| `spend-audit-field-u128-v1` | `6e7576dea2a86f54d8606f0c88d64b5b814b5f4c36c0889dcc54af4a63546ce7` |
| `joinsplit-2x2-audit-field-u128-v1` | `1a2108c9101745f83aca90d0aca2f90cca143243c58364732c879329883518b7` |
| `batch-joinsplit-16x32-audit-field-u128-v1` | `e405f7e1c0bbed8168a93d9853ec6da3cb7acd5c35bb593e597a2839cebfd724` |

PI23 순서와 개수를 유지하며 `PublicAmount`는 uint128, `KeyEpoch`와 `ExpiresAtUnix`는 uint64다. encoding 이름의 소유자는 `PublicInputSchema()`다. `zk.PublicInputSchemaSHA256`는 기존 `clairveil.public-input-schema.v1` encoder를 사용한다. Schema hash preimage는 domain 뒤에 LP(circuit ID), u32be(field count), 각 field의 u32be(1-based index), LP(name), LP(encoding) 순이다.

`zk.AuditFieldArtifactDescriptors()`는 위 circuit 순서로 각각 R1CS, proving key, verifying key의 총 12개 descriptor를 반환한다. 파일 이름은 `privacy_` 뒤에 circuit ID의 hyphen을 underscore로 치환한 값과 `_r1cs.bin`, `_pk.bin`, `_vk.bin`을 붙인다. Checksum 변수 이름은 `CLAIRVEIL_` 뒤에 같은 stem과 suffix를 대문자로 치환하고 `_SHA256`을 붙인다.

`ValidateAuditFieldArtifactManifest`는 기존 manifest 구조의 version/curve/set, 정확한 descriptor 순서와 수, canonical lowercase SHA256, VK/schema identity 일치를 검사한다. 파일 읽기와 setup 신뢰 검증은 수행하지 않는다. 실제 artifact hash는 canonical serializer로 만든 bytes에서 구해야 한다. 현재 node와 prover는 `AuditFieldCircuitSetID`를 명시한 registry를 사용한다. `clairveil-setup --development`로 생성한 artifact는 development 전용이며 production trusted setup을 제공하지 않는다.

## 고정 공개 상수

`params_literals.go`는 80개 round constants와 9개 tag 객체(18 F32)를 BE32 literal로 저장한다. Accessor는 배열 복사본을 반환한다. Runtime에 상수 생성기나 임의 domain/AD 암호 API를 제공하지 않는다.

Poseidon2는 t=3, rate=1, capacity=2, x^5, RF=8, RP=56이다. 공개 reference는 [HorizenLabs/poseidon2 commit `055bde3f4782731ba5f5ce5888a440a94327eaf3`](https://github.com/HorizenLabs/poseidon2/tree/055bde3f4782731ba5f5ce5888a440a94327eaf3)의 `plain_implementations/src/poseidon2/poseidon2_instance_bn256.rs` 내 `RC3`다. 해당 원본 파일 SHA256은 `7b34cc6574424ea4ea56af1a8b568f99c449e092ceaa372e5226c4308937e7ac`이다. 64행 중 full round 0..3 및 60..63은 각 3개 값을 lane 순으로, partial round 4..59는 lane 0 값만 취한다. Partial 행의 lane 1/2는 모두 0이다. 이 순서의 80개 값을 reduction 없이 canonical BE32로 저장한다.

초기 external matrix를 한 번 적용한 뒤 4 full → 56 partial → 4 full round를 실행한다. 각 round는 상수 덧셈 → x^5 → matrix 순서다. External matrix는 대각2/비대각1, internal matrix는 전체1에 대각 `(1,1,2)`를 더한 행렬이다. Partial round는 lane 0에만 상수와 S-box를 적용한다. 같은 commit의 `poseidon2.rs` SHA256은 `09e1e033ca02ca9c136510cb4ffc619d4dc869b7cc97b0c3ee06152b1793360c`이며 `poseidon2_tests_bn256::kats`의 `[0,1,2]` 벡터를 native와 circuit 테스트가 각각 검증한다. 네 종류 암호화 KAT는 Rust 원본 RC3를 직접 읽는 독립 Python 정수 연산 reference로 계산했으며, SAFE tag는 SHAKE256으로 별도 재생성하고 DH는 affine Edwards 연산으로 대조했다. Runtime과 테스트는 네트워크나 upstream checkout을 요구하지 않는다.

80개 BE32 연결 SHA256: `f58a02b261e94419e962e7b72d759d7b4df69f02e25f56aea90f263dc4b03b37`.

Suite 2의 기존 Keccak 기반 상수와 출력은 새 의미로 재정의하지 않는다. Suite 3과 새 set ID는 새 개발 체인 전용이며 dual-suite decode나 이관을 제공하지 않는다. Fresh genesis, 새 network digest/KeyID/PoP, 네 회로의 새 R1CS/PK/VK와 manifest가 필요하다. 개별 circuit ID, PI23 schema/hash, artifact 파일명, AuditVersion=2 envelope 배치, V2 API 이름, MiMC/EdDSA 및 아래 SAFE tag는 유지한다.

Static tag preimage는 `clairveil.audit.static-tag.v1 || u32be(word_count) || words_u32be || LP(domain)`이다. Absorb(n)은 `0x80000000|n`, Squeeze(n)은 n이다. 인접 동일 operation은 tag 생성에서만 병합한다. SHAKE256 stream에서 32-byte BE 후보 `<p`인 값 두 개를 순서대로 채택하며 reduction하지 않는다.

| Tag 순서 | Domain | 병합한 IO |
|---|---|---|
| 0 | `clairveil.audit.field.kdf.v1` | A29, S2 |
| 1..4 | `clairveil.audit.field.ae.v1` | A30, n회 (S1,A1), S1; n=6,2,13,177 |
| 5..8 | `clairveil.audit.field.root.v1` | A34/A30/A41/A205, S2 |

18개 BE32 연결 SHA256: `7c7361d62619ba864102ab0fce835e3ff5ae264cc6e4e347cf1bf9f68b38d47c`.

실제 H2는 Squeeze(1)을 두 번 호출하며 두 번째 호출 전에 permutation이 필요하다. 위 S2는 tag preimage의 병합 표현이다. Initialization tag 2 Fr와 final authentication tag 1 Fr를 구분한다. Sponge/KDF/AE는 fixed native 산술로 실행한다. 공개 EncryptAudit는 fresh scalar/nonce를 샘플하며 DecryptAudit는 context/key/root/own-key/tag를 모두 확인한 뒤에만 plaintext를 반환한다.

상수 해시 및 upstream KAT 대조는 `go test ./x/privacy/crypto/auditfield -run T13`에서 실행한다. 제품 build는 외부 인계 경로나 네트워크에 의존하지 않는다. Fr/q 산술 provenance와 생성물 license는 `../internal/ctbn254`에 보존한다. 전문 암호검토 T20은 후속 수락 항목이다. Reference permutation 일치는 두-field SAFE 초기화 및 전체 구성의 안전성 검토를 대신하지 않는다.
