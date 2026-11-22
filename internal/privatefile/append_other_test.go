//go:build !unix

package privatefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAppendUnsupportedLeavesFilesUntouched(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing")
	require.NoError(t, os.WriteFile(existing, []byte("original"), 0o600))
	missing := filepath.Join(dir, "missing")
	for _, path := range []string{existing, missing} {
		for _, record := range [][]byte{nil, []byte("record\n")} {
			err := Append(path, record)
			require.ErrorIs(t, err, errors.ErrUnsupported)
			require.ErrorContains(t, err, "private append is unsupported")
		}
	}
	contents, err := os.ReadFile(existing)
	require.NoError(t, err)
	require.Equal(t, "original", string(contents))
	_, err = os.Stat(missing)
	require.True(t, os.IsNotExist(err))
}
