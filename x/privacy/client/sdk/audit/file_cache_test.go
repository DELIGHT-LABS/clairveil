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

func TestCosmosFileCacheReportsDirectorySyncOpenFailure(t *testing.T) {
	dir := t.TempDir()
	cache := &CosmosFileCache{Path: filepath.Join(dir, "cache.json")}
	state := newCosmosCacheState(CosmosCacheIdentity{Network: [32]byte{1}, ChainID: "chain-1", FromHeight: 1, ToHeight: 2})
	require.NoError(t, os.Chmod(dir, 0o300))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) })
	if f, err := os.Open(dir); err == nil {
		require.NoError(t, f.Close())
		t.Skip("test requires directory read permission enforcement")
	}
	err := cache.Store(state)
	require.ErrorIs(t, err, os.ErrPermission)
	info, err := os.Stat(cache.Path)
	require.NoError(t, err, "the replacement must have succeeded before directory open failed")
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
