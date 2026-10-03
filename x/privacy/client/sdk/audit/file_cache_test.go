package audit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCosmosFileCacheReadLimits(t *testing.T) {
	cache := &CosmosFileCache{Path: filepath.Join(t.TempDir(), "cache.json")}
	identity := CosmosCacheIdentity{Network: [32]byte{1}, ChainID: "chain-1", FromHeight: 1, ToHeight: 2}
	_, found, err := cache.LoadExisting()
	require.NoError(t, err)
	require.False(t, found)
	state, err := cache.Load(identity)
	require.NoError(t, err)
	require.NoError(t, cache.Store(state))
	read, found, err := cache.LoadExisting()
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, state, read)
	require.NoError(t, os.WriteFile(cache.Path, []byte("{"), 0o600))
	_, _, err = cache.LoadExisting()
	require.ErrorContains(t, err, "decode audit collector cache")
	_, err = cache.Load(identity)
	require.ErrorContains(t, err, "decode audit collector cache")
}
