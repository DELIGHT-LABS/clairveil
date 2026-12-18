//go:build clairveil_wallet && !purego && (android || ios) && arm64

package secretprofile

import "os"

// CheckWallet opts in to the mobile wallet role, never to an auditor role.
func CheckWallet() error {
	return validateMobile(Current(), os.Getenv("GODEBUG"))
}
