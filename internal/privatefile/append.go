//go:build unix

package privatefile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Append writes one record to an owner-only regular file in an existing,
// owner-owned 0700 directory. A nil record performs the same path preflight.
func Append(path string, record []byte) (err error) {
	if len(path) > 0 && os.IsPathSeparator(path[len(path)-1]) {
		return fmt.Errorf("private append file path must not end in a directory separator")
	}
	dirFD, err := unix.Open(filepath.Dir(path), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unix.Close(dirFD)) }()
	var info unix.Stat_t
	if err := unix.Fstat(dirFD, &info); err != nil {
		return err
	}
	if info.Uid != uint32(os.Geteuid()) || info.Mode&0o7777 != 0o700 {
		return fmt.Errorf("private append directory must be owned by the current user with mode 0700")
	}
	fd, err := unix.Openat(dirFD, filepath.Base(path), unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_APPEND|unix.O_CREAT|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), path)
	if err := unix.Fstat(fd, &info); err != nil {
		return errors.Join(err, file.Close())
	}
	if info.Uid != uint32(os.Geteuid()) || info.Mode&unix.S_IFMT != unix.S_IFREG {
		return errors.Join(fmt.Errorf("private append requires an owner-owned regular file"), file.Close())
	}
	if err := file.Chmod(0o600); err != nil {
		return errors.Join(err, file.Close())
	}
	return writeAndClose(file, record)
}

func writeAndClose(file io.WriteCloser, record []byte) error {
	n, err := file.Write(record)
	if err == nil && n != len(record) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, file.Close())
}
