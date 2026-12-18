//go:build clairveil_wallet && !purego && js && wasm

package secretprofile

import (
	"os"
	"syscall/js"
)

// WebCrypto is only used by the explicit testnet wallet build in a dedicated,
// secure, cross-origin isolated worker. This is not native DIT attestation.
func CheckWallet() (err error) {
	defer func() {
		if recover() != nil {
			err = ErrUnsupported
		}
	}()
	if err := checkDebug(os.Getenv("GODEBUG")); err != nil {
		return err
	}
	global := js.Global()
	worker := global.Get("DedicatedWorkerGlobalScope")
	if !global.Get("isSecureContext").Equal(js.ValueOf(true)) ||
		!global.Get("crossOriginIsolated").Equal(js.ValueOf(true)) ||
		worker.Type() != js.TypeFunction || !global.InstanceOf(worker) {
		return ErrUnsupported
	}
	crypto := global.Get("crypto")
	if crypto.Type() != js.TypeObject || crypto.Get("getRandomValues").Type() != js.TypeFunction {
		return ErrUnsupported
	}
	subtle := crypto.Get("subtle")
	if subtle.Type() != js.TypeObject {
		return ErrUnsupported
	}
	for _, method := range []string{"importKey", "encrypt", "decrypt"} {
		if subtle.Get(method).Type() != js.TypeFunction {
			return ErrUnsupported
		}
	}
	return nil
}
