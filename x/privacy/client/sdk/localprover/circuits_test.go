package localprover

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/cs/r1cs"
)

// Keep the lightweight circuit package byte-compatible with the existing
// setup. Recompiling constraints is local and does not generate a new key.
func TestTestnetCircuitPins(t *testing.T) {
	for id, shape := range map[string]frontend.Circuit{
		Deposit: &circuit.DepositAuditFieldV1{}, Transfer: &circuit.JoinSplitAuditFieldV1{}, Withdraw: &circuit.SpendAuditFieldV1{},
	} {
		t.Run(id, func(t *testing.T) {
			cc, err := frontend.Compile(ecc.BN254.ScalarField(), r1cs.NewBuilder, shape)
			if err != nil {
				t.Fatal(err)
			}
			hash := sha256.New()
			if _, err := cc.WriteTo(hash); err != nil {
				t.Fatal(err)
			}
			base, _ := stem(id)
			if hex.EncodeToString(hash.Sum(nil)) != pins[base+"_r1cs.bin"].SHA256 {
				t.Fatal("compiled constraints differ from the v0.6.1 release")
			}
		})
	}
}
