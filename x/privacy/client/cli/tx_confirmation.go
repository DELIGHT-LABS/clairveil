package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"time"

	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/cosmos/cosmos-sdk/client"
)

type transactionSearcher interface {
	TxSearch(context.Context, string, bool, *int, *int, string) (*coretypes.ResultTxSearch, error)
}

func waitForTransactionConfirmation(ctx context.Context, clientCtx client.Context, hash string) error {
	node, err := clientCtx.GetNode()
	if err != nil {
		return fmt.Errorf("get node to confirm transaction %s: %w", hash, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return pollTransactionConfirmation(ctx, node, hash, time.Second)
}

// TxSearch uses the connected node's transaction index. An empty result means
// not yet included; RPC errors (including disabled indexing) must not be retried.
// Confirmation never broadcasts again, including after timeout.
func pollTransactionConfirmation(ctx context.Context, node transactionSearcher, hash string, interval time.Duration) error {
	decoded, err := hex.DecodeString(hash)
	if err != nil || len(decoded) != 32 {
		return fmt.Errorf("invalid transaction hash %q: expected 32-byte hexadecimal hash", hash)
	}
	page, perPage := 1, 2
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("waiting for transaction %s confirmation: %w", hash, err)
		}
		result, err := node.TxSearch(ctx, fmt.Sprintf("tx.hash='%X'", decoded), false, &page, &perPage, "asc")
		if err != nil {
			return fmt.Errorf("query transaction %s confirmation (node transaction indexing required): %w", hash, err)
		}
		if result == nil || result.TotalCount != len(result.Txs) || len(result.Txs) > 1 {
			return fmt.Errorf("invalid confirmation search response for transaction %s", hash)
		}
		if len(result.Txs) == 1 {
			tx := result.Txs[0]
			if tx == nil || !bytes.Equal(tx.Hash, decoded) || tx.Height <= 0 {
				return fmt.Errorf("invalid confirmation hash or height for transaction %s", hash)
			}
			if tx.TxResult.Code != 0 {
				return fmt.Errorf("transaction %s failed at height %d with code %d: %s", hash, tx.Height, tx.TxResult.Code, tx.TxResult.Log)
			}
			return nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("waiting for transaction %s confirmation: %w", hash, ctx.Err())
		case <-timer.C:
		}
	}
}
