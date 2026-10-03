# Clairveil Threat Model

This document summarizes the security boundaries of the Clairveil repository itself. Clairveil is not a production chain. It is a standalone privacy core that provides a reusable `x/privacy` module, reference `clairveild`, companion `clairveil-proverd`, fixtures, walkthroughs, and SDK handoff material. The downstream project that imports Clairveil decides and owns the real production chain, bespoke feature coupling, validator operations, audit epoch-key custody, and remote prover exposure policy.

Korean version: [clairveil-threat-model-kr.md](clairveil-threat-model-kr.md)

> Current-runtime scope: the live prover surface is development-only `POST /v2/prover/audit-field`. NoteV1, batch, and `/v1/prover/*` discussions below are retained legacy threat-analysis context, not current deployment guidance.

## 1. Basic Assumptions

- `clairveild` in this repo is a sample/reference chain.
- External projects use Clairveil by forking it or importing `x/privacy`, proto, Go SDK helpers, fixtures, and prover contracts.
- `clairveil-proverd` is a reference companion prover that supports both local daemon and remote sidecar models.
- The downstream wallet/chain decides whether to deploy a local prover, remote prover, browser/WASM prover, or hybrid model.
- Custody, access control, governance rotation, and incident response for audit epoch private keys are downstream production responsibilities.
- This is a repo-grounded threat model, not a formal third-party audit report.

## 2. Architecture

```mermaid
flowchart LR
  Wallet["Web wallet / JS SDK / CLI"] -->|"query: tree, scan_events, nullifiers, audit config"| Node["clairveild or downstream chain"]
  Wallet -->|"tx: deposit, transfer, withdraw"| Node
  Wallet -->|"optional proof request"| Prover["clairveil-proverd local/remote"]
  Prover -->|"load proving artifacts"| Artifacts["ZK artifacts: R1CS/PK/VK/manifest"]
  Node --> Privacy["x/privacy keeper"]
  Privacy --> State["Commitments, roots, nullifiers, events"]
  Auditor["External auditor operator"] -->|"retained epoch private keys"| Wallet
  Privacy -->|"public initial key and epoch schedule"| Node
```

## 3. Main Protected Assets

| Asset | Why It Matters | Handling In This Repo |
| --- | --- | --- |
| User root seed, spend/view/disclosure secret | Root of shielded note ownership and decryption authority | Provides keyring-based derivation and CLI/SDK helpers, but production custody is downstream responsibility |
| Local wallet note cache | Can contain note amount, randomness, nullifier, and scan height | Stores JSON files with `0600` and backs up/resets corrupt files |
| Prepared transfer/withdraw prover payload | Contains note metadata, Merkle path, signature, and disclosure payload for proof generation | Detects mutation with payload hash, writes files with `0600`, and requires sensitive-data treatment when sent to remote prover |
| Sender self-view disclosure payload | Encrypted metadata for recovering details of the sender's own sent transfers | Stores only digest/payload without exposing the target pubkey in events, and provides verification helpers |
| Transfer view tags | Public 2-byte scan hints included in the signed canonical transfer effect but not ownership evidence | Treats tags as untrusted hints; safe default wallet scan full-decrypts on mismatch |
| ZK proving/verifying artifacts | Trust base for proof generation/verification | Consensus pins circuit set, VK hashes, and public-input schema digests; local verifier identity must match before startup/readiness |
| On-chain privacy state | commitments, historical roots, nullifiers, indexed privacy events | Keeper performs canonical field validation, nullifier replay checks, and Merkle capacity/corrupt-state guards |
| Audit epoch private keys | Can decrypt the V2 envelopes addressed to their epochs | Private-key custody is downstream responsibility; repo accepts public key/PoP configuration and provides external provenance verification |
| Prover bearer token | Access control for remote proof API | Requires an env-var bearer token except for literal loopback IP binds; production auth policy remains downstream responsibility |

## 4. Trust Boundary

