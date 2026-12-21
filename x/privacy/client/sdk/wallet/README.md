# Go API for v0.6.1 wallets

[Korean version](README-kr.md)

This API targets the Maroo v0.11.1 testnet and the pinned Clairveil v0.6.1 circuits.
For browsers and mobile devices, first check the [runtime requirements](../../../crypto/WALLET.md).
This package includes `localprover`, so run it in a dedicated process or Worker.
The gnark logger is disabled for the entire process.

## Integrating the API into a wallet

1. Query `AuditConfiguration` from a trusted chain. Pin the queries for `AuditKeySchedule`
   and the active epoch's `AuditKey` to the `state_height` in the first response.
   Copy the heights and byte fields from all 3 responses unchanged into `ChainState`
   and call `ActiveSnapshot(chainID, state)`. The circuit identifier, halt status,
   proof of key possession, and activation time must all check out. The wallet must
   authenticate the source of the query results. An attacker can also prove possession
   of an audit key they generated.
2. Prepare the amount and recipient approved by the user. Use `amount.Parse` to read
   the amount as an integer string in the smallest unit. Set `AccountPrefix` from
   trusted network settings. Use `maroo` for Maroo and `clairs` for shielded addresses.
3. Pass the notes scanned by the wallet and their authentication paths. The `Index`
   of a `SpendInput` starts at 0. `Siblings` contains 32 entries starting at the
   leaf, each 32 bytes in big-endian order. The wallet checks the latest approved
   root, unspent status, asset registration, and duplicate reservations. The SDK
   checks the path, owner, asset, and amount.
4. Register `defer p.Clear()` immediately after preparation. Load the selected circuit
   and call `ProveLocal`. The SDK calls `SnapshotSource` again before and after proof generation.
   The prepared object is consumed even if the operation fails or is canceled.
5. Immediately before submission, check `msg.ValidFor(current, time.Now())` with a
   fresh snapshot. Put `msg.TypeURL()` and `msg.Value()` unchanged into the Cosmos Tx
   Any. The wallet sets the fee and account sequence, signs the outer transaction,
   and broadcasts it.

| Operation | Preparation API | Scope |
|---|---|---|
| Deposit | `PrepareDeposit(tx, rootSeed, memo)` | Deposit to yourself using the same 32-byte privacy root seed as the existing wallet |
| Simple transfer | `PrepareTransfer(tx, inputs, shieldedRecipient, memo, owner)` | 2 real inputs, 1 recipient, and 1 change output to yourself. All-private, with the separate self-view payload omitted |
| Withdrawal | `PrepareWithdraw(tx, input, accountRecipient, owner)` | Withdraw one note in full. For a partial withdrawal, the wallet first splits the note to match the amount |

Even a note with an amount of 0 must be a real note registered in the tree. For software keys,
use `OwnerFromSeed(rootSeed)`. For a separate signer, pass
`Owner{ShieldedAddress: ownAddress, Sign: signer}`. Derive your own address
independently from the wallet's trusted keys. Using an address supplied by the
provider of an input note or path could encrypt change to a third party's viewing
key. For every input, the SDK checks both your spending key and your viewing key,
then encrypts change to your own address. `OwnerSigner` is a local signing callback
for the final intent. Never send the seed to the prover. The wallet clears the seed
buffer after use and must not retain the callback.

## Local deposit example

```go
func deposit(ctx context.Context, tx wallet.Transaction, rootSeed []byte,
    dir string, refresh wallet.SnapshotSource) (*wallet.Message, error) {
    p, err := wallet.PrepareDeposit(tx, rootSeed, "")
    if err != nil { return nil, err }
    defer p.Clear()
    prover, err := localprover.Load(dir, p.CircuitID())
    if err != nil { return nil, err }
    defer prover.Close()
    return p.ProveLocal(ctx, prover, refresh)
}
```

Use `LoadCompressed` for the original point-compressed files. For a browser's virtual
file system, use `LoadFromFS` or `LoadCompressedFromFS`. The loader must match the
[bundle format](../localprover/README.md). The wallet must distinguish proof generation
failure, insufficient memory, and cancellation. Never send data externally as an
automatic fallback. If the `context` is canceled, the result is discarded when the
computation finishes. To stop gnark immediately, the wallet must terminate the
Worker or dedicated process. Clearing every copy in Go and JS memory is not guaranteed.

Run `make wallet-verify` from the repository root for local verification. Using synthetic
inputs, it checks two deposits, a two-leaf transfer, and withdrawal of the change.
It also cross-checks message re-encoding with the existing chain version, PI23,
Groth16 verification, and audit decryption. It applies all four transactions in
sequence using the original keeper and test bank state, checks balances, and verifies
that reuse is rejected.

## Replacing the prover in the wallet

The default path uses `ProveLocal` as shown above. To supply a custom `prover.Executor`,
implement `ProveAuditField(context.Context, prover.Request) (*prover.Response, error)`.
For each transaction the wallet chooses its own local engine or an external service
approved by the user. The Go SDK stores neither the server address nor approval state.

```go
// The wallet supplies executor and refresh. Sending data externally requires consent for this transaction.
defer p.Clear()
vk, err := localprover.LoadVerifier(commonDir, p.CircuitID())
if err != nil { return nil, err }
return p.ProveWithOnce(ctx, executor, vk, refresh)
```

- Call an external prover only after the user selects “Use the Foundation for this
  transaction only” for the current transaction. The full witness includes input note
  amounts, randomness and paths, audit encryption randomness, receiving keys, and
  transaction relationships. It excludes the seed and spending secret key. The
  external service can see the witness. SDK response verification alone cannot
  prevent the server from retaining or copying it.
- Prepare the transaction again before retrying a failed local proof. Without explicit
  approval, do not automatically resend data, follow redirects, or send data to logs,
  analytics, or crash reports. The wallet manages network and authentication settings
  and decides whether to trust the server. External proof generation cannot resolve
  `ErrUnsupportedSecretProfile` during preparation.
- `Request` uses borrowed memory. Finish reading it before the callback returns.
  The existing development endpoint `POST /v2/prover/audit-field` takes a V1 request
  serialized with `json.Marshal(request)`. Clear the JSON copy after use as well.
  Limit the response to 1 MiB and read it with `prover.DecodeResponseJSON`.
  A custom implementation can construct the response with `request.Reply(proof)`.
- The SDK compares the circuit, manifest, and PI23 in the response with the values
  originally prepared and verifies the proof using the local VK. Neither `Reply`
  nor `BoundProof` verifies the proof on its own.
- Go programs already using the Cosmos SDK can pass `*localprover.Prover` or an
  approved `HTTPProverClient` to `provertransport.ProvePreparedAuditFieldWith`.
