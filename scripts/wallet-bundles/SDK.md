# Clairveil Go module for wallets

[Korean version](SDK.ko.md)

This is a local build for Clairveil v0.6.1 on the Maroo v0.11.1 testnet.
`BUILD.json` records the exact source commit and the original manifest hash.
The existing `v0.6.1` tag lacks this wallet API. This ZIP includes only the Go
packages needed by the wallet.

## Getting started

Use Go 1.26.12 or later and extract one of the following files into a new directory.

| File | When to use it |
|---|---|
| `wallet-go.zip` | Connect an existing wallet binding module to the source using a local path. Requires a Go dependency cache. |
| `wallet-go-offline.zip` | Includes `vendor/`. Use it to run offline tests and build bindings directly in this module. |

If `wallet-go/` is a sibling of the wallet's Go module directory, add the following
lines to the wallet's `go.mod`.

```go
require github.com/DELIGHT-LABS/clairveil v0.0.0
replace github.com/DELIGHT-LABS/clairveil => ../wallet-go
```

This setting applies to the entire module. If the module already imports the full
Clairveil node, point it to the full source tree with the same changes. Go does
not inherit a dependency's `vendor/` directory. For a standalone offline build,
use the extracted `wallet-go/` directory as the main module.

The [usage example](consumer.go.txt) is Go code built in a separate wallet module.
The wallet handles seed storage, user approval, trusted chain queries, scanning and
input selection, bindings, device resource management, and signing and submitting the
outer transaction. The SDK handles audit encryption, owner signature integration,
witness preparation, proof generation and verification, and V2 message construction.
Never record seeds or real witnesses.

## Choosing a bundle

Extract `mobile-raw.zip` or `mobile-compressed.zip` to obtain `index.json` and four
component ZIPs. Verify the release hash and extract `common.zip` and the required
circuit ZIPs of the same format into a single new directory. With `raw`, the PK
points are already decompressed. The `compressed` format saves storage space.
Both use the existing VKs. Use `Load` for raw and `LoadCompressed` for compressed.
Call `Close` after use.

- [Transaction preparation, submission, and one-time use of an external prover](../../x/privacy/client/sdk/wallet/README.md)
- [Local proof generation and verification with a VK](../../x/privacy/client/sdk/localprover/README.md)
- [Mobile hardware and browser Worker requirements](../../x/privacy/crypto/WALLET.md)

Proof generation runs locally by default. Consenting to an external prover sends
the full witness for that transaction to the prover. The wallet calls `ProveWithOnce`
only when the user selects “Use the Foundation for this transaction only.”
External proof generation cannot replace transaction preparation on an unsupported device.

## Offline verification

Run these commands from `wallet-go/` in the extracted offline ZIP. Set the environment
variable below to the path containing the extracted raw files. The tests fail if you
point it to an empty directory or the top-level ZIP.

```sh
export GOWORK=off GOPROXY=off
export CLAIRVEIL_WALLET_TEST_RAW=/absolute/path/to/raw-files
go test -mod=vendor -count=1 ./...
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -mod=vendor -tags=clairveil_wallet ./...
GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go build -mod=vendor -tags=clairveil_wallet ./...
GOOS=js GOARCH=wasm go build -mod=vendor -tags=clairveil_wallet ./...
```

These commands check the library. Each wallet's bindings provide the app's AAR,
XCFramework, WASM entry point, and Worker. Verification uses only synthetic public
vectors. The `make` commands in the linked guides are for release verification in
the full Core repository.
