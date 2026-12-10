// Package javadata provides authoritative Minecraft: Java Edition 26.1.2, 26.2,
// and 26.3 (protocols 775, 776, 777) block-state, registry,
// synchronized-registry, tag, and lossless fallback tables embedded from
// Mojang's official data.
package javadata

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

//go:embed data/v*/*.bin.gz data/v*/*.json
var dataFS embed.FS

func readGzipAsset(name, magic string) (*binReader, error) {
	compressed, err := dataFS.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("read embedded %s: %w", name, err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("open gzip %s: %w", name, err)
	}
	defer gr.Close()
	raw, err := io.ReadAll(gr)
	if err != nil {
		return nil, fmt.Errorf("decompress %s: %w", name, err)
	}
	if !bytes.HasPrefix(raw, []byte(magic)) {
		return nil, fmt.Errorf("%s: invalid magic header", name)
	}
	return &binReader{data: raw[len(magic):]}, nil
}

type binReader struct {
	data []byte
	pos  int
}

func (r *binReader) uvarint() (int, error) {
	v, n := binary.Uvarint(r.data[r.pos:])
	if n <= 0 {
		return 0, fmt.Errorf("corrupt uvarint at offset %d", r.pos)
	}
	r.pos += n
	return int(v), nil
}

func (r *binReader) str() (string, error) {
	n, err := r.uvarint()
	if err != nil {
		return "", err
	}
	if r.pos+n > len(r.data) {
		return "", io.ErrUnexpectedEOF
	}
	s := string(r.data[r.pos : r.pos+n])
	r.pos += n
	return s, nil
}

func (r *binReader) byte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	b := r.data[r.pos]
	r.pos++
	return b, nil
}

func (r *binReader) bytes() ([]byte, error) {
	n, err := r.uvarint()
	if err != nil {
		return nil, err
	}
	if r.pos+n > len(r.data) {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]byte, n)
	copy(out, r.data[r.pos:r.pos+n])
	r.pos += n
	return out, nil
}

func normalizeID(raw string) string {
	if raw == "" || strings.Contains(raw, ":") {
		return raw
	}
	return "minecraft:" + raw
}
