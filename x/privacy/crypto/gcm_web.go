//go:build clairveil_wallet && !purego && js && wasm

package crypto

import (
	"errors"
	"syscall/js"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/internal/ctbn254/secretprofile"
)

var errWebCrypto = errors.New("wallet WebCrypto operation failed")

func sealWalletGCM(key, nonce, plaintext []byte) ([]byte, error) {
	return callWebGCM("encrypt", key, nonce, plaintext, len(plaintext)+asymTagSize)
}

func openWalletGCM(key, nonce, ciphertext []byte) ([]byte, error) {
	return callWebGCM("decrypt", key, nonce, ciphertext, len(ciphertext)-asymTagSize)
}

// Called from a Go goroutine, never a blocking JS event handler. WebCrypto
// owns a non-extractable CryptoKey with only the requested operation enabled.
func callWebGCM(op string, key, nonce, data []byte, want int) (out []byte, err error) {
	defer func() {
		if recover() != nil {
			clear(out)
			out = nil
			err = errWebCrypto
		}
	}()
	if err := secretprofile.CheckWallet(); err != nil {
		return nil, err
	}
	if len(key) != 32 || len(nonce) != asymNonceSize || want < 0 {
		return nil, errWebCrypto
	}
	subtle := js.Global().Get("crypto").Get("subtle")
	uint8Array := js.Global().Get("Uint8Array")
	raw := uint8Array.New(len(key))
	defer raw.Call("fill", 0)
	js.CopyBytesToJS(raw, key)
	promise := subtle.Call("importKey", "raw", raw, "AES-GCM", false, []any{op})
	raw.Call("fill", 0)
	handle, err := awaitCrypto(promise)
	if err != nil {
		return nil, err
	}
	iv := uint8Array.New(len(nonce))
	js.CopyBytesToJS(iv, nonce)
	input := uint8Array.New(len(data))
	defer input.Call("fill", 0)
	js.CopyBytesToJS(input, data)
	promise = subtle.Call(op, map[string]any{"name": "AES-GCM", "iv": iv, "tagLength": 128}, handle, input)
	input.Call("fill", 0)
	result, err := awaitCrypto(promise)
	if err != nil {
		return nil, err
	}
	bytes := uint8Array.New(result)
	defer bytes.Call("fill", 0)
	if bytes.Length() != want {
		return nil, errWebCrypto
	}
	out = make([]byte, want)
	if js.CopyBytesToGo(out, bytes) != want {
		clear(out)
		return nil, errWebCrypto
	}
	return out, nil
}

func awaitCrypto(promise js.Value) (js.Value, error) {
	done := make(chan js.Value, 1)
	resolve := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- args[0]
		return nil
	})
	reject := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		done <- js.Undefined()
		return nil
	})
	defer resolve.Release()
	defer reject.Release()
	promise.Call("then", resolve, reject)
	value := <-done
	if value.IsUndefined() {
		return js.Value{}, errWebCrypto
	}
	return value, nil
}
