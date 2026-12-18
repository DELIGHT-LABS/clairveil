package localprover

import (
	"bytes"
	"context"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/prover"
)

var _ prover.Executor = (*Prover)(nil)

// ProveAuditField adapts a loaded local bundle to the same V2 contract as
// a wallet-supplied executor. No network access is involved.
func (p *Prover) ProveAuditField(ctx context.Context, r prover.Request) (*prover.Response, error) {
	hash := ManifestHash()
	if ctx == nil || p == nil || p.verifier == nil || r.Version != prover.RequestVersion || r.CircuitSetID != CircuitSetID ||
		r.CircuitID != p.verifier.id || !bytes.Equal(r.ArtifactHash, hash[:]) || len(r.PublicInputs) != publicCount {
		return nil, ErrWitness
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pi := make([]byte, 0, PublicInputSize)
	for _, v := range r.PublicInputs {
		if len(v) != 32 {
			return nil, ErrWitness
		}
		pi = append(pi, v...)
	}
	proof, err := p.Prove(r.Witness, pi)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return r.Reply(proof), nil
}