| Boundary | Untrusted Input | Defense |
| --- | --- | --- |
| Wallet/CLI to chain tx | malformed proof/point/signature, duplicate or reused nullifier/commitment, wrong root/chain/expiry/recipient/output/disclosure | canonical decoders, local/global uniqueness checks, historical-root recomputation, `TransferIntentV2`/`SpendIntentV2`, gas-precharged Groth16 verification |
| Query client to chain | invalid hex, missing commitment, corrupted tree state, malformed scan cursor/nullifier batch | query validation, `Internal` error for invalid Merkle state, bounded event pagination, cursor projection versioning |
| Wallet to prover | oversized JSON, stale/tampered authority-equivalent witness payload, endpoint correlation | payload/proof hash validation, body limit, bearer auth required except for literal loopback IP binds, single endpoint/no failover by default; failover requires explicit opt-in |
| Prover/validator to artifact files | missing/tampered/stale R1CS/PK/VK | exact consensus identity comparison; validators require VK only, provers lazily load R1CS/PK; environment checksums cannot override identity |
| Restore/migration to Merkle state | partial `MerkleNode/*`, missing leaf, oversized rebuild | fixed-capacity guard, missing leaf/node explicit failure, `docs/clairveil-operations-guide.md#5-merkle-restore-validation` requiring sampled path verification |
| Downstream chain integration | wrong public initial audit key/PoP, wrong denom/prefix, missing V1/V2 query routes, custom policy conflict | integration guide, reference app, conformance fixture, walkthrough |

## 5. Threat Table

| Threat | Impact | Current Mitigation | Downstream Requirement |
| --- | --- | --- | --- |
| Reuse an already spent note | Double spend attempt | `MsgTransfer` and `MsgWithdraw` reject used nullifiers before state update | Keep keeper logic unchanged or preserve equivalent invariant during integration |
| Repeat one input/nullifier or output commitment inside a transfer | Inflate input value or create ambiguous output/state | circuit distinctness plus canonical local-set checks run before global lookups or state writes | Preserve both circuit and host checks |
| Reuse a commitment across deposit, transfer, or genesis import | Ambiguous leaf identity and scan/state corruption | one global commitment index and duplicate-rejecting append/import path | Migration tooling must preserve and validate global uniqueness |
| Replace transfer output, disclosure metadata, chain, or expiry | Spend owner funds with a different final effect | one owner signature authenticates the final effect-bound `TransferIntentV2`; keeper recomputes chain/payload digests | Do not reconstruct intent from untrusted prover output |
| Extend withdraw expiry, replay on another chain, or replace recipient | Unauthorized transparent release | `SpendIntentV2` binds current-context chain domain, raw recipient digest, and expiry; rejection begins at `block_time >= expiry` | Preserve raw recipient bytes and absolute expiry exactly |
| Submit proof for unknown root | Spend from non-existing tree state | keeper checks historical root before proof acceptance | Preserve historical root store through migration and snapshot restore |
| Fill or overflow Merkle tree | Undefined root/path behavior or consensus risk | fixed depth 32 capacity guard, batch capacity check for 2-output transfer, explicit overflow failure | Monitor `leaf_count`, `remaining_leaves`, usage thresholds; plan new pool/circuit before exhaustion |
| Restore partial Merkle state | Path or append may silently use zero sibling if state is corrupt | required leaf/node checks on path/append/rebuild; `docs/clairveil-operations-guide.md#5-merkle-restore-validation` requires sampled path recomputation | Restore `Leaf/*`, `MerkleNode/*`, `CommitmentIndex/*`, `HistoricalRoot/*`, and verify samples before resuming |
| Omit or forge V2 audit authorization | Auditor cannot verify/decrypt an asset transition | V2 asset validation requires the active epoch/key and a bound authorization envelope | Initialize the public key/PoP and preserve governance-controlled epoch history |
| Dictionary-attack a small disclosure space or violate disclosure/note secret separation | Recover metadata offline or create later linkability | versioned plaintext carries CSPRNG blindings; `DISCLOSURE-BLINDING-SEPARATION` V1 defines per-slot user-vs-note, full-vs-note, and full-vs-user inequalities plus exact sentinels; production circuit/native/prepared/structured pre-sign validation rejects `DBS_*` vectors | Wallets verify after decryption and before signing/proving; pin the rotated JoinSplit VK identity and discard old proof jobs (implementation of `DISCLOSURE-BLINDING-SEPARATION` is complete) |
| Expose sender self-view target pubkey | Observers can cluster sender transactions | self-view events omit the target pubkey and store only digest/payload | Do not add static sender disclosure pubkeys to downstream event/indexer schemas |
| Treat view tag mismatch as authoritative | Wallet may miss an owned note if a tx/event carries a tag whose exact bytes are authenticated but whose ownership derivation is not circuit-constrained | SDK safe default full-decrypts on tag mismatch and only allows skip behavior as explicit fast mode | Web/mobile wallets must keep recovery/rescan support before enabling any skip-on-mismatch mode |
| Expose remote prover without auth/rate limit | DoS, cost abuse, metadata leakage | sample service supports body limits, read timeouts, bearer auth required except for literal loopback IP binds | Put remote prover behind TLS, mandatory auth, network ACL, quota/rate limit, monitoring |
| Remote prover learns proof payload data | Privacy metadata exposure to prover operator | architecture keeps proof generation separable but payload is still sensitive | Prefer local prover for high privacy, or treat remote prover as a trusted service with contractual/logging controls |
| Tamper or substitute ZK artifacts | Consensus split or attacker-controlled verifier/prover setup | genesis/state pins exact ordered descriptors, VK SHA-256, and public-input schema SHA-256; mismatch blocks startup/readiness | Also use signed releases and reproducible generation/provenance policy |
| Compromise an audit epoch private key | Envelopes for that retained epoch become readable by attacker | repo does not custody production private keys | Use HSM/KMS or equivalent, least privilege, governance rotation, break-glass, audit logs |
| Compromise sender disclosure private key | Sent-transfer self-view payloads become readable by attacker | self-view uses the same derived disclosure key custody boundary as other disclosure flows | Protect disclosure keys with the same secure storage policy as spend/view material |

