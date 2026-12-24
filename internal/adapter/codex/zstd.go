package codex

import (
	"io"
	"os"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// zstdSuffix is what Codex appends to the name of a session file it compressed.
const zstdSuffix = ".zst"

// OtherName implements model.CompressedAdapter.
func (*Adapter) OtherName(path string) (string, bool) {
	if p, ok := strings.CutSuffix(path, zstdSuffix); ok {
		return p, true
	}
	return path + zstdSuffix, false
}

// uncompressed returns the plain content of r, read from the file at path, and
// a function that frees the decoder.
func uncompressed(path string, r io.Reader) (io.Reader, func(), error) {
	if !strings.HasSuffix(path, zstdSuffix) {
		return r, func() {}, nil
	}
	// One goroutine: several files are read at the same time already.
	d, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, nil, err
	}
	return d, d.Close, nil
}

// Open opens a session file for reading its uncompressed content. A file that
// is not compressed, or of another agent, is opened as it is and can seek.
func Open(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(path, zstdSuffix) {
		return f, nil
	}
	r, done, err := uncompressed(path, f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &logFile{Reader: r, close: func() error { done(); return f.Close() }}, nil
}

type logFile struct {
	io.Reader
	close func() error
}

func (l *logFile) Close() error { return l.close() }
