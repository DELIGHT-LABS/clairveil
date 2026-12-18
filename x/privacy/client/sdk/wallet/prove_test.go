package wallet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/prover"
)

func TestProveWithOnce(t *testing.T) {
	dir := os.Getenv("CLAIRVEIL_WALLET_TEST_RAW")
	if dir == "" {
		t.Skip("requires a wallet bundle")
	}
	tx, seed := fixture(t)
	loaded, err := localprover.Load(dir, localprover.Deposit)
	check(t, err)
	defer loaded.Close()
	v, err := localprover.LoadVerifier(dir, localprover.Deposit)
	check(t, err)
	wrong, err := localprover.LoadVerifier(dir, localprover.Withdraw)
	check(t, err)
	src := func(context.Context) (Snapshot, error) { return tx.Snapshot, nil }
	prepare := func() *Prepared {
		t.Helper()
		p, err := PrepareDeposit(tx, seed, "synthetic")
		check(t, err)
		t.Cleanup(p.Clear)
		return p
	}
	p := prepare()
	calls := 0
	var borrowed, previous []byte
	executor := prover.ExecutorFunc(func(ctx context.Context, r prover.Request) (*prover.Response, error) {
		calls++
		borrowed = r.Witness
		if len(r.Witness) == 0 || bytes.Contains(r.Witness, seed) || fmt.Sprintf("%#v", r) != "prover.Request(<redacted>)" {
			t.Fatal("unexpected executor data")
		}
		response, err := loaded.ProveAuditField(ctx, r)
		check(t, err)
		previous = bytes.Clone(response.Proof)
		encoded, err := json.Marshal(response)
		check(t, err)
		return prover.DecodeResponseJSON(encoded)
	})
	msg, err := p.ProveWithOnce(context.Background(), executor, v, src)
	check(t, err)
	if msg == nil || calls != 1 || !bytes.Equal(borrowed, make([]byte, len(borrowed))) {
		t.Fatal("witness retained or repeated")
	}
	if _, err = p.ProveWithOnce(context.Background(), executor, v, src); !errors.Is(err, ErrConsumed) || calls != 1 {
		t.Fatal("execution repeated")
	}

	for _, scenario := range []string{"nil", "wrong-verifier", "stale-before", "stale-after", "cancel-before", "cancel-during", "corrupt-proof", "replay", "mutation", "identity", "artifact", "failed"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "cancel-before" {
				cancel()
			}
			q := prepare()
			verifier := v
			if scenario == "wrong-verifier" {
				verifier = wrong
			}
			originalPI := q.PublicInputs()
			seen := q.state.full
			attempts, refresh := 0, 0
			source := func(context.Context) (Snapshot, error) {
				refresh++
				s := tx.Snapshot
				if scenario == "stale-before" || (scenario == "stale-after" && refresh == 2) {
					s.Epoch++
				}
				return s, nil
			}
			client := prover.ExecutorFunc(func(ctx context.Context, r prover.Request) (*prover.Response, error) {
				attempts++
				switch scenario {
				case "nil":
					return nil, nil
				case "failed":
					return nil, errors.New("test failure")
				case "cancel-during":
					cancel()
				case "stale-after":
					return loaded.ProveAuditField(ctx, r)
				case "mutation":
					r.PublicInputs[0][0] ^= 1
				case "identity":
					r.CircuitID = localprover.Withdraw
				case "artifact":
					r.ArtifactHash[0] ^= 1
				case "corrupt-proof":
					return r.Reply(previous[:160]), nil
				}
				return r.Reply(previous), nil
			})
			m, err := q.ProveWithOnce(ctx, client, verifier, source)
			if m != nil || err == nil || !bytes.Equal(originalPI, q.PublicInputs()) || !bytes.Equal(seen, make([]byte, len(seen))) {
				t.Fatal("unsafe result or mutation")
			}
			if scenario == "stale-after" && (refresh != 2 || !errors.Is(err, ErrStale)) {
				t.Fatal("stale proof not checked")
			}
			if scenario == "replay" && !errors.Is(err, localprover.ErrProof) {
				t.Fatal("missing local proof verification")
			}
			want := 1
			if scenario == "stale-before" || scenario == "wrong-verifier" || scenario == "cancel-before" {
				want = 0
			}
			if attempts != want {
				t.Fatalf("executor called %d times", attempts)
			}
			if _, err = q.ProveLocal(ctx, loaded, src); !errors.Is(err, ErrConsumed) {
				t.Fatal("automatic retry possible")
			}
		})
	}

	p = prepare()
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func(copy Prepared) {
			defer wg.Done()
			_, _ = copy.ProveWithOnce(context.Background(), prover.ExecutorFunc(func(context.Context, prover.Request) (*prover.Response, error) {
				count.Add(1)
				return nil, errors.New("stop")
			}), v, src)
		}(*p)
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("concurrent disclosure")
	}
}
