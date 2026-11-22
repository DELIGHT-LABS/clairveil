//go:build !unix

package inputlimit

import "os"

func openFile(path string) (*os.File, error) {
	return os.Open(path)
}
