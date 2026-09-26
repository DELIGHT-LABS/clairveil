package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/cosmos/cosmos-sdk/client"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

type confirmationNode struct {
	client.CometRPC
	search func(context.Context, string) (*coretypes.ResultTxSearch, error)
}

func (n confirmationNode) TxSearch(ctx context.Context, query string, _ bool, _, _ *int, _ string) (*coretypes.ResultTxSearch, error) {
	return n.search(ctx, query)
}

func TestTransactionConfirmation(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	hashBytes, _ := hex.DecodeString(hash)
	success := func() *coretypes.ResultTxSearch {
		return &coretypes.ResultTxSearch{TotalCount: 1, Txs: []*coretypes.ResultTx{{Hash: hashBytes, Height: 42}}}
	}
	t.Run("pending then confirmed", func(t *testing.T) {
		calls := 0
		node := confirmationNode{search: func(_ context.Context, query string) (*coretypes.ResultTxSearch, error) {
			require.Equal(t, "tx.hash='"+strings.ToUpper(hash)+"'", query)
			calls++
			if calls == 1 {
				return &coretypes.ResultTxSearch{}, nil
			}
			return success(), nil
		}}
		require.NoError(t, pollTransactionConfirmation(context.Background(), node, hash, time.Nanosecond))
		require.Equal(t, 2, calls)
	})
	for _, tc := range []struct {
		name   string
		change func(*coretypes.ResultTxSearch)
		want   string
	}{
		{"execution failure", func(r *coretypes.ResultTxSearch) {
			r.Txs[0].TxResult.Code = 7
			r.Txs[0].TxResult.Log = "execution rejected"
		}, "code 7: execution rejected"},
		{"wrong hash", func(r *coretypes.ResultTxSearch) { r.Txs[0].Hash = []byte{1} }, "hash or height"},
		{"zero height", func(r *coretypes.ResultTxSearch) { r.Txs[0].Height = 0 }, "hash or height"},
		{"negative height", func(r *coretypes.ResultTxSearch) { r.Txs[0].Height = -1 }, "hash or height"},
		{"nil tx", func(r *coretypes.ResultTxSearch) { r.Txs[0] = nil }, "hash or height"},
		{"wrong count", func(r *coretypes.ResultTxSearch) { r.TotalCount = 0 }, "search response"},
		{"multiple matches", func(r *coretypes.ResultTxSearch) { r.TotalCount = 2; r.Txs = append(r.Txs, r.Txs[0]) }, "search response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := success()
			tc.change(result)
			node := confirmationNode{search: func(context.Context, string) (*coretypes.ResultTxSearch, error) { return result, nil }}
			require.ErrorContains(t, pollTransactionConfirmation(context.Background(), node, hash, time.Nanosecond), tc.want)
		})
	}
	t.Run("invalid input", func(t *testing.T) {
		for _, invalid := range []string{"", "abc", strings.Repeat("zz", 32), "' OR tx.height>0"} {
			require.ErrorContains(t, pollTransactionConfirmation(context.Background(), confirmationNode{}, invalid, time.Second), "invalid transaction hash")
		}
	})
	t.Run("nil response", func(t *testing.T) {
		node := confirmationNode{search: func(context.Context, string) (*coretypes.ResultTxSearch, error) { return nil, nil }}
		require.ErrorContains(t, pollTransactionConfirmation(context.Background(), node, hash, time.Second), "search response")
	})
	t.Run("rpc error", func(t *testing.T) {
		rpcErr := errors.New("rpc unavailable")
		calls := 0
		node := confirmationNode{search: func(context.Context, string) (*coretypes.ResultTxSearch, error) { calls++; return nil, rpcErr }}
		require.ErrorIs(t, pollTransactionConfirmation(context.Background(), node, hash, time.Second), rpcErr)
		require.Equal(t, 1, calls)
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		require.ErrorIs(t, pollTransactionConfirmation(ctx, confirmationNode{}, hash, time.Second), context.Canceled)
	})
	t.Run("cancel while pending", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		node := confirmationNode{search: func(context.Context, string) (*coretypes.ResultTxSearch, error) {
			cancel()
			return &coretypes.ResultTxSearch{}, nil
		}}
		require.ErrorIs(t, pollTransactionConfirmation(ctx, node, hash, time.Second), context.Canceled)
	})
	t.Run("timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		node := confirmationNode{search: func(context.Context, string) (*coretypes.ResultTxSearch, error) {
			return &coretypes.ResultTxSearch{}, nil
		}}
		require.ErrorIs(t, pollTransactionConfirmation(ctx, node, hash, time.Second), context.DeadlineExceeded)
	})
	t.Run("recursive waiter uses latest response hash", func(t *testing.T) {
		calls := 0
		node := confirmationNode{search: func(_ context.Context, query string) (*coretypes.ResultTxSearch, error) {
			calls++
			require.Equal(t, "tx.hash='"+strings.ToUpper(hash)+"'", query)
			return success(), nil
		}}
		executor := &auditTransferStepExecutor{}
		waiter := transferRecursiveBlockWaiter{clientCtx: client.Context{}.WithClient(node), executor: executor}
		require.ErrorContains(t, waiter.WaitForNextBlock(context.Background(), 999), "missing self-transfer response")
		executor.lastResponse = &sdk.TxResponse{TxHash: hash, Height: 0}
		require.NoError(t, waiter.WaitForNextBlock(context.Background(), 999))
		require.Equal(t, 1, calls)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		require.ErrorIs(t, waiter.WaitForNextBlock(ctx, 999), context.Canceled)
		require.Equal(t, 1, calls)
	})
}
