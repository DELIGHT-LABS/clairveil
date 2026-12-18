//go:build !clairveil_wallet || purego || (!((android || ios) && arm64) && !(js && wasm))

package secretprofile

// CheckWallet preserves the native policy in normal builds. In particular,
// compiling an ordinary node or a purego binary cannot opt into new targets.
func CheckWallet() error { return Check() }
