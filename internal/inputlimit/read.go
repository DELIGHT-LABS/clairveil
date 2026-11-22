// Package inputlimit bounds local artifact reads before decoding or allocation.
package inputlimit

import (
	"errors"
	"fmt"
	"io"
	"math"
)

// RequestBytes and ResponseBytes also define the default prover HTTP limits.
const (
	RequestBytes  int64 = 8 << 20
	ResponseBytes int64 = 1 << 20
)

// ReadFile accepts only regular files and rejects size changes during the read.
// On Unix, O_NONBLOCK prevents a FIFO from stalling before its type is checked.
func ReadFile(path string, limit int64) (contents []byte, err error) {
	if limit < 0 || limit == math.MaxInt64 {
		return nil, fmt.Errorf("invalid file size limit")
	}
	file, err := openFile(path)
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
	size := info.Size()
	if size < 0 || size > limit || size > math.MaxInt {
		return nil, fmt.Errorf("input exceeds size limit of %d bytes", limit)
	}
	contents = make([]byte, int(size))
	if _, err := io.ReadFull(file, contents); err == io.EOF || err == io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("input size changed while reading")
	} else if err != nil {
		return nil, err
	}
	var extra [1]byte
	if _, err := io.ReadFull(file, extra[:]); err == nil {
		return nil, fmt.Errorf("input size changed while reading")
	} else if err != io.EOF {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if after.Size() != size {
		return nil, fmt.Errorf("input size changed while reading")
	}
	return contents, nil
}
