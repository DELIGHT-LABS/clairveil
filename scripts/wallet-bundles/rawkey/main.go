// Command rawkey converts one verified Maroo proving key at wallet build time.
package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"

	g16 "github.com/consensys/gnark/backend/groth16/bn254"
)

func convert(in, out, expected string) error {
	data, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != expected {
		return fmt.Errorf("source proving key digest mismatch")
	}
	var pk g16.ProvingKey
	n, err := pk.ReadFrom(bytes.NewReader(data))
	if err != nil || n != int64(len(data)) {
		return fmt.Errorf("invalid source proving key")
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := pk.WriteRawTo(f)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(out)
		return fmt.Errorf("write raw key: %v (close: %v)", writeErr, closeErr)
	}
	return nil
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: rawkey SOURCE OUTPUT SOURCE_SHA256")
		os.Exit(2)
	}
	if err := convert(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