## 6. Code Evidence

- `x/privacy/keeper/msg_server.go`: recomputes chain/intent witnesses, validates uniqueness/roots/expiry, precharges proof gas, and keeps failure paths state-atomic.
- `x/privacy/keeper/tree.go`: defines `MerkleDepth`, `MaxMerkleLeaves`, capacity guard, rebuild bound, missing leaf/node checks.
- `x/privacy/keeper/grpc_query.go`: exposes tree/audit/disclosure/circuit/scan/nullifier queries and returns internal errors for invalid tree state.
- `x/privacy/types/intent.go`: defines non-reduced SHA-256 limbs, chain/recipient/payload digests, ordered sets, and `TransferIntentV2`/`SpendIntentV2` golden contracts.
- `x/privacy/types/msg.go`: validates canonical fields, local/global commitment/nullifier invariants, transfer view tags, and disclosure structure.
- `x/privacy/types/disclosure_blinding.go`, `x/privacy/client/sdk/transfer/payload.go`: define the secret-free `DBS_*` error contract, generate separated 2x2 blindings, reject prepared reuse before proving, and finalize outputs/disclosures/ciphertexts before one owner signature.
- `x/privacy/client/sdk/scan/service.go`: treats view tags as non-authoritative scan hints and supports cursor/batch query fallback.
- `x/privacy/client/sdk/withdraw/prover_payload.go`: validates withdraw prover payload metadata, asset denom/hash, recipient bytes, expiry, and payload hash.
- `x/privacy/client/sdk/disclosure/disclosure.go`: recomputes disclosure digest and verifies asset denom against asset id.
- `x/privacy/client/sdk/proverservice/service.go`: provides a reference HTTP service with health/readiness, bearer auth (an empty token is allowed only for literal loopback IP binds), request body limits, and server timeouts.
- `x/privacy/zk/identity.go`, `manifest.go`, and `schema.go`: compare local VK-only verifier identity to consensus and pin exact public-input schemas.

## 7. Residual Risk

