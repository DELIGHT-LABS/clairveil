//go:build !unix

package main

import (
	"os"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
)

// The native secret profile only supports Linux and macOS.
func openAuditKeyring(_ string) (*os.File, int, error) {
	return nil, 0, privacycrypto.ErrUnsupportedSecretProfile
}
