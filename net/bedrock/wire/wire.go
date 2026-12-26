// Package wire encodes and decodes the field types of Bedrock packets:
// little-endian numbers, variable-length integers, strings and the small
// composite types built from them. A Writer appends to a slice without
// allocating; a Reader keeps the first error instead of panicking, and
// bounds what a hostile peer can make it allocate.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"unsafe"
)

// Writer appends encoded fields to B.
type Writer struct {
	B []byte
}

func (w *Writer) Bool(v bool) {
	if v {
		w.B = append(w.B, 1)
	} else {
		w.B = append(w.B, 0)
	}
}

func (w *Writer) Uint8(v uint8)   { w.B = append(w.B, v) }
func (w *Writer) Int8(v int8)     { w.B = append(w.B, byte(v)) }
func (w *Writer) Uint16(v uint16) { w.B = binary.LittleEndian.AppendUint16(w.B, v) }
func (w *Writer) Int16(v int16)   { w.B = binary.LittleEndian.AppendUint16(w.B, uint16(v)) }
func (w *Writer) Uint32(v uint32) { w.B = binary.LittleEndian.AppendUint32(w.B, v) }
func (w *Writer) Int32(v int32)   { w.B = binary.LittleEndian.AppendUint32(w.B, uint32(v)) }
func (w *Writer) Uint64(v uint64) { w.B = binary.LittleEndian.AppendUint64(w.B, v) }
func (w *Writer) Int64(v int64)   { w.B = binary.LittleEndian.AppendUint64(w.B, uint64(v)) }

// Int32BE writes a big-endian int32, as a few login packets carry.
func (w *Writer) Int32BE(v int32) { w.B = binary.BigEndian.AppendUint32(w.B, uint32(v)) }

func (w *Writer) Float32(v float32) { w.Uint32(math.Float32bits(v)) }
func (w *Writer) Float64(v float64) { w.Uint64(math.Float64bits(v)) }

// Varuint32 and Varuint64 write unsigned variable-length integers, seven
// bits a byte.
func (w *Writer) Varuint32(v uint32) {
	if v < 0x80 {
		w.B = append(w.B, byte(v))
		return
	}
	if v < 0x4000 {
		w.B = append(w.B, byte(v)|0x80, byte(v>>7))
		return
	}
	w.B = binary.AppendUvarint(w.B, uint64(v))
}

func (w *Writer) Varuint64(v uint64) {
	if v < 0x80 {
		w.B = append(w.B, byte(v))
		return
	}
	if v < 0x4000 {
		w.B = append(w.B, byte(v)|0x80, byte(v>>7))
		return
	}
	w.B = binary.AppendUvarint(w.B, v)
}

// Varint32 and Varint64 write signed variable-length integers, zigzag
// encoded.
func (w *Writer) Varint32(v int32) { w.Varuint32(uint32(v)<<1 ^ uint32(v>>31)) }
func (w *Writer) Varint64(v int64) { w.Varuint64(uint64(v)<<1 ^ uint64(v>>63)) }

// String writes a string prefixed with its length as a varuint32.
func (w *Writer) String(v string) {
	w.Varuint32(uint32(len(v)))
	w.B = append(w.B, v...)
}

// ByteSlice writes bytes prefixed with their length as a varuint32.
func (w *Writer) ByteSlice(v []byte) {
	w.Varuint32(uint32(len(v)))
	w.B = append(w.B, v...)
}

// Bytes writes bytes as they are, as the last field of a packet.
func (w *Writer) Bytes(v []byte) { w.B = append(w.B, v...) }

// ByteFloat writes an angle in degrees as a byte, 256 steps a turn. The
// angle wraps around through an int, so that a negative one wraps on every
// platform, where a float converted to a byte straight saturates on some.
func (w *Writer) ByteFloat(v float32) { w.B = append(w.B, byte(int64(v/(360.0/256.0)))) }

// UUID writes a UUID as two little-endian halves, the most significant
// first.
func (w *Writer) UUID(v [16]byte) {
	w.B = append(w.B,
		v[7], v[6], v[5], v[4], v[3], v[2], v[1], v[0],
		v[15], v[14], v[13], v[12], v[11], v[10], v[9], v[8],
	)
}

// Errors of a Reader.
var (
	ErrShort    = errors.New("wire: data ends inside a field")
	ErrVarint   = errors.New("wire: malformed variable-length integer")
	ErrTooLong  = errors.New("wire: length over its limit")
	ErrTooLarge = errors.New("wire: value over its limit")
	ErrDepth    = errors.New("wire: values nested too deep")
	ErrAlloc    = errors.New("wire: values over the memory they may take")
)

// MaxDepth bounds the nesting of values that hold values of their own
// type.
const MaxDepth = 64

// DefaultMaxString bounds a string or byte slice read without a bound of
// its own.
const DefaultMaxString = 1 << 20

