package inputlimit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestReadFileBoundaries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input")
	require.NoError(t, os.WriteFile(path, []byte("1234"), 0o600))
	got, err := ReadFile(path, 4)
	require.NoError(t, err)
	require.Equal(t, "1234", string(got))
	_, err = ReadFile(path, 3)
	require.ErrorContains(t, err, "size limit")
	_, err = ReadFile(dir, 4)
	require.ErrorContains(t, err, "regular file")
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, unix.Mkfifo(fifo, 0o600))
	_, err = ReadFile(fifo, 4)
	require.ErrorContains(t, err, "regular file")
	_, err = ReadFile(filepath.Join(dir, "missing"), 4)
	require.True(t, os.IsNotExist(err))
}
