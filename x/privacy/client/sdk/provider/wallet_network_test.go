package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	cmtjson "github.com/cometbft/cometbft/libs/json"
	p2p "github.com/cometbft/cometbft/p2p"
	cmtcore "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type walletNetworkRPC struct {
	ScanRPCClient
	document *cmttypes.GenesisDoc
	chainID  string
	chunks   [][]byte
}

func (r *walletNetworkRPC) Status(context.Context) (*cmtcore.ResultStatus, error) {
	return &cmtcore.ResultStatus{NodeInfo: p2p.DefaultNodeInfo{Network: r.chainID}}, nil
}

func (r *walletNetworkRPC) Genesis(context.Context) (*cmtcore.ResultGenesis, error) {
	if r.chunks != nil {
		return nil, errors.New("response is large, use genesis_chunked")
	}
	return &cmtcore.ResultGenesis{Genesis: r.document}, nil
}

func (r *walletNetworkRPC) GenesisChunked(_ context.Context, i uint) (*cmtcore.ResultGenesisChunk, error) {
	return &cmtcore.ResultGenesisChunk{
		ChunkNumber: int(i), TotalChunks: len(r.chunks), Data: base64.StdEncoding.EncodeToString(r.chunks[i]),
	}, nil
}

func TestWalletNetworkVerifiesChainAndCanonicalGenesis(t *testing.T) {
	ctx := context.Background()
	document := &cmttypes.GenesisDoc{ChainID: "network-test", GenesisTime: time.Unix(100, 0).UTC()}
	document.AppState = json.RawMessage(`{"privacy":{"commitments":["AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAE="]},"module":{"value":1}}`)
	require.NoError(t, document.ValidateAndComplete())
	rpc := &walletNetworkRPC{document: document, chainID: document.ChainID}
	provider := ScanQueryProvider{RPCClient: rpc}

	first, err := provider.WalletNetwork(ctx, "network-test")
	require.NoError(t, err)
	commitment := [32]byte{31: 1}
	require.Contains(t, first.GenesisCommitments, commitment)
	require.Len(t, first.Identity.GenesisHash, 64)

	document.AppState = json.RawMessage(`{ "module": { "value": 1 }, "privacy": { "commitments": ["AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAE="] } }`)
	formatted, err := provider.WalletNetwork(ctx, "network-test")
	require.NoError(t, err)
	require.Equal(t, first.Identity, formatted.Identity)

	encoded, err := cmtjson.Marshal(document)
	require.NoError(t, err)
	rpc.chunks = [][]byte{encoded[:20], encoded[20:]}
	chunked, err := provider.WalletNetwork(ctx, "network-test")
	require.NoError(t, err)
	require.Equal(t, first.Identity, chunked.Identity)
	_, err = readWalletGenesisChunks(ctx, rpc, len(encoded))
	require.NoError(t, err)
	_, err = readWalletGenesisChunks(ctx, rpc, len(encoded)-1)
	require.ErrorContains(t, err, "bytes")
	rpc.chunks = make([][]byte, maxWalletGenesisChunks+1)
	_, err = provider.WalletNetwork(ctx, "network-test")
	require.ErrorContains(t, err, "chunks")
	rpc.chunks = nil

	document.GenesisTime = time.Unix(200, 0).UTC()
	different, err := provider.WalletNetwork(ctx, "network-test")
	require.NoError(t, err)
	require.NotEqual(t, first.Identity.GenesisHash, different.Identity.GenesisHash)

	_, err = provider.WalletNetwork(ctx, "other")
	require.ErrorContains(t, err, "chain ID mismatch")
	document.ChainID = "other"
	_, err = provider.WalletNetwork(ctx, "network-test")
	require.ErrorContains(t, err, "genesis does not match")
}

func TestWalletNetworkReadsV4ExportedCommitments(t *testing.T) {
	commitment := [32]byte{31: 1}
	document := &cmttypes.GenesisDoc{ChainID: "export-test", GenesisTime: time.Unix(100, 0).UTC()}
	rpc := &walletNetworkRPC{document: document, chainID: document.ChainID}
	provider := ScanQueryProvider{RPCClient: rpc}

	exported := privacytypes.GenesisStateV4{
		FormatVersion: 4, Mode: "FRESH", InitialHeight: 1, RestartHeight: 11,
		State: &privacytypes.GenesisState{Commitments: [][]byte{commitment[:]}},
	}
	encoded, err := json.Marshal(map[string]privacytypes.GenesisStateV4{"privacy": exported})
	require.NoError(t, err)
	document.AppState = encoded
	network, err := provider.WalletNetwork(context.Background(), "export-test")
	require.NoError(t, err)
	require.Contains(t, network.GenesisCommitments, commitment)

	exported.State, exported.RestartHeight = nil, 0
	encoded, err = json.Marshal(map[string]privacytypes.GenesisStateV4{"privacy": exported})
	require.NoError(t, err)
	document.AppState = encoded
	fresh, err := provider.WalletNetwork(context.Background(), "export-test")
	require.NoError(t, err)
	require.Empty(t, fresh.GenesisCommitments)
	require.NotEqual(t, network.Identity, fresh.Identity)
}
