package prover

import "testing"

func TestDecodeResponseJSON(t *testing.T) {
	for _, raw := range []string{
		`{"version":"v1","proof":"AA==","proof":"AA=="}`,
		`{"version":"v1","unexpected":0}`, `{}{}`, `{"proof":"bad!"}`,
	} {
		if _, err := DecodeResponseJSON([]byte(raw)); err == nil {
			t.Fatal("accepted invalid response")
		}
	}
}
