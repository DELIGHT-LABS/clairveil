//go:build unix

package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func openAuditKeyring(path string) (*os.File, int, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("open audit keyring: %w", err)
	}
	var info unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &info); err != nil {
		f.Close()
		return nil, 0, fmt.Errorf("stat audit keyring: %w", err)
	}
	if info.Uid != uint32(os.Geteuid()) || info.Mode != unix.S_IFREG|0o600 || info.Size <= 0 || info.Size > maxAuditKeyringBytes {
		f.Close()
		return nil, 0, fmt.Errorf("audit keyring must be a non-empty bounded owner-owned 0600 regular file")
	}
	return f, int(info.Size), nil
}
