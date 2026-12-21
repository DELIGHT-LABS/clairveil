# Standalone contract for Suite 2

[Korean version](CONTRACT-kr.md)

This package is the sole owner of the canonical audit DTOs and codecs. It does not
import the parent `crypto` package, `types`, or the SDK. This document describes the
boundary between the P0 standalone contract and the P1 native cryptographic API.
Higher layers are responsible for authenticating the source of chain data.

## Formats and dependency boundaries

- `F32` is an exactly 32-byte big-endian BN254 Fr value in the range
  `0 <= x < 21888242871839275222246405745257275088548364400416034343698204186575808495617`.
  Noncanonical values are rejected without reduction.
- The format uses audit version 2, suite 2, plaintext schema 1, and context version 2.
  The only kinds are deposit=1, withdraw=2, transfer2x2=3, and batch16x32=4.
- The input/output capacities in that order are 0/1, 1/0, 2/2, and 16/32. For a batch,
  the active counts are 1..16 and 1..32, respectively. For all other kinds, the counts
  must equal the capacities exactly.
- The envelope is `Header32 || Nonce16 || E.X32 || E.Y32 || cipher[n] || tag32`.
  The header is `SHA256("clairveil.audit.envelope.v1")[0:16] || u16be(2) || u16be(2) || kind || inputs || outputs || zero[9]`.
  The plaintext field counts and frame sizes in bytes, paired in the same order, are
  6/336, 2/208, 13/560, and 177/5808.
- `EnvelopeFrame` and `ParseEnvelopeFrame` check the length, header, counts, reserved
  bytes, and canonical Fr encoding. They also check that E is on the curve, belongs
  to the prime-order subgroup, and is distinct from the identity. `Point64` holds
  only validated points. `AuditKey` recomputes KeyID from the canonical Point64.
- Context holds Kind and PI0..20 without a nonce. T consists of the 25 fields
  `[2,2,kind] || PI0..20 || nonce128`. The nonce comes from the actual frame.
  Structural checks on Context do not replace registry, message, or proof checks
  or authentication of the source of chain data.
- `EncodeAuxFrame` is a standalone structural encoder. Validation of nested recovery
  and disclosure envelope headers and plaintext metadata is incomplete. Full message
  semantics for nested payloads require integration with the P4 adapter. Aux starts
  with `u16be(1)||kind||activeOutputCount`, followed in output order by recovery
  ciphertext, view tag, policy, mode, user digest, user target, user payload, self
  digest, and self payload for each output. Variable-length bytes use `u32be(length)||bytes`,
  policy uses u32be, mode uses u8, and digests use F32. Aux excludes the audit
  envelope, commitment, proof, creator, and fee. For a recipient-encrypted target,
  the encoder checks canonical compressed point encoding, subgroup membership, and
  consistency of mode, policy, and digest. Fixed payload lengths in bytes are 406
  for deposit recovery, 438 for transfer/batch recovery, 2 for the view tag, 400
  for public disclosure, and 480 for encrypted disclosure. P4 owns the adapter for
  the actual generated `OutputEffect`.

The public domain helpers implement the following exact formulas. LP denotes a
u32be length prefix.

- `NetworkDigest` computes SHA256(`clairveil.audit.network.v1 || LP(chain_id) || genesis_nonce32 || LP(set_id)`).
  The chain ID must be a nonempty printable ASCII string.
- `PublicTargetDigest` computes SHA256(`clairveil.audit.public-target.v1 || kind || LP(address_bytes)`).
  Only deposits and withdrawals use this digest. The message adapter handles
  canonical address conversion.
- `AuditContext.ContextHash` computes SHA256(`clairveil.audit.context.v2 || F32(T[0]) ... F32(T[24])`).
- `DigestFields` splits a SHA256 digest into uint128 Hi/Lo halves without loss.
  The KeyID domain is defined. The package exposes no API for generating a KeyID
  from an unvalidated raw point.

`AuditPlain` blocks ordinary fmt, Text, and JSON output. The explicit `Fields()`
method exports secrets by returning a defensive copy. Never use it for logging.
Complete zeroization of the Go heap, registers, and compiler-generated copies
is not guaranteed.

## Public schema and manifest

The set ID is `privacy-note-v1-u128-audit-field-v1`. `zk.AuditFieldCircuitIDs`
returns only the following four descriptors.

