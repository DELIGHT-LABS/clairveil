package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	cmtjson "github.com/cometbft/cometbft/libs/json"
	cmtcore "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"

	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
)

// CometBFT normally delivers 16 MiB chunks. Bound both requests and the
// assembled document before allocating space for decoded data.
const (
	maxWalletGenesisChunks = 256
	maxWalletGenesisBytes  = 256 << 20
)

type walletGenesisClient interface {
	Genesis(ctx context.Context) (*cmtcore.ResultGenesis, error)
}

type walletGenesisChunkClient interface {
	GenesisChunked(ctx context.Context, id uint) (*cmtcore.ResultGenesisChunk, error)
}

// WalletNetwork checks the RPC's status and genesis chain IDs against the
// configured chain ID, if supplied. Use the same trusted node for scan queries.
func (p ScanQueryProvider) WalletNetwork(ctx context.Context, expectedChainID string) (*privacyscan.WalletNetwork, error) {
	client, ok := p.RPCClient.(walletGenesisClient)
	if !ok {
		return nil, fmt.Errorf("an RPC client with genesis support is required")
	}
	status, err := p.RPCClient.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("get wallet network status: %w", err)
	}
	if status == nil || strings.TrimSpace(status.NodeInfo.Network) == "" {
		return nil, fmt.Errorf("RPC status does not identify a wallet network")
	}
	chainID := status.NodeInfo.Network
	if expectedChainID != "" && chainID != expectedChainID {
		return nil, fmt.Errorf("wallet chain ID mismatch: configured %q, node %q", expectedChainID, chainID)
	}
	genesis, err := client.Genesis(ctx)
	if err != nil && strings.Contains(err.Error(), "genesis_chunked") {
		if chunks, ok := p.RPCClient.(walletGenesisChunkClient); ok {
			var doc *cmttypes.GenesisDoc
			doc, err = readWalletGenesisChunks(ctx, chunks, maxWalletGenesisBytes)
			genesis = &cmtcore.ResultGenesis{Genesis: doc}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("get wallet network genesis: %w", err)
	}
	if genesis == nil || genesis.Genesis == nil || genesis.Genesis.ChainID != chainID {
		return nil, fmt.Errorf("wallet genesis does not match the RPC chain ID %q", chainID)
	}

	encoded, err := cmtjson.Marshal(genesis.Genesis)
	if err != nil {
		return nil, fmt.Errorf("encode wallet genesis: %w", err)
	}
	// Normalize object key order and whitespace, retaining exact JSON numbers.
	var document map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode wallet genesis: %w", err)
	}
	canonical, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("canonicalize wallet genesis: %w", err)
	}
	digest := sha256.Sum256(canonical)
	network := &privacyscan.WalletNetwork{
		Identity:           privacyscan.NetworkIdentity{ChainID: chainID, GenesisHash: hex.EncodeToString(digest[:])},
		GenesisCommitments: make(map[[32]byte]struct{}),
	}
	var modules struct {
		Privacy struct {
			FormatVersion uint32   `json:"format_version"`
			Commitments   [][]byte `json:"commitments"`
			State         *struct {
				Commitments [][]byte `json:"commitments"`
			} `json:"state"`
		} `json:"privacy"`
	}
	if len(genesis.Genesis.AppState) != 0 {
		if err := json.Unmarshal(genesis.Genesis.AppState, &modules); err != nil {
			return nil, fmt.Errorf("decode wallet genesis commitments: %w", err)
		}
	}
	privacy := modules.Privacy
	commitments := privacy.Commitments
	switch privacy.FormatVersion {
	case 0:
		if privacy.State != nil {
			return nil, fmt.Errorf("unexpected nested state in legacy privacy genesis")
		}
	case 4:
		if len(commitments) != 0 {
			return nil, fmt.Errorf("unexpected top-level commitments in V4 privacy genesis")
		}
		if privacy.State != nil {
			commitments = privacy.State.Commitments
		}
	default:
		return nil, fmt.Errorf("unsupported privacy genesis format version %d", privacy.FormatVersion)
	}
	for _, commitment := range commitments {
		if len(commitment) != 32 {
			return nil, fmt.Errorf("invalid privacy commitment in wallet genesis")
		}
		network.GenesisCommitments[[32]byte(commitment)] = struct{}{}
	}
	return network, nil
}

func readWalletGenesisChunks(ctx context.Context, client walletGenesisChunkClient, maxBytes int) (*cmttypes.GenesisDoc, error) {
	var contents bytes.Buffer
	total := 1
	for i := 0; i < total; i++ {
		chunk, err := client.GenesisChunked(ctx, uint(i))
		if err != nil {
			return nil, err
		}
		if chunk == nil || chunk.ChunkNumber != i || chunk.TotalChunks <= i || (i > 0 && chunk.TotalChunks != total) {
			return nil, fmt.Errorf("inconsistent genesis chunk %d", i)
		}
		if chunk.TotalChunks > maxWalletGenesisChunks {
			return nil, fmt.Errorf("wallet genesis exceeds %d chunks", maxWalletGenesisChunks)
		}
		total = chunk.TotalChunks
		remaining := maxBytes - contents.Len()
		if len(chunk.Data) > base64.StdEncoding.EncodedLen(remaining) {
			return nil, fmt.Errorf("wallet genesis exceeds %d bytes", maxBytes)
		}
		decoded, err := base64.StdEncoding.DecodeString(chunk.Data)
		if err != nil {
			return nil, fmt.Errorf("decode genesis chunk %d: %w", i, err)
		}
		if len(decoded) > remaining {
			return nil, fmt.Errorf("wallet genesis exceeds %d bytes", maxBytes)
		}
		contents.Write(decoded)
	}
	var genesis cmttypes.GenesisDoc
	if err := cmtjson.Unmarshal(contents.Bytes(), &genesis); err != nil {
		return nil, err
	}
	return &genesis, nil
}
