# Local Prover Go API

[Korean version](README-kr.md)

This API supports only the 3 Clairveil v0.6.1 circuits for the Maroo v0.11.1
testnet. Follow the [bundle build instructions](../../../../../scripts/wallet-bundles/README.md)
to install `common` and one selected circuit in the same directory.

```go
import "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"

func prove(dir string, fullWitness, approvedPI []byte) ([]byte, error) {
    defer clear(fullWitness)
    p, err := localprover.Load(dir, localprover.Deposit)
    if err != nil {
        return nil, err
    }
    defer p.Close()
    return p.Prove(fullWitness, approvedPI)
}
```

- The circuit ID must be `Deposit`, `Transfer`, or `Withdraw`. `Load` accepts only
  raw files. Explicitly use `LoadCompressed` for the original point-compressed
  files. A load failure does not trigger an automatic switch.
- `LoadFromFS` and `LoadCompressedFromFS` accept an `fs.FS`. It must report exact
  file lengths and support seeking or reopening files. The loader checks each
  file in full, then checks it again block by block on the second read.
- `fullWitness` is the serialized full witness from gnark v0.14. `approvedPI`
  consists of 23 big-endian fields of 32 bytes each, computed independently from
  the approved transaction. It excludes the public witness header. The wallet
  must keep the input buffers unchanged during the call and clear them as soon
  as the call returns.
- Calls to `Prove` on the same instance run serially and return a verified
  164-byte proof. `Close` releases references to large keys and circuits after
  any proof in progress finishes. Go's garbage collector may reclaim the memory later.
- To check an externally generated proof, load only the common component with `LoadVerifier`
  or `LoadVerifierFromFS` and call `Verify(proof, approvedPI)`. First check the
  network, active key, expiration, and `ManifestHash()` against trusted chain
  query results. Do not sign if verification fails.
- gnark v0.14 can print secret values when a constraint fails. This package
  disables the process-wide gnark logger at initialization. Run it in a dedicated
  environment and do not reconfigure the logger. Never write real witnesses to
  logs, crash reports, or disk.

## Verification

Run `make wallet-verify` from the repository root. This requires Python 3.12 or
later and the `v0.6.1` commit in the local Git history. It generates proofs from
the per-circuit components of both bundles and cross-checks them with the original
verifier in a temporary directory. The public synthetic fixtures in `testdata/*.json`
contain base64-encoded `fullWitness`, `expectedPI`, `proof` generated on Android,
and `verificationKey`. The test passes when the proof verifies. The proof bytes
need not match.