// Reader decodes fields from a slice. After the first error every read
// returns a zero value and Err returns that error.
type Reader struct {
	b     []byte
	off   int
	err   error
	depth int
	// MaxString bounds the strings and byte slices read; zero means
	// DefaultMaxString.
	MaxString int
	// MaxList bounds the elements of a list read; zero leaves a list
	// bound only by the bytes left, a byte at least an element. A server
	// sets it for what clients send, whose lists are short.
	MaxList int
	// MaxAlloc bounds the bytes of memory the values read take past the
	// data of the Reader, as the decoders charge them with Alloc; zero
	// leaves them unbound. A byte sent may take dozens to hold, as an empty
	// NBT compound does, so a server sets it for what clients send.
	MaxAlloc int
	alloc    int
}

// NewReader returns a Reader of b.
func NewReader(b []byte) *Reader { return &Reader{b: b} }

// Err returns the first error of the reads.
func (r *Reader) Err() error { return r.err }

// Len returns the bytes left.
func (r *Reader) Len() int { return len(r.b) - r.off }

// Fail records err as the error of the Reader if it has none.
func (r *Reader) Fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// Nest notes the start of a value that may hold values of its own type,
// and reports false, failing, past MaxDepth. Unnest notes its end.
func (r *Reader) Nest() bool {
	r.depth++
	if r.depth > MaxDepth {
		r.Fail(ErrDepth)
		return false
	}
	return true
}

// Unnest notes the end of a value Nest noted.
func (r *Reader) Unnest() { r.depth-- }

// Alloc charges n bytes of memory a value read takes to MaxAlloc, and
// reports false, failing, past it or after an error.
func (r *Reader) Alloc(n int) bool {
	if r.err != nil {
		return false
	}
	if n < 0 {
		r.Fail(ErrAlloc)
		return false
	}
	if r.MaxAlloc > 0 && n > r.MaxAlloc-r.alloc {
		r.Fail(ErrAlloc)
		return false
	}
	r.alloc += n
	return true
}

// Allocated returns the bytes of memory charged with Alloc so far.
func (r *Reader) Allocated() int { return r.alloc }

// Sub returns a Reader of b, bytes read from r that hold values of their
// own, with the limits of r and what is left of its budget. r is not read
// until Join takes back what the Reader charged and its error.
func (r *Reader) Sub(b []byte) *Reader {
	return &Reader{b: b, depth: r.depth, MaxString: r.MaxString, MaxList: r.MaxList, MaxAlloc: r.MaxAlloc, alloc: r.alloc}
}

// Join takes back into r what a Reader of Sub charged and its error.
func (r *Reader) Join(d *Reader) {
	r.alloc = d.alloc
	if d.err != nil {
		r.Fail(d.err)
	}
}

// Failf records a formatted error.
func (r *Reader) Failf(format string, args ...any) { r.Fail(fmt.Errorf(format, args...)) }

// maxQuote bounds the bytes of a value Quote quotes.
const maxQuote = 64

// Quote quotes a string a peer sent, as %q does, cut to its first 64 bytes:
// an error naming it stays short, where quoting a string of megabytes
// built one four times as long.
func Quote(s string) string {
	if len(s) <= maxQuote {
		return strconv.Quote(s)
	}
	return strconv.Quote(s[:maxQuote]) + "..."
}

func (r *Reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b)-r.off {
		r.err = ErrShort
		return nil
	}
	b := r.b[r.off : r.off+n : r.off+n]
	r.off += n
	return b
}

func (r *Reader) Bool() bool { return r.Uint8() != 0 }

func (r *Reader) Uint8() uint8 {
	if r.err == nil && r.off < len(r.b) {
		v := r.b[r.off]
		r.off++
		return v
	}
	r.Fail(ErrShort)
	return 0
}

func (r *Reader) Int8() int8 { return int8(r.Uint8()) }

func (r *Reader) Uint16() uint16 {
	if r.err == nil && len(r.b)-r.off >= 2 {
		v := binary.LittleEndian.Uint16(r.b[r.off:])
		r.off += 2
		return v
	}
	r.Fail(ErrShort)
	return 0
}

func (r *Reader) Int16() int16 { return int16(r.Uint16()) }

func (r *Reader) Uint32() uint32 {
	if r.err == nil && len(r.b)-r.off >= 4 {
		v := binary.LittleEndian.Uint32(r.b[r.off:])
		r.off += 4
		return v
	}
	r.Fail(ErrShort)
	return 0
}

func (r *Reader) Int32() int32 { return int32(r.Uint32()) }

func (r *Reader) Int32BE() int32 {
	if r.err == nil && len(r.b)-r.off >= 4 {
		v := int32(binary.BigEndian.Uint32(r.b[r.off:]))
		r.off += 4
		return v
	}
	r.Fail(ErrShort)
	return 0
}

func (r *Reader) Uint64() uint64 {
	if r.err == nil && len(r.b)-r.off >= 8 {
		v := binary.LittleEndian.Uint64(r.b[r.off:])
		r.off += 8
		return v
	}
	r.Fail(ErrShort)
	return 0
}

