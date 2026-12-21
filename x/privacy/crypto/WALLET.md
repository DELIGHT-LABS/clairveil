# Runtime requirements for handling secrets on the v0.6.1 testnet

[Korean version](WALLET-kr.md)

Call `CheckWalletProfile()` first to check whether the device supports transaction
preparation. Stop preparing the transaction on `ErrUnsupportedSecretProfile`.
Even with a remote prover, the wallet still performs operations on secrets.
A prover that receives an existing witness and a public verifier can run independently.

| Build | Requirements for transaction preparation |
|---|---|
| Default | Existing Darwin and Linux policy for amd64 and arm64 |
| `-tags=clairveil_wallet` on Android or iOS arm64 | Allowed only when AES, PMULL, and DIT are all detected |
| `-tags=clairveil_wallet` on js/wasm | Requires a cross-origin-isolated dedicated Worker in a secure context and WebCrypto |
| `purego` or a required CPU feature disabled | Rejected |

Explicitly opt in to the wallet tag for testnet use. The existing native checks
still apply to auditor key import and generation, audit decryption, and proof
of possession of an audit key. Chain binaries do not require the tag. When the
app and bindings share a process, the tag applies to the entire Go build.

In browsers, configure headers such as `COOP: same-origin` and `COEP: require-corp`
so that `crossOriginIsolated` is true. The Worker must run only wallet-controlled
code and process only trusted inputs. To allow asynchronous WebCrypto calls,
the JS event handler must start a Go goroutine and return immediately. Import
each key as a non-extractable WebCrypto key restricted to a single AES-GCM usage.
Keys derived from seeds and keys derived from ECIES shared points retain the same
ciphertext format. If WebCrypto is unavailable, do not fall back to software AES in Go.

Operations on BN254 secrets use the existing fixed-width implementation. The
browser JIT cannot guarantee timing behavior equivalent to native DIT. Isolation
checks cannot detect malicious wallet code or an already compromised JS environment.
Verify with synthetic transactions. Before introducing real keys, separately assess
side channels and residual memory in the target runtime. Never export original seeds
or secret inputs to logs or storage.
