# Clairveil getting started

> Korean version: [clairveil-getting-started-kr.md](clairveil-getting-started-kr.md)

Clairveil uses fixed, reviewed privacy verifier artifacts. This repository does
not create trusted-setup material, replay bundles, or audit private keys during
node initialization.

## Prerequisites

Install Go `1.26.11`, Git, Make, Bash, and the reviewed directory containing
the four required verifier artifacts. The artifact directory is supplied to a
running node; it is never copied into genesis.

Prepare a reviewed small V4 configuration file. Its JSON fields are
`chain_id`, base64 `network_nonce32`, `initial_height`, `initial_audit_key`,
and `circuit_set_identity`. `initial_audit_key` contains the public key and
proof of possession only (`epoch`, base64 `key_id`, `suite`, base64
`public_key`, base64 `pop`). The circuit identity must exactly match the local
artifact manifest.

## Initialize and start

This example starts a **single-validator development chain in an empty home**. Python 3 is also required. First replace the two paths with real absolute paths and run from the repository root. The config must be a fresh-chain public V4 config with a valid PoP for its chain ID and initial height and an identity matching the artifacts; do not edit and reuse an existing chain's config. The `test` keyring is for local development only. The bond denom is `uclair`; at least `1000000uclair` must be delegated for nonzero consensus power.

```bash
# Run from the repository root after make build. Set these two reviewed paths.
export AUDIT_CONFIG=/absolute/path/to/fresh-audit-config.json
export AUDIT_ARTIFACTS=/absolute/path/to/reviewed-artifacts
export CLAIRVEIL_HOME="$(mktemp -d)"
printf 'Development home: %s\n' "$CLAIRVEIL_HOME"
export CHAIN_ID=$(python3 -c 'import json,os; print(json.load(open(os.environ["AUDIT_CONFIG"]))["chain_id"])')
export INITIAL_HEIGHT=$(python3 -c 'import json,os; print(json.load(open(os.environ["AUDIT_CONFIG"]))["initial_height"])')
./clairveild init node-1 --home "$CLAIRVEIL_HOME" --chain-id "$CHAIN_ID" \
  --initial-height "$INITIAL_HEIGHT" --audit-config "$AUDIT_CONFIG"
./clairveild keys add validator --home "$CLAIRVEIL_HOME" --keyring-backend test
./clairveild add-genesis-account validator 10000000uclair --home "$CLAIRVEIL_HOME" --keyring-backend test
./clairveild gentx validator 1000000uclair --home "$CLAIRVEIL_HOME" \
  --keyring-backend test --chain-id "$CHAIN_ID"
./clairveild collect-gentxs --home "$CLAIRVEIL_HOME"
./clairveild start --home "$CLAIRVEIL_HOME" --audit-config "$AUDIT_CONFIG" \
  --audit-artifacts "$AUDIT_ARTIFACTS" --p2p.laddr=tcp://127.0.0.1:26656
```

Once the RPC is ready, leave the node running and sample its height five seconds apart from another terminal at the repository root. Confirm two increasing heights, both at or above the configured initial height. Repeat the observations if the first block takes longer.

```bash
for sample in 1 2 3 4; do
  ./clairveild status --node tcp://127.0.0.1:26657 | python3 -c 'import json,sys; print(json.load(sys.stdin)["sync_info"]["latest_block_height"])'
  sleep 5
done
```

**Joining an existing chain:** Do not use this gentx procedure. Obtain the trusted genesis, matching audit config and artifacts, and peer configuration from that network's operators, then follow its join and validator onboarding procedure.

`init` checks that the chain ID and initial height agree with the configuration
and writes a fresh V4 privacy genesis with the initial audit key, network
nonce, circuit identity, and canonical asset registry. `start` checks the same
configuration against the local verifier artifacts. It has no runtime archive,
source bundle, or offline secret input.

Use the same two flags with `clairveild export`; exports include ordinary
privacy state together with the small V4 metadata and can be imported again by
the normal Cosmos initialization path. Zero-height and partial-module exports
are intentionally unsupported.

## Audit provenance

Run `clairveil-auditor` with a closed block range, the normal Cosmos chain ID,
an owner-only retained audit-key JSON file, and the reviewed verifier artifact
directory. The tool queries the small public configuration and key history,
resumes its atomic original-tx/result cache, verifies and decrypts the collected
messages, and reports collection completeness separately from lineage
completeness. See the [CLI reference](clairveil-cli-reference.md#collect-and-verify-audit-provenance).

For `clairveil-proverd`, the default `127.0.0.1:8080` bind permits an empty bearer token. Other binds require `CLAIRVEIL_PRIVACY_PROVER_BEARER_TOKEN` unless they are also literal loopback IPs; whitespace-only tokens are rejected. With a token configured, health/readiness/metrics probes also need `Authorization: Bearer <token>`. Docker Compose requires the token and supplies it to its healthcheck. See [prover operations](clairveil-operations-guide.md#6-prover-operations).

Local V2 batch payload files are limited to 8 MiB, V2 batch/withdraw proof artifacts to 1 MiB, and audit collector caches to 256 MiB. Inputs must be regular files and retain their size while read. Optional `CLAIRVEIL_PRIVACY_LATENCY_TRACE_FILE` must name a file in an existing current-user-owned `0700` directory; the trace must be a current-user-owned regular file, is appended with `0600` permissions, and rejects a symlink file or immediate parent directory. Invalid paths fail before the command starts. A later trace failure is returned unless a successful broadcast response has confirmed submission, including a preparatory self-transfer or dummy deposit inside `prepare-withdraw`. After such submission, existing results (including prepared payload output) and txhash are preserved and the trace failure is reported on stderr. Generate-only, simulation, auxiliary signing, or user cancellation alone do not confirm submission.

## Verification

```bash
go test ./app ./cmd/clairveild/cmd ./x/privacy/keeper ./x/privacy/client/cli
make build
```

Do not use this development-oriented workflow as a production trusted setup.
Protect operator keys and inspect any generated development home before
deleting it.

## 8. Legacy BatchJoinSplit16x32 reference

The retained V1 contract text and fixtures are compatibility and regression
references. The former
`/v1/proofs/batch-transfer` route is not served by the current prover and is not
a fallback endpoint. Current V2 uses `clairveil.privacy.v2.MsgBatchTransfer`
and `POST /v2/prover/audit-field`. Do not use legacy fixture output as V2 audit
provenance or capacity evidence. The historical circuit relation is documented
in the [BatchJoinSplit16x32 reference](clairveil-batch-joinsplit-16x32.md).
