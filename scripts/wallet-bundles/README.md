# Wallet bundles for the Maroo v0.11.1 testnet

[Korean version](README-kr.md)

Build files for deposits, single 2×2 transfers, and withdrawals using the existing
Clairveil v0.6.1 setup. Run the commands from the repository root with Python 3.11
or later and Go. The build does not upload any files.

```sh
make wallet-bundles WALLET_ARTIFACTS=/path/to/original WALLET_OUT=dist/wallet-test
(cd dist/wallet-test && shasum -a 256 -c SHA256SUMS)
```

Use the directory containing the original `privacy_zk_manifest.json` and circuit files
as the input. Specify a new output path. The build produces output only if the original
files, converted files, and files inside the ZIPs match the [pinned file metadata](../../x/privacy/client/sdk/localprover/release.json).
It never overwrites existing output. `rawkey` converts the proving keys (PKs) to
gnark's uncompressed format at build time only.

| Path | Contents |
|---|---|
| `mobile-compressed.zip`, `compressed/` | Original point-compressed PKs and component ZIPs using DEFLATE |
| `mobile-raw.zip`, `raw/` | PKs with point compression removed and component ZIPs using STORE |
| `index.json` for each format | Original manifest identifier and the circuits, files, sizes, and SHA-256 hashes for each component |
| `common.zip` | Original manifest and 4 verifying keys (VKs), preserving the identity of the full circuit set |
| `deposit.zip`, `transfer.zip`, `withdraw.zip` | R1CS and PK for each circuit |

For each release, pin the SHA-256 hash of the top-level ZIP or the index in the app.
Verify and extract only `common.zip` and the required circuit components into a new
directory, all in the same format. Never overwrite an existing path during installation
or mix the two formats. The manifest is the original development testnet manifest.
Do not use its absolute paths as installation paths. The bundles omit the PK and R1CS
for batch proofs.

## Go source for wallet teams

Run `make wallet-sdk` in the full Core repository to extract the portable packages from
the current local commit and build them for five targets in a separate consumer module.
This requires Python 3.12 or later, Go 1.26.12 or later, and a local Go dependency cache.
Set `WALLET_SDK_OUT` to a new output path. `wallet-go.zip` contains the minimal source
and `wallet-go-offline.zip` includes vendored dependencies. Each ZIP contains usage
instructions in `README.md` and the example built during packaging in `example.go.txt`.
