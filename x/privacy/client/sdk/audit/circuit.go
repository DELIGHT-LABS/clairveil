package audit

import (
	"fmt"

	privacycircuit "github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/internal/auditcore"
)

// CircuitBinding translates the immutable final PI23 plus its one r/nonce
// pair into the private/public fields of the inactive audit-field circuits.
// It is intentionally in the SDK boundary: it consumes a prepared object but
// does not create notes, select inputs, or serialize a witness.
func (p *Prepared) CircuitBinding() (privacycircuit.AuditPublic, privacycircuit.AuditRandomness, error) {
	var public privacycircuit.AuditPublic
	var random privacycircuit.AuditRandomness
	if p == nil || p.cleared {
		return public, random, fmt.Errorf("prepared audit transaction is cleared")
	}
	r, err := p.ProverScalarBE32()
	if err != nil {
		return public, random, err
	}
	defer clear(r[:])
	return auditcore.CircuitBinding(p.pi, r, p.envelope.Nonce())
}
