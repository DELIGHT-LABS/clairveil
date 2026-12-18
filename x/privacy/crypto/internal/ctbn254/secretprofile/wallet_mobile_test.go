//go:build (android || ios) && arm64 && clairveil_wallet && !purego

package secretprofile

import (
	"os"
	"testing"
)

func TestMobileWalletOnly(t *testing.T) {
	if Check() == nil {
		t.Fatal("native auditor role must stay unavailable on mobile")
	}
	p := Current()
	t.Logf("mobile hardware profile: %+v", p)
	if CheckWallet() != validateMobile(p, os.Getenv("GODEBUG")) {
		t.Fatal("mobile wallet policy mismatch")
	}
	t.Setenv("GODEBUG", "cpu.dit=off")
	if CheckWallet() == nil {
		t.Fatal("disabled DIT accepted")
	}
}