- Current V2 audit plaintext/note relations and Aux byte binding do not guarantee recipient recovery-ciphertext decryptability. Mark receipt complete only after recipient decryption, an exact commitment match against an authenticated, finalized on-chain output, and a wallet update. Chain transaction success or audit decryption success cannot substitute for those steps.
- Custom note randomness/readers and enabled user/full disclosure blindings require independent CSPRNG input with sufficient entropy. Format, nonzero, inequality, and non-reuse checks cannot establish entropy; keep the inactive user-disclosure zero sentinel. Do not reuse note secrets/randomness across networks. Unlike transaction network binding, note commitments/nullifiers have no chain domain; changing that requires a separate note-version migration.
- Expert cryptographic review of Suite 2's Keccak-derived Poseidon2 constants and two-field SAFE initialization tag remains incomplete. These differences alone are not evidence of a successful attack, and unit tests do not replace security analysis. See the [circuit guide](clairveil-circuits.md) for the review and version boundaries.
- A circuit change that changes R1CS/PK/VK requires a new bundle, manifest, and consensus identity together. A transition preserving existing state is not implemented; the PreBlocker hook in `audit_upgrade.go` is not identity rotation. Do not overwrite DB identity automatically; existing chains require a separately agreed migration.
- Production MPC ceremony and source→R1CS→PK/VK provenance verification remain unmet deployment requirements. The single-party `clairveil-setup --development` flow and matching manifest checksums neither replace them nor establish audited-source equivalence.
- Repository-generated artifacts, including BatchJoinSplit16x32, are development-only; no formal trusted setup, production artifact release, or external audit has been performed.
- `clairveil-proverd` is a reference service. Remote production deployment still needs TLS termination, mandatory authentication, rate limits, abuse monitoring, and secret management.
- Local wallet files and prepared payloads are plaintext JSON with restrictive file permissions. This is acceptable for reference CLI/development, but production wallets should encrypt at rest.
- Health/readiness routes expose service metadata. This is low sensitivity for local samples, but remote deployments should keep them private or behind authenticated internal networks.
- The reference app intentionally excludes downstream EVM, policy module, precompile, IBC, wasm, and chain-specific governance/security policy.

## 8. Downstream Security Gate

Before a downstream project treats Clairveil as production-ready, it should at minimum complete:

1. Decide prover topology: browser/WASM, local daemon, remote sidecar, or hybrid.
2. Define remote prover authentication, TLS, rate limit, timeout, logging, and data-retention policy.
3. Define wallet storage encryption and seed/key derivation custody policy.
4. Define audit epoch private-key custody, governance rotation, and incident response.
5. Pin and verify the consensus `privacy-note-v1-u128-audit-field-v1` identity through the manifest/startup checks, and add signed artifact release metadata.
6. Run Clairveil conformance fixtures against the downstream JS/TS SDK.
7. Run local node e2e with downstream prefixes, denoms, public V4 audit configuration, and V1 wallet/V2 audit query routes.
8. Add chain-specific threat model for EVM, policy module, precompile, relayer, and frontend integrations.
9. Keep prover failover disabled unless the user explicitly accepts sending the same private witness to additional endpoints.

## 9. NoteV1 And Batch Chain-Core Threat Delta

### 9.1 Deposit Wallet-to-Prover Boundary

For `POST /v1/prover/deposit`, the wallet-to-prover trust boundary includes the receiver public keys, amount, asset ID, randomness, and commitment. The encrypted note, creator, denom, memo, seed, and chain ID remain outside it. A remote prover can correlate this witness metadata, so its body logs, telemetry, retention, authentication, admission, and readiness are security controls; automatic failover expands the protected-asset exposure. The route's exact contract is the [deposit API](clairveil-proverd-http-api.md#deposit), with shared transport controls in the [general HTTP API](clairveil-proverd-http-api.md).

The active identity is `privacy-note-v1-u128-audit-field-v1`, with required descriptors `deposit-audit-field-u128-v1`, `spend-audit-field-u128-v1`, `joinsplit-2x2-audit-field-u128-v1`, and `batch-joinsplit-16x32-audit-field-u128-v1`; the canonical payload contract is `privacy-fixed-v2`. Earlier state, raw ciphertext, JSON note/disclosure plaintext, three-circuit artifacts, proof jobs, and wallet caches are deliberately incompatible. Reusing them creates cross-version aliasing and stale-root risks, so the supported transition is fresh genesis plus artifact/cache deletion and full rescan.

New or clarified trust-boundary threats are:

