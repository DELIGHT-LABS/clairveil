package circuit

import (
	"math/big"
	"testing"

	"github.com/consensys/gnark-crypto/ecc"
	cryptoedwards "github.com/consensys/gnark-crypto/ecc/twistededwards"
	csbn254 "github.com/consensys/gnark/constraint/bn254"
	"github.com/consensys/gnark/constraint/solver"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/cs/r1cs"
	"github.com/consensys/gnark/std/algebra/native/twistededwards"
	"github.com/stretchr/testify/require"
)

type primeSubgroupCircuit struct {
	Point twistededwards.Point
}

func (c *primeSubgroupCircuit) Define(api frontend.API) error {
	curve, err := twistededwards.NewEdCurve(api, cryptoedwards.BN254)
	if err != nil {
		return err
	}
	assertPrimeSubgroupPoint(api, curve, c.Point)
	return nil
}

func TestPrimeSubgroupR1CSDoesNotTrustHints(t *testing.T) {
	ccs, err := frontend.Compile(ecc.BN254.ScalarField(), r1cs.NewBuilder, &primeSubgroupCircuit{})
	require.NoError(t, err)
	// The membership relation must be entirely in the R1CS. In particular,
	// rejecting an invalid point must not depend on a scalar hint's honesty.
	require.Empty(t, ccs.(*csbn254.R1CS).MHintsDependencies)
	x, y := pointBigInts(scalarMulBase(big.NewInt(17)))
	badX, badY := pointBigInts(onCurveNonSubgroupPointForTest(t))
	for _, tc := range []struct {
		name  string
		point twistededwards.Point
		valid bool
	}{
		{"prime subgroup", twistededwards.Point{X: x, Y: y}, true},
		{"identity", twistededwards.Point{X: 0, Y: 1}, false},
		{"order two", twistededwards.Point{X: 0, Y: -1}, false},
		{"on-curve outside subgroup", twistededwards.Point{X: badX, Y: badY}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full, err := frontend.NewWitness(&primeSubgroupCircuit{Point: tc.point}, ecc.BN254.ScalarField())
			require.NoError(t, err)
			calls := 0
			hostile := func(_ *big.Int, _, outputs []*big.Int) error {
				calls++
				for _, output := range outputs {
					output.SetInt64(0)
				}
				return nil
			}
			opts := []solver.Option{solver.WithNbTasks(2)}
			for _, hint := range solver.GetRegisteredHints() {
				opts = append(opts, solver.OverrideHint(solver.GetHintID(hint), hostile))
			}
			_, err = ccs.Solve(full, opts...)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Zero(t, calls, "subgroup R1CS must not consult prover-controlled hints")
		})
	}
}
