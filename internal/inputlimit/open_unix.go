//go:build unix

package inputlimit

import (
	"os"

	"golang.org/x/sys/unix"
)

func openFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