func (r *Reader) Int64() int64       { return int64(r.Uint64()) }
func (r *Reader) Float32() float32   { return math.Float32frombits(r.Uint32()) }
func (r *Reader) Float64() float64   { return math.Float64frombits(r.Uint64()) }
func (r *Reader) ByteFloat() float32 { return float32(r.Uint8()) * (360.0 / 256.0) }

// uvarint reads a varint of at most max bytes.
func (r *Reader) uvarint(max int) uint64 {
	if r.err != nil {
		return 0
	}
	b := r.b[r.off:]
	var v uint64
	for i := range max {
		if i >= len(b) {
			r.off += i
			r.err = ErrShort
			return 0
		}
		c := b[i]
		v |= uint64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			r.off += i + 1
			return v
		}
	}
	r.off += max
	r.err = ErrVarint
	return 0
}

func (r *Reader) Varuint32() uint32 {
	if r.err == nil && r.off < len(r.b) {
		if b0 := r.b[r.off]; b0 < 0x80 {
			r.off++
			return uint32(b0)
		} else if r.off+1 < len(r.b) {
			if b1 := r.b[r.off+1]; b1 < 0x80 {
				r.off += 2
				return uint32(b0&0x7f) | uint32(b1)<<7
			}
		}
	}
	v := r.uvarint(5)
	if v > math.MaxUint32 {
		r.Fail(ErrVarint)
		return 0
	}
	return uint32(v)
}

func (r *Reader) Varuint64() uint64 {
	if r.err == nil && r.off < len(r.b) {
		if b0 := r.b[r.off]; b0 < 0x80 {
			r.off++
			return uint64(b0)
		} else if r.off+1 < len(r.b) {
			if b1 := r.b[r.off+1]; b1 < 0x80 {
				r.off += 2
				return uint64(b0&0x7f) | uint64(b1)<<7
			}
		}
	}
	return r.uvarint(10)
}

func (r *Reader) Varint32() int32 {
	u := r.Varuint32()
	return int32(u>>1) ^ -int32(u&1)
}

func (r *Reader) Varint64() int64 {
	u := r.Varuint64()
	return int64(u>>1) ^ -int64(u&1)
}

// length reads the varuint32 length of a string or byte slice.
func (r *Reader) length() int {
	n := int(r.Varuint32())
	max := r.MaxString
	if max == 0 {
		max = DefaultMaxString
	}
	if n > max {
		r.Fail(ErrTooLong)
		return 0
	}
	return n
}

func (r *Reader) String() string { return string(r.take(r.length())) }

// ByteSlice reads a byte slice that shares the data of the Reader.
func (r *Reader) ByteSlice() []byte { return r.take(r.length()) }

// Bytes reads the bytes left, sharing the data of the Reader.
func (r *Reader) Bytes() []byte { return r.take(r.Len()) }

// Next reads n bytes, sharing the data of the Reader.
func (r *Reader) Next(n int) []byte { return r.take(n) }

func (r *Reader) UUID() (v [16]byte) {
	if r.err != nil || len(r.b)-r.off < 16 {
		r.Fail(ErrShort)
		return v
	}
	b := r.b[r.off : r.off+16]
	r.off += 16
	v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7] = b[7], b[6], b[5], b[4], b[3], b[2], b[1], b[0]
	v[8], v[9], v[10], v[11], v[12], v[13], v[14], v[15] = b[15], b[14], b[13], b[12], b[11], b[10], b[9], b[8]
	return v
}

// Count reads the varuint32 length of a list and checks it against max,
// MaxList and the bytes left, a byte at least an element.
func (r *Reader) Count(max int) int {
	n := r.Varuint32()
	if r.err != nil {
		return 0
	}
	if int64(n) > int64(max) {
		r.Fail(ErrTooLarge)
		return 0
	}
	if !r.List(int(n)) {
		return 0
	}
	return int(n)
}

// Slice returns a slice for a list of n elements whose length was read
// before, checked as List checks it, with the memory it takes charged to
// MaxAlloc: lists in lists, each within MaxList, may hold many times their
// bytes. It returns nil, failing r, for a list that does not fit.
func Slice[T any](r *Reader, n int) []T {
	var v T
	if !r.List(n) {
		return nil
	}
	size := int(unsafe.Sizeof(v))
	if size > 0 && n > math.MaxInt/size {
		r.Fail(ErrAlloc)
		return nil
	}
	if !r.Alloc(n * size) {
		return nil
	}
	return make([]T, n)
}

// List checks the length of a list read before against MaxList and the
// bytes left, a byte at least an element, and reports whether the list
// fits, failing otherwise.
func (r *Reader) List(n int) bool {
	switch {
	case n < 0 || n > r.Len():
		r.Fail(ErrShort)
	case r.MaxList > 0 && n > r.MaxList:
		r.Fail(ErrTooLarge)
	default:
		return true
	}
	return false
}