- `AssetRegistryV1` is consensus-authoritative for the one-to-one denom/32-byte asset-ID mapping. Missing, colliding, or corrupt reverse entries must fail closed; clients must not construct a display denom from untrusted note bytes.
- Unified scan ordering is `(height, global_sequence, output_index)`. Partial cursor persistence can skip or duplicate outputs, and using a path from a different root invalidates the witness. Current-root paths read persisted incremental nodes and do not consume the online historical-rebuild budget. A missing cached current root fails closed with `FailedPrecondition` and requires offline repair; the query never rebuilds or writes cached tree state. A non-current historical path requires persisted root/count/height metadata; the public query admits at most 1,024 leaves and two concurrent rebuilds per keeper, otherwise it returns `ResourceExhausted`. Use the current root or a trusted local historical index above that online bound. The separate offline recovery/export bound remains `MaxMerkleRebuildLeaves` (1,048,576). Remote historical root/path requests also reveal wallet timing and state interest to the provider, so retain that privacy warning.
- `BatchJoinSplit16x32`, `MsgBatchTransfer`, and the keeper handler are live chain-core contracts. The circuit enforces exact active prefixes/sentinels, independent paths, owner/key constraints, active-only distinctness, conservation, disclosure roots, and one owner signature. The keeper re-derives the 12 public fields, checks global nullifier/commitment uniqueness and historical-root/capacity conditions, and fails closed on any mismatch.
- Batch enforces `DISCLOSURE-BLINDING-SEPARATION` per output slot in-circuit. Production 2x2 enforces the same output-0 relation in the circuit, native/prepared validator, and structured pre-sign boundary, and the JoinSplit development R1CS/PK/VK identity has been rotated. Implementation of `DISCLOSURE-BLINDING-SEPARATION` is complete, and the fresh security, protocol, chain-core, and client-integration gates are closed. SDK-wide cross-output/input freshness is a separate stronger policy; `BATCH-SIGNER-SECRET-FRESHNESS` closed its structured-signer enforcement, and the implementation added non-canonical BN254 alias rejection before signature release, as confirmed by independent publication validation. Independent publication validation passed with no unresolved security-relevant Medium finding and approved experimental source publication.
- The ante chain caps signed batch `Any.value` bytes at 128 KiB, including duplicate-singular-field encodings that decode to a smaller message. Cheap bounded message/proof framing then precedes deterministic `BatchGasModelV1` precharge; semantic validation, artifact load, and proof verification occur only after that charge. State writes occur only after proof success and are committed through one nested cache-context write, so injected scan failures and 2x2+batch or batch+batch nullifier conflicts roll back the whole effect.
- Batch ciphertext/disclosure bytes live once in `PrivacyScanOutputV2`. Minimal ABCI and indexed events expose effect ID, counts, roots, expiry, versions, relayer, and audit identity rather than duplicating payload bytes. Corrupt, orphan, non-adjacent, or version-mismatched typed records fail closed.
- The role-aware loader reduces unnecessary key exposure, but exact consensus identity remains mandatory. The reference admission bound is one in-flight plus four queued jobs per circuit and a positive 8 MiB body limit; zero is invalid. The raw transport handler retains the hard body cap but bypasses service-level bearer auth, gzip wire/decompressed limits, health/readiness policy, and server timeouts.
- Automatic prover failover stays off because private witness disclosure compounds across operators. Client cancellation cannot preempt an already running in-process solver, so admission can remain occupied and memory can remain allocated. Hard termination and OOM containment require process isolation, limits, and supervision outside the reference service.

The live public-input order is `MerkleRoot`, `ChainDomainHi`, `ChainDomainLo`, `ExpiresAtUnix`, `InputCount`, `OutputCount`, `NullifierRoot`, `CommitmentRoot`, `UserDisclosureRoot`, `FullDisclosureRoot`, `PayloadDigestHi`, `PayloadDigestLo`, with schema SHA-256 `5606327d69dcb06c00811f2135291d39a2ea1cedf554f114f7eb4a178098d333`. Any change requires a new identity/schema and security review.

The batch reference Go SDK, bounded remote prover, typed scanner, one-proof payroll graph, and batch CLI/tutorial are now inside this repository threat boundary. A downstream JS/TS product, formal setup, external audit, and production artifact custody/distribution remain outside it. Exposing raw handlers or ad hoc downstream variants would still expand the private-witness and compatibility boundary without the required review.
