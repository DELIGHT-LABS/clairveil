# Changelog

All notable changes to Clairveil are documented in this file.

[Release versioning rules](CONTRIBUTING.md#release-versioning-rules) are maintained with the repository instructions. Release contents and verification are defined by [the selected-path manifest](scripts/release-pack-paths.txt) and [the required-file manifest](scripts/release-pack-required-files.txt).

## v0.7.0 - 2026-11-30

### Suite 3 and downstream compatibility

- Suite 3 uses the pinned HorizenLabs BN254 Poseidon2 constants and the circuit set `privacy-note-v1-u128-audit-field-v2`. The reference node starts a fresh Suite 3 privacy genesis. Distributing a new binary alone cannot migrate an existing Suite 2 privacy state. A downstream chain that continues at an upgrade height must supply its own state transition.
- Use one matching manifest and new R1CS, proving keys and verifying keys for all four circuits. Validators need the manifest and verifying keys. An existing audit key pair can be retained by deriving the Suite 3 `KeyID` and generating a new proof of possession for the network, epoch and activation height. Regenerate prepared proof jobs and use separate wallet and scan caches for the new privacy state. The V2 API, envelope layout, individual circuit IDs and PI23 schemas are compatible at the interface level. [Operations guide](docs/clairveil-operations-guide.md)
- Pin `github.com/DELIGHT-LABS/clairveil v0.7.0` and build with Go 1.26.11 or later. Hosts configure the trusted epoch-1 `ExpectedInitialAuditKey` and validate key history and reserve collateral on restore. Older V4 exports with omitted unused reserve rows require an independently trusted reserve checkpoint. The public `app.NewAnteHandler` now checks and deducts fees. Hosts using it should check for duplicate fee decorators. [Cosmos integration guide](docs/clairveil-downstream-cosmos-integration-guide.md)

### Keeper, prover and clients

- Hosts can register audit services before runtime initialization with `NewAuditAppModule`, restore the runtime after DB or snapshot loading, and use `GetMeteredAuditScanPageV2` to charge EVM scan gas before cryptographic work. Scan pagination preserves the cursor at byte limits.
- The HTTP prover requires `CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN` unless bound to a literal loopback IP. A configured token also protects health, readiness and metrics routes. Custom provers bind responses to the locally verified artifact manifest. [Prover HTTP API](docs/clairveil-proverd-http-api.md)
- Wallets bind scan caches to the chain ID and genesis hash. The CLI honors staged batch expiry and uses `--disclosure-privkey-stdin` for explicit disclosure secrets. Live payroll settlement checks transaction and payment evidence, preserves conflicting receipts for review, and resumes partial settlement. `clairveil-payrolld` requires an explicit `-mode live` or `-mode simulated` and separate ledgers for each. [CLI reference](docs/clairveil-cli-reference.md)

### Release scope

- Clairveil remains `PUBLICATION_READY_EXPERIMENTAL` with development-grade artifacts. Production trusted setup, external cryptographic audit and downstream deployment validation remain separate. The vulnerability policy retains one conditional exception, `GO-2026-5932`, for Cosmos SDK local ASCII key armor. [Security policy](SECURITY.md)

## v0.6.1 - 2026-09-27

### Changed

- Combined the uint128 transition from v0.6.0 with the v0.5.2/v0.5.3 maintenance changes and subsequent CLI fixes. Shielded note/disclosure amounts and each operation's conserved input/output totals are bounded by `2^128-1`. Wallet, payroll, audit, and cumulative deposit/withdraw totals retain arbitrary precision; current pool liability and bank balances retain the existing 256-bit bound.
- Native note fields use checked `Amount128` arithmetic. Note/disclosure amounts use 16-byte big-endian encoding under `privacy-fixed-v2`; local wallet files use version `3` and decimal-string amounts. CLI note JSON uses string amounts, and `list-notes` reports `spendable_by_asset`, with `total_spendable` only for one spendable asset.
- The circuit set is `privacy-note-v1-u128-audit-field-v1` with four `*-audit-field-u128-v1` circuit IDs. Compared with v0.5.x, artifacts and public-input schema hashes change for uint128. Compared with v0.6.0, the uint128 public-input schema is unchanged, while zero-deposit circuit constraints and regenerated setup artifacts change the artifact identity. The prover route `/v2/prover/audit-field`, envelope version `v1`, and PI23 order/count remain unchanged.
- Changed CLI `--auto-dummy` preparation to a same-denom zero-value V2 deposit. It does not consume a shielded input and retains rescanning, local/remote proving, and transaction fees.

### Added

- Retained trusted-host `Keeper.WithAuditAssetSimulation` for real asset validation and execution in disposable contexts, with temporary provenance and host-owned discard.
- Retained `FundingRootDeposits` in auditor note and withdrawal results to distinguish positive-value funding ancestry from full `RootDeposits` linkage, including zero notes and missing-record checks.

### Fixed

- Native V2 deposits and `Keeper.DepositWithFunderV2` accept zero amounts. Only the bank transfer is skipped; proof/audit payload, endpoint/reserve checks, gas, note/scan creation, and atomic rollback remain required. Withdrawals still require positive amounts. Zero-deposit Creator/funder metadata does not establish a funding origin.
- Replaced the CLI's fixed eight-second preparation delay with transaction-hash inclusion and execution-success checks before rescanning, bounded to two minutes and cancellable. Connected-node transaction indexing is required; failures and timeouts do not trigger automatic rebroadcast.
- Report payroll note preparation requirements when sufficient funds cannot form inputs within the operation limit, and skip overflowing input candidates. Aligned fixture validation, prover benchmark manifests, CLI initialization guidance, and paired documentation with the amount/artifact contracts; corrected obsolete audit-field comments.

### Removed

- Removed the obsolete selective JoinSplit artifact generator. Historical NoteV1 rotation validation requires both artifact directories explicitly; current V2 bundles use the full development setup in the operations guide.

### Handoff Notes

- Pin `github.com/DELIGHT-LABS/clairveil v0.6.1`, rebuild SDK consumers of former `uint64` fields for `Amount128`, and use decimal strings with JS `bigint`. Existing public `big.Int` inputs remain available.
- Generate a new full artifact bundle from this source for both uint128 and zero-deposit support, and bind its manifest identity at fresh genesis. Neither v0.5.x nor v0.6.0 artifacts are compatible. Discard earlier wallet/scan caches and prepared payload/proof jobs; old wallet/payload decoding and in-place migration are not supported.
- v0.6.1 supersedes v0.6.0; the v0.6.0 version will not be reused. The original v0.5.3 tag, commit, release, and assets remain unchanged. Historical entries below describe their original releases.

### Known Risk

- Clairveil remains `PUBLICATION_READY_EXPERIMENTAL`. Audit-field artifacts are development-grade; formal trusted setup, external ZK/security audit, signed production artifact distribution, key custody, and downstream production validation remain outside this release. The dependency exceptions in [SECURITY.md](SECURITY.md) still apply.

## v0.6.0 - 2026-09-26

### Changed

- Extended shielded note and disclosure amounts to unsigned 128-bit integers. Public deposits and withdrawals remain positive; each operation's input and output totals must fit `2^128-1` and conserve value.
- Added checked `Amount128` arithmetic for native note amounts while retaining arbitrary-precision wallet, payroll, audit, and cumulative reserve totals. Only current pool liability and bank balances retain the existing 256-bit bound.
- Changed note/disclosure amount encoding to 16-byte big-endian under `privacy-fixed-v2` and local wallet files to version `3` with decimal-string amounts. CLI note JSON also uses string amounts, and `list-notes` reports `spendable_by_asset`; `total_spendable` is present only for one spendable asset.
- Replaced the audit circuit identity with `privacy-note-v1-u128-audit-field-v1` and four `*-audit-field-u128-v1` circuit IDs. The prover route `/v2/prover/audit-field`, envelope version `v1`, and PI23 order/count are unchanged; artifacts and public-input schema hashes change.

### Fixed

- Report note preparation requirements when sufficient payroll funds cannot form an input combination within the operation limit, and skip overflowing input candidates.
- Aligned static fixture validation, prover benchmark manifest handling, CLI initialization guidance, and paired documentation with the current amount and artifact contracts.

### Handoff Notes

- Pin `github.com/DELIGHT-LABS/clairveil v0.6.0`, rebuild SDK consumers of former `uint64` amount fields for `Amount128`, and use decimal strings with JS `bigint`. Existing public `big.Int` inputs remain available.
- Start from fresh genesis with the new circuit identity and matching regenerated artifacts. Discard earlier wallet/scan caches and prepared payload/proof jobs; old wallet/payload decoding and in-place migration are not supported.

### Known Risk

- Clairveil remains `PUBLICATION_READY_EXPERIMENTAL`. Audit-field artifacts are development-grade; formal trusted setup, external ZK/security audit, signed production artifact distribution, key custody, and downstream production validation remain outside this release. The documented dependency exceptions in [SECURITY.md](SECURITY.md) still apply.

## v0.5.3 - 2026-09-27

### Fixed

- Restored zero-value native V2 deposits and `Keeper.DepositWithFunderV2`. Zero deposits skip only the bank transfer while retaining proof and audit-payload verification, endpoint and reserve checks, gas charging, note/scan creation, and atomic rollback. Withdrawals still require a positive amount.
- Added `FundingRootDeposits` to auditor note and withdrawal results to distinguish positive-value ancestry from full `RootDeposits` linkage. Zero-value notes retain their history and missing-record checks without being reported as funding origins.
- Corrected CLI dummy-note guidance while retaining the existing automatic self batch transfer workflow.

### Handoff Notes

- This maintenance release builds on v0.5.2 and does not include v0.6.0 changes. Downstreams should pin `github.com/DELIGHT-LABS/clairveil v0.5.3`; the transaction wire and persisted state schemas are unchanged, while audit reports gain the additive `FundingRootDeposits` field.
- **ZK artifacts:** removing the deposit audit circuit's non-zero constraint changes R1CS/PK/VK compatibility. Generate a new bundle from this source and bind its manifest identity at fresh genesis as described in the [operations guide](docs/clairveil-operations-guide.md). Old deposit artifacts cannot prove zero deposits; this release provides no in-place circuit migration. Development artifacts and the `PUBLICATION_READY_EXPERIMENTAL` release status remain unchanged.

## v0.5.2 - 2026-09-26

### Added

- Added `Keeper.WithAuditAssetSimulation` for trusted hosts to execute real asset validation and apply in disposable contexts without fabricating SDK flags or transaction bytes; documented temporary provenance and host-owned discard.

## v0.5.1 - 2026-09-22

### Fixed

- Renamed the audit-field auxiliary source file so the Go module archive is accepted by Windows-compatible module path validation, and aligned the security workflow with the Go `1.25.13` release toolchain.
- Added public `privacy.RunAuditGenesis` and `privacy.ComputeAuditGenesisAnchor` helpers for downstream V4 application initialization while keeping the internal context marker private.

### Handoff Notes

- Downstream V4 applications should use the public genesis helpers from an atomic `CacheContext` and pin `github.com/DELIGHT-LABS/clairveil v0.5.1`; no circuit, proof-key, or transaction wire migration is required.

## v0.5.0 - 2026-09-22

### Added

- Added a paired reference payroll/control-plane handoff that consolidates the current one-proof reservation, durable worker, reconciliation, policy, wallet, and downstream acceptance contract.

### Changed

- Added role-based documentation entry paths, expanded the JS SDK handoff with retry/failover and payroll/wallet contracts, and made static, live one-proof, legacy regression, and actual-capacity gates explicit in testing, operations, maintenance, and release-pack metadata.
- Replaced the replay/archive-oriented audit runtime with small public V4 genesis metadata, native Cosmos init/start/export/upgrade state, V2 asset and governance audit-management messages, and external auditor provenance derived from original successful transactions plus execution events.
- Consolidated live proving on `POST /v2/prover/audit-field`; retained NoteV1, V1 prover contracts, batch/payroll code, and fixtures are now explicitly historical compatibility evidence rather than live fallback routes.
- Limited `make release-check` to CI, vulnerability, static legacy batch conformance, and static/unit/synthetic readiness gates; live V2 and capacity evidence must come from a separately documented native harness.

### Removed

- Removed broken localnet/E2E wrappers, their dependent V1 localnet/latency benchmark entrypoints, and the legacy live payroll script. Static fixtures, simulations, benchmark consumers, and historical report families remain available without being advertised as current V2 execution.

### Fixed

- Corrected native bootstrap, audit configuration/artifact wiring, and user-facing documentation for automatic nonce/initial-height/key/circuit discovery.
- Removed the obsolete live smoke entrypoints, made `RUN_LOCALNET` fail closed on the retained static/simulation gates, and separated `release-check` from live V2 evidence; the static batch fixture gate remains available.

### Security

- Added proof-bound audit-field verification and atomic application for deposit, transfer, batch transfer, and withdraw, while governance cannot execute privacy asset transactions and may still execute audit-key and emergency-management operations.
- Added the trusted `Keeper.DepositWithFunderV2` surface. It keeps `MsgDeposit.Creator` as the proof-bound provenance principal while debiting a validated downstream funder and emitting the bounded canonical message needed for delegated audit collection.
- Raised the release toolchain to Go `1.25.13` and refreshed grpc, x/text, webtransport, and DTLS dependencies to their current fixed versions; the vulnerability gate now leaves only the explicitly tracked downstream risks.

### Known Risk

- Clairveil remains `PUBLICATION_READY_EXPERIMENTAL`, not `PRODUCTION_RELEASE_READY`. Formal trusted setup, external ZK/security audit, signed production artifact distribution, chain-specific migration, production wallet storage, audit-key custody, and downstream product validation remain outside this release.
- The current audit-field artifact bundle is development-grade. EVM downstreams must provide wrapper decoding, receipt-success verification, caller/value/escrow binding, and an outer rollback boundary; the stock `clairveil-auditor` does not provide those EVM connections.

### Handoff Notes

- This release uses the V4 audit configuration and current audit-field circuit identity. Downstream chains upgrading from an older incompatible genesis must use a fresh genesis/reset, discard old note, scan, prepared-proof, and artifact caches, and rescan; no in-place legacy migration is provided.
- Downstreams using delegated deposits should call `DepositWithFunderV2` only from a trusted adapter and pin `github.com/DELIGHT-LABS/clairveil v0.5.0`. The native `MsgDeposit` protobuf, CLI, and normal `MsgServer.Deposit` path remain available.
- `make release-check` provides static, unit, synthetic, and legacy conformance evidence; live V2 and capacity evidence remain separately documented claims.

## v0.4.0 - 2026-08-02

### Added

- Added the language-neutral, versioned `POST /v1/prover/deposit` API, its canonical general/deposit HTTP documentation, dedicated JSON Schema, and Go conformance fixtures.

### Changed

- Validated `Content-Type` consistently when supplied on all proof routes while retaining omission compatibility for existing `v1` clients, and corrected post-validation `proof_failed` responses from HTTP `400` to `500`. Downstream clients that classified those failures as request errors must update that classification.
- The deposit API and common HTTP-policy correction do not change circuit artifacts, chain transaction wire contracts, success request/response versions, or `ErrorResponseVersion=v1`.
- Aligned the architecture, remote-prover, JS SDK handoff, client checklist, and security-review inventories with all four proof routes and their route-specific response bindings.

### Fixed

- Removed the undeclared Python `jsonschema` dependency that blocked `make ci` and `make release-check` in clean supported environments; the repository now validates the language-neutral Draft 2020-12 prover schema and positive/negative conformance cases with the required Go toolchain.
- Derived health/readiness route and circuit inventory from the configured `ProverSet`, so compatibility constructors no longer advertise unavailable deposit or batch capabilities.
- Rejected repeated, comma-separated, empty, or otherwise ambiguous `Content-Encoding` fields before reading proof request bodies, and aligned the documented `make examples` command inventory with the Makefile.

### Security

- Updated `google.golang.org/grpc` to `v1.82.1` and `go.opentelemetry.io/otel` core modules to `v1.44.0`, closing reachable `GO-2026-6061` and `GO-2026-5158` findings in the repository `govulncheck` gate.
- Hardened the JSON `govulncheck` policy wrapper to reject every nonzero scanner status, so scan or usage failures cannot be accepted merely because a policy-approved finding is present in partial output.
- Updated the example DApp's direct `esbuild` development dependency to `v0.28.1` and regenerated its committed browser bundle, closing `GHSA-g7r4-m6w7-qqqr` for the Windows development-server path and restoring a zero-finding `npm audit` result.

### Known Risk

- Clairveil remains `PUBLICATION_READY_EXPERIMENTAL`, not `PRODUCTION_RELEASE_READY`. Formal trusted setup, external ZK/security audit, signed production artifact distribution, chain-specific migration, production wallet storage, audit-key custody, and downstream product validation remain outside this release.
- Deposit proof requests contain sensitive witness data. Remote deployments must preserve TLS/auth, bounded admission and body limits, timeout, redacted logging, `no-store`, and process-isolation guidance from the production profile.

### Handoff Notes

- Downstream clients adopting `POST /v1/prover/deposit` must validate the response version, commitment, and proof before assembling `MsgDeposit`, while retaining the encrypted note and transaction metadata outside the prover request.
- All proof-route clients must treat supplied `Content-Type` values other than `application/json` as unsupported and classify post-validation `proof_failed` as an HTTP `500` server/proving failure. Omitted `Content-Type` remains compatible for existing `v1` clients.
- No fresh genesis, circuit artifact rotation, state migration, protobuf regeneration, or success-envelope migration is required from `v0.3.1`.

## v0.3.1 - 2026-07-21

### Fixed

- Added the missing paired dated changelog headings for the already-published `v0.3.0` tag and completed the release documentation, supported-version references, and immutable release packaging metadata. There is no Go, protobuf, runtime, state, circuit, or wire-contract change from `v0.3.0`.

### Handoff Notes

- Downstream codebases already pinned to `v0.3.0` may continue using it unchanged. `v0.3.1` is the documentation and release-preparation publication and is the identity used for the verified handoff pack and GitHub release; `v0.3.0` remains unmoved and unreused.

## v0.3.0 - 2026-07-21

### Added

- Added the trusted in-process `Keeper.DepositWithFunder` integration surface, which preserves `msg.Creator` attribution while debiting an explicit validated funder through the canonical deposit transition.

### Changed

- Kept the public `MsgDeposit` protobuf, gRPC, CLI, client wire format, actor-as-funder behavior, and existing gas path unchanged; deposit mutations now use a nested cache so downstream callers can combine core-local rollback with an outer SDK/EVM rollback boundary. The trusted entry alone performs the additional module-balance reads required to verify its explicit-funder bank transfer.

### Security

- Documented that downstream adapters must derive the actor from the authenticated caller, use only a fixed escrow funder distinct from the `privacy` module account, bind the deposit amount exactly to EVM `msg.value` and the runtime native denom, and roll back later policy failures atomically. The trusted Keeper API rejects the `privacy` module account as a funder and verifies the exact module-balance increase after the bank send so self-transfers or redirected sends cannot mint an unbacked shielded deposit.

## v0.2.0 - 2026-07-13

### Added

- Added the transfer authorization contract with prepared payload/disclosure plaintext `v5`, proof/prover contract `v2`, chain ID, absolute expiry, final owner intent, canonical decoding, and disclosure blindings.
- Added the `privacy-note-v1`/state-version-2 foundation: domain-separated NoteV1 primitives, `privacy-fixed-v1`, `AssetRegistryV1`, typed scan/path snapshots, bounded prover admission, and consensus-pinned circuit identity.
- Added the production `BatchJoinSplit16x32` chain core and `MsgBatchTransfer`, followed by reference surfaces for batch integration: the Go SDK, `POST /v1/proofs/batch-transfer`, scanner, one-proof payroll, CLI, and localnet tutorial.
- Extended the v0.1.0 reference payroll foundation with durable file/SQLite/PostgreSQL stores, live daemon and reconciliation flows, rehearsal evidence, capacity tooling, and public-claim eligibility gates.
- Added paired getting-started, architecture, documentation-index, and plan-status documents; restored three missing English payroll/bulk handoff documents.
- Added `make docs-check` and a single required-file manifest for release-pack documentation/link/language/tag/file validation.

### Changed

- Active compatibility is now `privacy-note-v1`, privacy state version 2, and `privacy-fixed-v1`. Existing three-circuit development chains require fresh genesis/reset; old artifacts, proof jobs, prepared payloads, and note/reservation/scan caches must be discarded and rescanned.
- Release-pack membership is now defined by `scripts/release-pack-paths.txt` and `scripts/release-pack-required-files.txt`; superseded bulk phase-1 plans and duplicate working notes are excluded from the handoff pack.
- Release packaging now distinguishes non-publishable full-commit CI snapshots from publishable annotated exact-SemVer tags, binds release tags to the manifest commit and paired dated changelog headings, verifies the already-generated default archive without replacing it, and separates tracked release metadata from post-tag external release notes.
- Documentation now distinguishes the legacy multi-message `transfer-batch` command from the one-proof `transfer-batch-16x32` flow and lists the complete current query/prover surface.

### Fixed

- Fixed duplicate input/nullifier inflation, global nullifier/commitment collision handling, disclosure-blinding separation, structured batch-signing secret reuse, non-canonical BN254 aliases, and atomic rollback regressions.
- Fixed prover cancellation/failover and payroll localnet cleanup boundaries, and aligned CLI/environment examples with the implemented flags and exported checksum behavior.
- Hardened documentation and handoff validation against mismatched release identities, incomplete archive/checksum pairs, fenced or commented changelog impostors, CommonMark link edge cases, missing fragments, and an omitted path manifest; aligned smoke port overrides and rehearsal decisions with their documented contracts.

### Security

- Completed the security, protocol, chain-core, client-integration, and independent publication validations with no unresolved Critical, High, or security-relevant Medium finding; disposition is `PUBLICATION_READY_EXPERIMENTAL`, not production approval.
- Consensus verifier identity, role-aware artifact loading, bounded proof verification/admission, secret-free validation errors, and explicit opt-in for privacy-expanding multi-prover failover are enforced and documented.

### Known Risk

- Formal trusted setup, external ZK/security audit, signed production artifact distribution, chain-specific migration, production wallet storage, audit-key custody, and downstream product validation remain outside this release state.
- The documented `govulncheck` exceptions must be reassessed by each downstream production project; see `SECURITY.md`.

### Handoff Notes

- Read documentation from the exact integrated tag/commit and verify `RELEASE-MANIFEST.txt`; do not combine `HEAD` documentation with older code or artifacts.
- External JS/TS and web products must port the frozen Go reference contracts and pass their own storage, prover, scan, disclosure, and batch end-to-end gates.

## v0.1.0 - 2026-07-06

### Added

- Added a dependency-free Node audit-disclosure-key example.
- Added client product, UX, risk-decision, and API integration handoff documents.
- Added bounded shielded amounts, deposit binding proofs, reserve accounting queries, and updated ZK artifact contracts.
- Added cursor-based `scan_events`, batch nullifier queries, transfer view tags, and their schema/fixture contracts.
- Added scan optimization, sender self-view disclosure, and the relayed-withdraw handoff contract for downstream wallets and relayers.
- Added benchmark reporting plus prover/localnet/user-latency/bulk load runners and public-capacity planning evidence.
- Added note-reservation and reference payroll planner SDKs, proof and multi-message broadcast workers, a bounded prover pool, localnet transfer-batch harnesses, bulk benchmarks, and the bulk-readiness gate.

### Changed

- Removed legacy output-note fields from `MsgWithdraw`; clients must regenerate proto bindings without dummy output-note values.
- Documented scan cursor persistence, empty-page advancement, safe view-tag mismatch fallback, and regenerated proto/schema/fixture requirements.

### Fixed

- Hardened canonical prover amount and artifact checksum validation, transfer output bounds, reservation ownership/rollback, persisted reconciliation errors, and bulk-readiness failure handling.

## v0.0.0 - 2026-05-19

### Added

- Published the initial standalone Clairveil privacy core, reference daemon, prover service, fixtures, schemas, CI, and release handoff documentation.
- Added Apache-2.0 license/notice hygiene, release versioning, release notes, handoff-pack verification, restore/security guidance, and Korean public documentation.
- Added `make install` and `make init` for the default local reference chain and clarified the manual walkthrough versus initialization shortcut.
