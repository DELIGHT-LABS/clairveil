//go:build !unix

package cli

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivacyLatencyTraceOnUnsupportedPlatform(t *testing.T) {
	t.Setenv(privacyLatencyTraceFileEnv, "")
	flow, err := newPrivacyLatencyFlow("transfer")
	require.NoError(t, err)
	require.Nil(t, flow)

	path := filepath.Join(t.TempDir(), "trace.jsonl")
	t.Setenv(privacyLatencyTraceFileEnv, path)
	flow, err = newPrivacyLatencyFlow("transfer")
	require.ErrorIs(t, err, errors.ErrUnsupported)
	require.Nil(t, flow)
	require.NoFileExists(t, path)
}
