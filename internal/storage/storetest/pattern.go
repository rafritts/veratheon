package storetest

import (
	"crypto/sha256"
	"io"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// pattern is an io.ReadSeeker over size bytes computed from their offset, so
// a large object can be uploaded and checked without ever existing in memory.
type pattern struct {
	size, off int64
	seed      byte
}

func newPattern(size int64, seed byte) *pattern { return &pattern{size: size, seed: seed} }

func (p *pattern) at(i int64) byte {
	x := uint64(i)*0x9E3779B97F4A7C15 + uint64(p.seed)
	return byte(x>>56) ^ byte(x>>29)
}

func (p *pattern) Read(b []byte) (int, error) {
	if p.off >= p.size {
		return 0, io.EOF
	}
	n := int64(len(b))
	if rest := p.size - p.off; n > rest {
		n = rest
	}
	for i := range n {
		b[i] = p.at(p.off + i)
	}
	p.off += n
	return int(n), nil
}

func (p *pattern) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = p.off + offset
	case io.SeekEnd:
		abs = p.size + offset
	}
	if abs < 0 {
		return 0, obs.E(obs.BadRequest, "pattern: negative position", nil)
	}
	p.off = abs
	return abs, nil
}

// sum is the SHA-256 of the whole pattern.
func (p *pattern) sum() [32]byte {
	h := sha256.New()
	_, _ = io.Copy(h, newPattern(p.size, p.seed))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// hashWriter counts and hashes what is written to it.
type hashWriter struct {
	h interface {
		io.Writer
		Sum([]byte) []byte
	}
	n int64
}

func newHashWriter() *hashWriter { return &hashWriter{h: sha256.New()} }

func (w *hashWriter) Write(b []byte) (int, error) {
	w.n += int64(len(b))
	return w.h.Write(b)
}

func (w *hashWriter) sum() [32]byte {
	var out [32]byte
	copy(out[:], w.h.Sum(nil))
	return out
}
