// Package inputlimit bounds local artifact reads before decoding or allocation.
package inputlimit

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

// RequestBytes and ResponseBytes also define the default prover HTTP limits.
const (
	RequestBytes  int64 = 8 << 20
	ResponseBytes int64 = 1 << 20
)

// ReadFile accepts only regular files and rejects size changes during the read.
// O_NONBLOCK ensures that a FIFO cannot stall before the descriptor is checked.
func ReadFile(path string, limit int64) (contents []byte, err error) {
	if limit < 0 || limit == math.MaxInt64 {
		return nil, fmt.Errorf("invalid file size limit")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("input must be a regular file")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("input exceeds size limit of %d bytes", limit)
	}
	contents, err = io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(contents)) > limit {
		return nil, fmt.Errorf("input exceeds size limit of %d bytes", limit)
	}
	after, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if int64(len(contents)) != info.Size() || after.Size() != info.Size() {
		return nil, fmt.Errorf("input size changed while reading")
	}
	return contents, nil
}
