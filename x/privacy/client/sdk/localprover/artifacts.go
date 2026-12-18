package localprover

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	g16 "github.com/consensys/gnark/backend/groth16/bn254"
	cs "github.com/consensys/gnark/constraint/bn254"
)

const (
	Deposit      = "deposit-audit-field-u128-v1"
	Transfer     = "joinsplit-2x2-audit-field-u128-v1"
	Withdraw     = "spend-audit-field-u128-v1"
	CircuitSetID = "privacy-note-v1-u128-audit-field-v1"
	manifest     = "privacy_zk_manifest.json"
)

//go:embed release.json
var pinsJSON []byte

type filePin struct {
	Size   int64
	SHA256 string
}

var pins = func() map[string]filePin {
	var files map[string]filePin
	if err := json.Unmarshal(pinsJSON, &files); err != nil {
		panic(err)
	}
	return files
}()

// ManifestHash identifies the pinned Maroo v0.11.1 development artifacts.
func ManifestHash() [32]byte {
	b, err := hex.DecodeString(pins[manifest].SHA256)
	if err != nil || len(b) != 32 {
		panic("invalid embedded manifest pin")
	}
	return [32]byte(b)
}

func stem(id string) (string, error) {
	switch id {
	case Deposit, Transfer, Withdraw:
		return "privacy_" + strings.ReplaceAll(id, "-", "_"), nil
	default:
		return "", errors.New("unsupported wallet circuit")
	}
}

// The first pass checks the whole file before any size from a gnark header
// can be used. Authenticate each block again before handing it to gnark so
// a changing filesystem cannot swap in different bytes on the second pass.
type blockReader struct {
	src       io.Reader
	hashes    [][32]byte
	remaining int64
	buf       []byte
	pending   []byte
}

func (r *blockReader) next() ([]byte, error) {
	if r.remaining == 0 {
		return nil, io.EOF
	}
	b := r.buf[:min(r.remaining, int64(len(r.buf)))]
	if _, err := io.ReadFull(r.src, b); err != nil {
		return nil, err
	}
	r.remaining -= int64(len(b))
	return b, nil
}

func (r *blockReader) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if len(r.pending) == 0 {
		block, err := r.next()
		if err != nil {
			return 0, err
		}
		if len(r.hashes) == 0 || sha256.Sum256(block) != r.hashes[0] {
			return 0, errors.New("artifact changed during load")
		}
		r.hashes = r.hashes[1:]
		r.pending = block
	}
	n := copy(dst, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func checkEOF(r io.Reader) error {
	var tail [1]byte
	if n, err := r.Read(tail[:]); n != 0 || err != io.EOF {
		return errors.New("invalid artifact length")
	}
	return nil
}

func readArtifact(files fs.FS, name string, target io.ReaderFrom) error {
	pin, ok := pins[name]
	if !ok || files == nil {
		return errors.New("unknown artifact or nil filesystem")
	}
	f, err := files.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != pin.Size {
		return fmt.Errorf("unexpected artifact size or type: %s", name)
	}
	r := blockReader{src: f, remaining: pin.Size, buf: make([]byte, min(pin.Size, 256<<10))}
	hash := sha256.New()
	for r.remaining > 0 {
		data, err := r.next()
		if err != nil {
			return err
		}
		hash.Write(data)
		r.hashes = append(r.hashes, sha256.Sum256(data))
	}
	if checkEOF(f) != nil || hex.EncodeToString(hash.Sum(nil)) != pin.SHA256 {
		return fmt.Errorf("artifact checksum mismatch: %s", name)
	}
	if target == nil {
		return nil
	}
	if seek, ok := f.(io.Seeker); ok {
		if _, err := seek.Seek(0, io.SeekStart); err != nil {
			return err
		}
	} else {
		second, err := files.Open(name)
		if err != nil {
			return err
		}
		defer second.Close()
		r.src = second
	}
	r.remaining = pin.Size
	n, err := target.ReadFrom(&r)
	if err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if n != pin.Size || r.remaining != 0 || len(r.pending) > 0 || checkEOF(r.src) != nil {
		return fmt.Errorf("incomplete artifact: %s", name)
	}
	return nil
}

// Load opens the raw bundle for one circuit. It never falls back to compressed keys.
func Load(dir, circuitID string) (*Prover, error) { return LoadFromFS(os.DirFS(dir), circuitID) }

// LoadFromFS reads a raw bundle from a re-openable or seekable wallet filesystem.
func LoadFromFS(files fs.FS, circuitID string) (*Prover, error) { return load(files, circuitID, true) }

// LoadCompressed opens the original point-compressed PK format.
func LoadCompressed(dir, circuitID string) (*Prover, error) {
	return LoadCompressedFromFS(os.DirFS(dir), circuitID)
}

// LoadCompressedFromFS opts in to point decompression on the device.
func LoadCompressedFromFS(files fs.FS, circuitID string) (*Prover, error) {
	return load(files, circuitID, false)
}

func load(files fs.FS, id string, raw bool) (*Prover, error) {
	v, err := LoadVerifierFromFS(files, id)
	if err != nil {
		return nil, err
	}
	base, _ := stem(id)
	p := &Prover{r1cs: new(cs.R1CS), pk: new(g16.ProvingKey), verifier: v}
	if err := readArtifact(files, base+"_r1cs.bin", p.r1cs); err != nil {
		return nil, err
	}
	canonical := base + "_pk.bin"
	name := canonical
	if raw {
		name = base + "_pk.raw.bin"
	}
	if err := readArtifact(files, name, p.pk); err != nil {
		return nil, err
	}
	if raw {
		h := sha256.New()
		n, err := p.pk.WriteTo(h)
		if err != nil || n != pins[canonical].Size || hex.EncodeToString(h.Sum(nil)) != pins[canonical].SHA256 {
			return nil, errors.New("raw key does not match official proving key")
		}
	}
	return p, nil
}

// LoadVerifier needs only the common bundle, with no R1CS or PK.
func LoadVerifier(dir, id string) (*Verifier, error) { return LoadVerifierFromFS(os.DirFS(dir), id) }

// LoadVerifierFromFS only loads the manifest and the requested VK.
func LoadVerifierFromFS(files fs.FS, id string) (*Verifier, error) {
	base, err := stem(id)
	if err != nil {
		return nil, err
	}
	if err := readArtifact(files, manifest, nil); err != nil {
		return nil, err
	}
	v := &Verifier{id: id, vk: new(g16.VerifyingKey)}
	if err := readArtifact(files, base+"_vk.bin", v.vk); err != nil {
		return nil, err
	}
	return v, nil
}