| Circuit ID | PI23 schema SHA256 |
|---|---|
| `deposit-audit-field-u128-v1` | `80b74ba0aa18f13e9379bf18df7a7828f1d0ae997da8339dc47dc88a5306ca9c` |
| `spend-audit-field-u128-v1` | `6e7576dea2a86f54d8606f0c88d64b5b814b5f4c36c0889dcc54af4a63546ce7` |
| `joinsplit-2x2-audit-field-u128-v1` | `1a2108c9101745f83aca90d0aca2f90cca143243c58364732c879329883518b7` |
| `batch-joinsplit-16x32-audit-field-u128-v1` | `e405f7e1c0bbed8168a93d9853ec6da3cb7acd5c35bb593e597a2839cebfd724` |

PI23 retains its field order and count. `PublicAmount` is uint128. `KeyEpoch` and
`ExpiresAtUnix` are uint64. `PublicInputSchema()` defines the encoding names.
`zk.PublicInputSchemaSHA256` uses the existing `clairveil.public-input-schema.v1`
encoder. The schema hash preimage consists of the domain, LP(circuit ID),
u32be(field count), then u32be(1-based index), LP(name), and LP(encoding) for each
field in order.

`zk.AuditFieldArtifactDescriptors()` returns 12 descriptors in the circuit order above,
with the R1CS, proving key, and verifying key for each circuit in that order. File
names start with `privacy_`, followed by the circuit ID with hyphens replaced by
underscores and one of `_r1cs.bin`, `_pk.bin`, or `_vk.bin`. Checksum variable
names start with `CLAIRVEIL_`, followed by the same stem and suffix in uppercase
and ending with `_SHA256`.

`ValidateAuditFieldArtifactManifest` checks the version, curve, and set in the
existing manifest structure, the exact descriptor order and count, canonical
lowercase SHA256, and matching VK and schema identities. It does not read files
or establish trust in the setup. Compute the actual artifact hashes over bytes
produced by the canonical serializer. The current node and prover use a registry
that explicitly specifies `AuditFieldCircuitSetID`. Artifacts generated by
`clairveil-setup --development` are for development only. They provide no production
trusted setup.

## Fixed public constants

`params_literals.go` stores 80 round constants and 9 tag objects (18 F32 values)
as BE32 literals. Accessors return copies of the arrays. The runtime exposes
neither a constant generator nor a cryptographic API for arbitrary domains or AD.

Poseidon2 uses t=3, rate=1, capacity=2, x^5, RF=8, and RP=56. The external matrix
has 2 on the diagonal and 1 elsewhere. The internal matrix starts with 1 in every
entry and adds `(1,1,2)` to the diagonal. Rounds 0..3 and 60..63 use 3 constants each. All other
rounds use 1 each. First compute the LegacyKeccak256 hash of the public seed
`Poseidon2-BN254[t=3,rF=8,rP=56,d=5]`. Starting with the next hash, interpret
successive hashes as big-endian integers and reduce them modulo p to obtain 80
constants. These correspond to the pinned gnark 0.14.0 and gnark-crypto 0.19.2.
We make no claim that they are official Grain-generated constants.

The SHA256 of the 80 concatenated BE32 values is `798b5a6caa6424ba671230365e197d380a329f84eb153d750ddc03aaeebdb92d`.

The static tag preimage is `clairveil.audit.static-tag.v1 || u32be(word_count) || words_u32be || LP(domain)`.
Absorb(n) encodes as `0x80000000|n` and Squeeze(n) as n. Merge adjacent identical
operations only for tag generation. From the SHAKE256 stream, accept the first two
32-byte big-endian candidates satisfying `<p` in order, without reduction.

| Tag order | Domain | Merged I/O |
|---|---|---|
| 0 | `clairveil.audit.field.kdf.v1` | A29, S2 |
| 1..4 | `clairveil.audit.field.ae.v1` | A30, n repetitions of (S1,A1), S1 for n=6,2,13,177 |
| 5..8 | `clairveil.audit.field.root.v1` | A34/A30/A41/A205, S2 |

The SHA256 of the 18 concatenated BE32 values is `7c7361d62619ba864102ab0fce835e3ff5ae264cc6e4e347cf1bf9f68b38d47c`.

H2 actually calls Squeeze(1) twice, with a permutation required before the second
call. S2 above is the merged representation in the tag preimage. The initialization
tag consists of 2 Fr elements. The final authentication tag consists of 1 Fr element.
Sponge, KDF, and AE run with fixed native arithmetic. The public EncryptAudit samples
a fresh scalar and nonce. DecryptAudit returns plaintext only after checking the
context, key, root, own key, and tag.

Run `go test ./x/privacy/crypto/auditfield -run T13` to regenerate the constants
and compare the hashes. Product builds have no dependency on external handoff paths
or the network. `../internal/ctbn254` preserves the provenance of Fr/q arithmetic
and licenses for generated code. Full T01/T19 and the specialist cryptographic
review T20 remain follow-up acceptance items.
