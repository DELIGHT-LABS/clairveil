//go:build unix

package privatefile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestWriteReplacesPermissiveFileWithOwnerOnlyMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private.json")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	require.NoError(t, os.Chmod(path, 0o644))

	require.NoError(t, Write(path, []byte("new")))

	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, []byte("new"), contents)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteNewDoesNotReplaceExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.json")
	require.NoError(t, WriteNew(path, []byte("original")))
	require.ErrorIs(t, WriteNew(path, []byte("replacement")), os.ErrExist)

	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(contents))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteReplacesSymlinkWithoutChangingTarget(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.json")
	linkPath := filepath.Join(dir, "private.json")
	require.NoError(t, os.WriteFile(targetPath, []byte("target"), 0o600))
	require.NoError(t, os.Symlink(targetPath, linkPath))

	require.NoError(t, Write(linkPath, []byte("replacement")))

	targetContents, err := os.ReadFile(targetPath)
	require.NoError(t, err)
	require.Equal(t, []byte("target"), targetContents)
	linkInfo, err := os.Lstat(linkPath)
	require.NoError(t, err)
	require.True(t, linkInfo.Mode().IsRegular())
	require.Equal(t, os.FileMode(0o600), linkInfo.Mode().Perm())
}

func TestAppendPrivateFileBoundary(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o700))
	path := filepath.Join(dir, "trace.jsonl")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o644))
	require.NoError(t, Append(path, []byte("new\n")))
	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "old\nnew\n", string(contents))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(path, link))
	require.Error(t, Append(link, []byte("no")))
	parentLink := filepath.Join(t.TempDir(), "parent")
	require.NoError(t, os.Symlink(dir, parentLink))
	require.Error(t, Append(filepath.Join(parentLink, "trace.jsonl"), []byte("no")))
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, unix.Mkfifo(fifo, 0o600))
	require.Error(t, Append(fifo, []byte("no")))
	require.NoError(t, os.Chmod(dir, 0o755))
	require.ErrorContains(t, Append(path, []byte("no")), "0700")
	contents, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "old\nnew\n", string(contents))
}

func TestAppendRejectsTrailingDirectorySeparator(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o700))
	path := dir + string(os.PathSeparator)
	require.ErrorContains(t, Append(path, nil), "directory separator")
	require.ErrorContains(t, Append(path, []byte("record")), "directory separator")
	require.NoFileExists(t, filepath.Join(dir, filepath.Base(dir)))
}

type failingAppendWriter struct {
	n                  int
	writeErr, closeErr error
}

func (w failingAppendWriter) Write([]byte) (int, error) { return w.n, w.writeErr }
func (w failingAppendWriter) Close() error              { return w.closeErr }

func TestAppendWriteAndCloseErrors(t *testing.T) {
	closeErr := errors.New("close failure")
	writeErr := errors.New("write failure")
	err := writeAndClose(failingAppendWriter{n: 1, closeErr: closeErr}, []byte("record"))
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.ErrorIs(t, err, closeErr)
	err = writeAndClose(failingAppendWriter{writeErr: writeErr, closeErr: closeErr}, []byte("record"))
	require.ErrorIs(t, err, writeErr)
	require.ErrorIs(t, err, closeErr)
}
