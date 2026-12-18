package address_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cosmos/btcutil/bech32"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/address"
)

func TestShieldedAddressV061(t *testing.T) {
	// Recipient from the v0.6.1 payroll fixtures.
	const text = "clairs19x5u4mf4l4zqcpvr7d809fh4tjy5j50p2mwgky0nj38jpqpj7svndu3hqshu5e3s8w6pea5p30xek5p9flxjf7f44xh7cnfrlsd84pc7upgh3"
	for _, input := range []string{text, strings.ToUpper(text)} {
		bundle, err := address.DecodeShieldedAddressBundle(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := address.EncodeShieldedAddressWithView(bundle.SpendPubKey, bundle.ViewPubKey)
		if err != nil || got != text {
			t.Fatalf("shielded address round trip: got %q, err %v", got, err)
		}
	}
}

func TestDecodeAccount(t *testing.T) {
	const hrp = "clair"
	encode := func(payload []byte) string {
		t.Helper()
		text, err := bech32.EncodeFromBase256(hrp, payload)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, size := range []int{1, 20, 32, 255} {
		want := bytes.Repeat([]byte{0xa5}, size)
		got, err := address.DecodeAccount(encode(want), hrp)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("decode %d bytes: got %x, err %v", size, got, err)
		}
	}

	valid := encode([]byte{1})
	badPadding, err := bech32.Encode(hrp, []byte{0, 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, text, prefix string }{
		{"empty prefix", valid, ""},
		{"wrong prefix", valid, "other"},
		{"uppercase", strings.ToUpper(valid), hrp},
		{"mixed case", "C" + valid[1:], hrp},
		{"whitespace", valid + " ", hrp},
		{"checksum", valid[:len(valid)-1] + "q", hrp},
		{"padding", badPadding, hrp},
		{"empty payload", encode(nil), hrp},
		{"oversized payload", encode(make([]byte, 256)), hrp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := address.DecodeAccount(tc.text, tc.prefix); err == nil || got != nil {
				t.Fatalf("expected rejection, got %x, err %v", got, err)
			}
		})
	}
}
