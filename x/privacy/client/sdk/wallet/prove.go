package wallet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/prover"
)

var (
	ErrStale    = errors.New("wallet snapshot changed or transaction expired")
	ErrConsumed = errors.New("wallet preparation already cleared or consumed")
)

// SnapshotSource refreshes the independently authenticated view before and
// after a proving attempt. It receives no private transaction data.
type SnapshotSource func(context.Context) (Snapshot, error)

// Prepared shares its one-use state even across value copies. Always defer
// Clear after preparing, including when the user cancels before proving.
type Prepared struct{ state *preparedState }
type preparedState struct {
	mu       sync.Mutex
	full     []byte
	id       string
	snapshot Snapshot
	expires  int64
	pi       []byte
	wire     messageParts
}

func (Prepared) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte("wallet.Prepared(<redacted>)")) }
func (Prepared) MarshalJSON() ([]byte, error) {
	return nil, errors.New("wallet preparation serialization disabled")
}
func (p *Prepared) CircuitID() string    { return p.state.id }
func (p *Prepared) PublicInputs() []byte { return bytes.Clone(p.state.pi) }

func (p *Prepared) take() ([]byte, error) {
	if p == nil || p.state == nil {
		return nil, ErrConsumed
	}
	s := p.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.full == nil {
		return nil, ErrConsumed
	}
	full := s.full
	s.full = nil
	return full, nil
}

// Clear discards an unused witness. During a running proof the proving call
// owns it and performs cleanup, even on failure.
func (p *Prepared) Clear() {
	full, _ := p.take()
	clear(full)
}

func (s *preparedState) check(ctx context.Context, snapshots SnapshotSource) error {
	if ctx == nil || snapshots == nil {
		return errors.New("context and snapshot source required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := snapshots(ctx)
	if err != nil {
		return err
	}
	if current.Validate() != nil || !s.snapshot.SameNamespace(current) || time.Now().Unix() >= s.expires {
		return ErrStale
	}
	return ctx.Err()
}

// ProveLocal runs the pinned local prover once. It never contacts a service
// or retries. Cancellation discards a result, but cannot preempt gnark.
func (p *Prepared) ProveLocal(ctx context.Context, prover *localprover.Prover, snapshots SnapshotSource) (*Message, error) {
	full, err := p.take()
	if err != nil {
		return nil, err
	}
	defer clear(full)
	s := p.state
	if prover == nil || prover.Verifier() == nil || prover.Verifier().CircuitID() != s.id {
		return nil, errors.New("wrong wallet prover")
	}
	if err = s.check(ctx, snapshots); err != nil {
		return nil, err
	}
	proof, err := prover.Prove(full, s.pi)
	if err != nil {
		return nil, err
	}
	if err = s.check(ctx, snapshots); err != nil {
		return nil, err
	}
	return s.message(proof), nil
}

// ProveWithOnce releases a full witness to the explicitly selected executor
// for this transaction only. For remote use, obtain informed per-transaction
// consent first. No seed is passed, but input notes and audit randomness are
// sensitive. Load verifier from the pinned common bundle independently.
// Any failure consumes the preparation. There are no retries or fallbacks.
func (p *Prepared) ProveWithOnce(ctx context.Context, executor prover.Executor, verifier *localprover.Verifier, snapshots SnapshotSource) (*Message, error) {
	full, err := p.take()
	if err != nil {
		return nil, err
	}
	defer clear(full)
	s := p.state
	if executor == nil || verifier == nil || verifier.CircuitID() != s.id {
		return nil, errors.New("matching verifier and explicitly selected prover are required")
	}
	if err = s.check(ctx, snapshots); err != nil {
		return nil, err
	}
	// Never trust a request slice after handing it to an external callback.
	hash := s.snapshot.ArtifactHash
	req := prover.Request{Version: prover.RequestVersion, CircuitSetID: localprover.CircuitSetID, CircuitID: s.id,
		ArtifactHash: hash[:], PublicInputs: splitInputs(bytes.Clone(s.pi)), Witness: full}
	response, err := executor.ProveAuditField(ctx, req)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	proof, err := response.BoundProof(localprover.CircuitSetID, s.id, s.snapshot.ArtifactHash[:], splitInputs(s.pi))
	if err != nil {
		return nil, err
	}
	if err = verifier.Verify(proof, s.pi); err != nil {
		return nil, err
	}
	if err = s.check(ctx, snapshots); err != nil {
		return nil, err
	}
	return s.message(proof), nil
}

func splitInputs(pi []byte) [][]byte {
	fields := make([][]byte, len(pi)/32)
	for i := range fields {
		fields[i] = pi[i*32 : (i+1)*32 : (i+1)*32]
	}
	return fields
}
