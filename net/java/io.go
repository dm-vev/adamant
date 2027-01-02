package java

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/nbt"
)

const (
	tagEnd      byte = 0x00
	tagCompound byte = 0x0a
	// maxNetworkNBTElements bounds decoded NBT tags and list elements per value
	// to stop heap amplification from lists of empty compounds.
	maxNetworkNBTElements = 65536
)

// Position is a packed block coordinate (26-bit signed X, 12-bit signed Y,
// 26-bit signed Z) as encoded in Minecraft: Java Edition packets.
type Position struct {
	X, Y, Z int32
}

// Pack encodes p into the 64-bit wire layout: X(26) | Z(26) | Y(12).
func (p Position) Pack() int64 {
	return (int64(p.X)&0x3FFFFFF)<<38 | (int64(p.Z)&0x3FFFFFF)<<12 | (int64(p.Y) & 0xFFF)
}

// UnpackPosition decodes a 64-bit packed block position into a Position.
func UnpackPosition(v int64) Position {
	return Position{
		X: int32(v >> 38),
		Y: int32((v << 52) >> 52),
		Z: int32((v << 26) >> 38),
	}
}

// PackAngle packs an angle in degrees into a single wire byte (1/256 turn).
func PackAngle(deg float32) byte {
	return byte(int64(math.Floor(float64(deg) * 256.0 / 360.0)))
}

// UnpackAngle unpacks a wire angle byte (1/256 turn) into degrees in [0, 360).
func UnpackAngle(b byte) float32 {
	return float32(b) * (360.0 / 256.0)
}

// Optional is a value that may be absent: a bool precedes it on the wire.
type Optional[T any] struct {
	Set bool
	Val T
}

// Some returns an Optional holding v.
func Some[T any](v T) Optional[T] { return Optional[T]{Set: true, Val: v} }

// None returns an unset Optional.
func None[T any]() Optional[T] { return Optional[T]{} }

// Value returns the value of the Optional and whether it is set.
func (o Optional[T]) Value() (T, bool) { return o.Val, o.Set }

// WriteOptional writes a boolean presence flag followed by the encoded value
// when opt.Set is true.
func WriteOptional[T any](w *Writer, opt Optional[T], encode func(*Writer, T)) {
	w.Bool(opt.Set)
	if opt.Set {
		encode(w, opt.Val)
	}
}

// ReadOptional reads a boolean presence flag and, when true, decodes the value.
func ReadOptional[T any](r *Reader, decode func(*Reader) T) Optional[T] {
	if !r.Bool() || r.Err() != nil {
		return Optional[T]{}
	}
	return Optional[T]{Set: true, Val: decode(r)}
}

// WriteSlice writes a VarInt count followed by each encoded element.
func WriteSlice[T any](w *Writer, s []T, encode func(*Writer, T)) {
	w.VarInt(int32(len(s)))
	for i := range s {
		encode(w, s[i])
	}
}

// ReadSlice reads a VarInt count bounded by max and decodes that many elements.
func ReadSlice[T any](r *Reader, max int, decode func(*Reader) T) []T {
	n := r.Count(max)
	if r.Err() != nil || n == 0 {
		return nil
	}
	out := make([]T, 0, min(n, 256))
	for range n {
		out = append(out, decode(r))
		if r.Err() != nil {
			return nil
		}
	}
	return out
}

// Writer appends big-endian Java Edition protocol fields to B.
type Writer struct {
	B   []byte
	err error
}

// NewWriter returns an empty Writer.
func NewWriter() *Writer { return &Writer{} }

// Len returns the number of written bytes in B.
func (w *Writer) Len() int { return len(w.B) }

// Reset clears B and any recorded error while keeping the backing capacity.
func (w *Writer) Reset() {
	w.B = w.B[:0]
	w.err = nil
}

// Err returns the first error encountered during writing, if any.
func (w *Writer) Err() error { return w.err }

// Fail records err on w if no error has been recorded yet.
func (w *Writer) Fail(err error) {
	if w.err == nil && err != nil {
		w.err = err
	}
}

// Bool writes a boolean as 0x01 or 0x00.
func (w *Writer) Bool(v bool) {
	if v {
		w.B = append(w.B, 1)
	} else {
		w.B = append(w.B, 0)
	}
}

// Byte writes an unsigned byte.
func (w *Writer) Byte(v byte) { w.B = append(w.B, v) }

// Int8 writes a signed byte.
func (w *Writer) Int8(v int8) { w.B = append(w.B, byte(v)) }

// Int16 writes a big-endian signed 16-bit integer.
func (w *Writer) Int16(v int16) { w.B = binary.BigEndian.AppendUint16(w.B, uint16(v)) }

// Uint16 writes a big-endian unsigned 16-bit integer.
func (w *Writer) Uint16(v uint16) { w.B = binary.BigEndian.AppendUint16(w.B, v) }

// Int32 writes a big-endian signed 32-bit integer.
func (w *Writer) Int32(v int32) { w.B = binary.BigEndian.AppendUint32(w.B, uint32(v)) }

// Uint32 writes a big-endian unsigned 32-bit integer.
func (w *Writer) Uint32(v uint32) { w.B = binary.BigEndian.AppendUint32(w.B, v) }

// Int64 writes a big-endian signed 64-bit integer.
func (w *Writer) Int64(v int64) { w.B = binary.BigEndian.AppendUint64(w.B, uint64(v)) }

// Uint64 writes a big-endian unsigned 64-bit integer.
func (w *Writer) Uint64(v uint64) { w.B = binary.BigEndian.AppendUint64(w.B, v) }

// Float32 writes a big-endian IEEE-754 32-bit float.
func (w *Writer) Float32(v float32) { w.Uint32(math.Float32bits(v)) }

// Float64 writes a big-endian IEEE-754 64-bit float.
func (w *Writer) Float64(v float64) { w.Uint64(math.Float64bits(v)) }

// VarInt writes a 32-bit unsigned-LEB128 VarInt.
func (w *Writer) VarInt(v int32) { w.B = appendVarInt(w.B, v) }

// VarLong writes a 64-bit unsigned-LEB128 VarLong.
func (w *Writer) VarLong(v int64) { w.B = AppendVarLong(w.B, v) }

// String writes a VarInt-prefixed UTF-8 string.
func (w *Writer) String(v string) { w.B = AppendString(w.B, v) }

// Bytes appends raw bytes without a length prefix.
func (w *Writer) Bytes(v []byte) { w.B = append(w.B, v...) }

// ByteArray writes a VarInt length followed by raw bytes.
func (w *Writer) ByteArray(v []byte) {
	w.VarInt(int32(len(v)))
	w.B = append(w.B, v...)
}

// BitSet writes a VarInt word count followed by big-endian int64 words.
func (w *Writer) BitSet(v []int64) {
	w.VarInt(int32(len(v)))
	for _, word := range v {
		w.Int64(word)
	}
}

// ByteBitSet writes a BitSet encoded with Mojang ByteBufCodecs.BIT_SET:
// a VarInt byte length followed by trimmed little-endian bytes (BitSet.toByteArray).
func (w *Writer) ByteBitSet(v []int64) {
	if len(v) == 0 {
		w.ByteArray(nil)
		return
	}
	var stack [64]byte
	var raw []byte
	if len(v) <= len(stack)/8 {
		raw = stack[:0]
	} else {
		raw = make([]byte, 0, len(v)*8)
	}
	for _, word := range v {
		raw = binary.LittleEndian.AppendUint64(raw, uint64(word))
	}
	for len(raw) > 0 && raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	w.ByteArray(raw)
}

// FixedBitSet writes ceil(bits/8) raw bytes, zero-padding or truncating v.
func (w *Writer) FixedBitSet(bits int, v []byte) {
	if bits <= 0 {
		return
	}
	n := (bits + 7) / 8
	if len(v) >= n {
		w.B = append(w.B, v[:n]...)
		return
	}
	w.B = append(w.B, v...)
	for i := len(v); i < n; i++ {
		w.B = append(w.B, 0)
	}
}

// UUID writes a 16-byte big-endian UUID.
func (w *Writer) UUID(v [16]byte) { w.B = append(w.B, v[:]...) }

// Position writes a packed 64-bit block position.
func (w *Writer) Position(p Position) { w.Int64(p.Pack()) }

// Angle writes an angle in degrees packed as a single byte (1/256 turn).
func (w *Writer) Angle(deg float32) { w.Byte(PackAngle(deg)) }

// RawNetworkNBT holds pre-encoded Java Edition nameless-root network NBT bytes.
// When passed to Writer.NetworkNBT, its bytes are appended verbatim without re-encoding.
type RawNetworkNBT []byte

// NetworkNBT encodes v using Java Edition's nameless-root network NBT format.
// A nil value is encoded as TAG_End (0x00). RawNetworkNBT values are copied verbatim.
func (w *Writer) NetworkNBT(v any) error {
	if v == nil {
		w.B = append(w.B, tagEnd)
		return nil
	}
	if raw, ok := v.(RawNetworkNBT); ok {
		if len(raw) == 0 {
			w.B = append(w.B, tagEnd)
			return nil
		}
		w.B = append(w.B, raw...)
		return nil
	}
	b, err := nbt.MarshalEncoding(v, nbt.NetworkBigEndian)
	if err != nil {
		w.Fail(err)
		return err
	}
	if len(b) == 0 {
		w.Fail(errors.New("java: empty NBT output"))
		return w.err
	}
	// net/nbt omits the root tag name for TAG_Compound in NetworkBigEndian,
	// whereas Java 1.20.2+ NbtIo.writeAnyTag omits it for all root tags.
	if b[0] != tagCompound && b[0] != tagEnd && len(b) >= 3 && b[1] == 0 && b[2] == 0 {
		w.B = append(w.B, b[0])
		w.B = append(w.B, b[3:]...)
		return nil
	}
	w.B = append(w.B, b...)
	return nil
}

// AppendString appends a string with its VarInt length.
func AppendString(b []byte, s string) []byte {
	return append(appendVarInt(b, int32(len(s))), s...)
}

// AppendVarInt appends a VarInt.
func AppendVarInt(b []byte, v int32) []byte { return appendVarInt(b, v) }

// AppendVarLong appends a 64-bit VarLong.
func AppendVarLong(b []byte, v int64) []byte {
	u := uint64(v)
	for u >= 0x80 {
		b = append(b, byte(u)|0x80)
		u >>= 7
	}
	return append(b, byte(u))
}

// Reader reads the fields of a packet, failing softly: the first error
// sticks and later reads return zero values.
type Reader struct {
	b         []byte
	err       error
	nbtBudget *int
}

// NewReader returns a Reader of the fields of a packet.
func NewReader(b []byte) *Reader { return &Reader{b: b} }

// SetMaxNBTElements caps the total network NBT tags and list elements decoded
// by r and any readers derived from r via SubReader.
func (r *Reader) SetMaxNBTElements(limit int) {
	if limit <= 0 {
		return
	}
	rem := limit
	r.nbtBudget = &rem
}

func (r *Reader) ensureNBTBudget() *int {
	if r.nbtBudget == nil {
		rem := maxNetworkNBTElements
		r.nbtBudget = &rem
	}
	return r.nbtBudget
}

// SubReader returns a Reader over b that shares r's remaining network NBT
// element budget so nested delimited components cannot multiply the limit.
func (r *Reader) SubReader(b []byte) *Reader {
	return &Reader{b: b, nbtBudget: r.ensureNBTBudget()}
}

// Err returns the first error of the reads.
func (r *Reader) Err() error { return r.err }

// Len returns the bytes left.
func (r *Reader) Len() int { return len(r.b) }

// Fail records err on r if it has none yet and clears remaining data.
func (r *Reader) Fail(err error) {
	if r.err == nil && err != nil {
		r.err = err
	}
	r.b = nil
}

// Failf records a formatted error on r if it has none yet.
func (r *Reader) Failf(format string, args ...any) { r.Fail(fmt.Errorf(format, args...)) }

func (r *Reader) fail() { r.Fail(errFrame) }

func (r *Reader) take(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.fail()
		return nil
	}
	b := r.b[:n:n]
	r.b = r.b[n:]
	return b
}

// Bool reads a boolean byte (true if non-zero).
func (r *Reader) Bool() bool { return r.Byte() != 0 }

// Byte reads an unsigned byte.
func (r *Reader) Byte() byte {
	if r.err != nil || len(r.b) == 0 {
		r.fail()
		return 0
	}
	v := r.b[0]
	r.b = r.b[1:]
	return v
}

// Int8 reads a signed byte.
func (r *Reader) Int8() int8 { return int8(r.Byte()) }

// Uint16 reads a big-endian unsigned short.
func (r *Reader) Uint16() uint16 {
	b := r.take(2)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint16(b)
}

// Int16 reads a big-endian signed short.
func (r *Reader) Int16() int16 { return int16(r.Uint16()) }

// Uint32 reads a big-endian unsigned 32-bit integer.
func (r *Reader) Uint32() uint32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}

// Int32 reads a big-endian signed 32-bit integer.
func (r *Reader) Int32() int32 { return int32(r.Uint32()) }

// Uint64 reads a big-endian unsigned 64-bit integer.
func (r *Reader) Uint64() uint64 {
	b := r.take(8)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}

// Int64 reads a big-endian long.
func (r *Reader) Int64() int64 { return int64(r.Uint64()) }

// Float32 reads a big-endian IEEE-754 32-bit float.
func (r *Reader) Float32() float32 { return math.Float32frombits(r.Uint32()) }

// Float64 reads a big-endian IEEE-754 64-bit float.
func (r *Reader) Float64() float64 { return math.Float64frombits(r.Uint64()) }

// VarInt reads a VarInt.
func (r *Reader) VarInt() int32 {
	var v uint32
	for i := range 5 {
		if len(r.b) == 0 {
			r.fail()
			return 0
		}
		c := r.b[0]
		r.b = r.b[1:]
		v |= uint32(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return int32(v)
		}
	}
	r.fail()
	return 0
}

// VarLong reads a 64-bit VarLong.
func (r *Reader) VarLong() int64 {
	var v uint64
	for i := range 10 {
		if len(r.b) == 0 {
			r.fail()
			return 0
		}
		c := r.b[0]
		r.b = r.b[1:]
		v |= uint64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return int64(v)
		}
	}
	r.fail()
	return 0
}

// String reads a string: a VarInt length in bytes, then UTF-8 bounded by
// 32767 UTF-16 code units.
func (r *Reader) String() string {
	n := r.VarInt()
	if n < 0 || n > maxString || int(n) > len(r.b) {
		r.fail()
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	if !utf8.ValidString(s) || utf16Len(s) > 32767 {
		r.fail()
		return ""
	}
	return s
}

// StringMax reads a UTF-8 string bounded by maxChars UTF-16 code units.
func (r *Reader) StringMax(maxChars int) string {
	if maxChars < 0 {
		r.fail()
		return ""
	}
	n := r.VarInt()
	maxBytes := int64(maxChars) * 3
	if n < 0 || int64(n) > maxBytes || int(n) > len(r.b) {
		r.fail()
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	if !utf8.ValidString(s) || utf16Len(s) > maxChars {
		r.fail()
		return ""
	}
	return s
}

func utf16Len(s string) int {
	n := 0
	for _, rn := range s {
		if rn > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// Bytes returns all remaining bytes in the packet.
func (r *Reader) Bytes() []byte { return r.take(len(r.b)) }

// Next reads n raw bytes from the packet.
func (r *Reader) Next(n int) []byte { return r.take(n) }

// Skip advances past n bytes without returning them.
func (r *Reader) Skip(n int) { _ = r.take(n) }

// ByteArray reads a VarInt-prefixed byte slice.
func (r *Reader) ByteArray() []byte {
	n := r.VarInt()
	if n < 0 || int(n) > len(r.b) {
		r.fail()
		return nil
	}
	return r.take(int(n))
}

// ByteArrayMax reads a VarInt-prefixed byte slice bounded by max bytes.
func (r *Reader) ByteArrayMax(max int) []byte {
	n := r.VarInt()
	if n < 0 || (max >= 0 && int(n) > max) || int(n) > len(r.b) {
		r.fail()
		return nil
	}
	return r.take(int(n))
}

// Count reads a VarInt list count bounded by max (if positive) and remaining bytes.
func (r *Reader) Count(max int) int {
	n := r.VarInt()
	if r.err != nil {
		return 0
	}
	if n < 0 || (max > 0 && int(n) > max) || int(n) > len(r.b) {
		r.fail()
		return 0
	}
	return int(n)
}

// BitSet reads a VarInt word count followed by big-endian int64 words.
func (r *Reader) BitSet() []int64 {
	n := r.VarInt()
	if r.err != nil {
		return nil
	}
	if n < 0 || int64(n)*8 > int64(len(r.b)) {
		r.fail()
		return nil
	}
	if n == 0 {
		return nil
	}
	out := make([]int64, n)
	for i := range out {
		out[i] = r.Int64()
	}
	return out
}

// ByteBitSet reads a BitSet encoded with Mojang ByteBufCodecs.BIT_SET
// (VarInt byte length + little-endian bytes, as BitSet.valueOf).
func (r *Reader) ByteBitSet() []int64 {
	raw := r.ByteArray()
	if r.err != nil {
		return nil
	}
	for len(raw) > 0 && raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]int64, (len(raw)+7)/8)
	for i := range out {
		var word uint64
		base := i * 8
		for b := 0; b < 8 && base+b < len(raw); b++ {
			word |= uint64(raw[base+b]) << (b * 8)
		}
		out[i] = int64(word)
	}
	return out
}

// FixedBitSet reads ceil(bits/8) raw bytes.
func (r *Reader) FixedBitSet(bits int) []byte {
	if bits < 0 {
		r.fail()
		return nil
	}
	if bits == 0 {
		return r.take(0)
	}
	return r.take((bits + 7) / 8)
}

// UUID reads a UUID: two big-endian longs.
func (r *Reader) UUID() [16]byte {
	var u [16]byte
	b := r.take(16)
	if b == nil {
		return u
	}
	copy(u[:], b)
	return u
}

// Position reads a packed 64-bit block position.
func (r *Reader) Position() Position { return UnpackPosition(r.Int64()) }

// Angle reads a packed byte angle and returns degrees in [0, 360).
func (r *Reader) Angle() float32 { return UnpackAngle(r.Byte()) }

// NetworkNBT reads a network-encoded NBT value (returning nil on TAG_End).
func (r *Reader) NetworkNBT() any {
	var v any
	r.DecodeNetworkNBT(&v)
	if r.err != nil {
		return nil
	}
	return v
}

// DecodeNetworkNBT decodes a network-encoded NBT value into dst using nbt.NetworkBigEndian.
func (r *Reader) DecodeNetworkNBT(dst any) {
	if r.err != nil || len(r.b) == 0 {
		r.fail()
		return
	}
	budget := r.ensureNBTBudget()
	if *budget <= 0 {
		r.Fail(nbt.ErrMaxElements)
		return
	}
	used, err := countNetworkNBTElements(r.b, *budget)
	if err != nil {
		r.Fail(err)
		return
	}
	if r.b[0] == tagEnd || r.b[0] == tagCompound {
		br := bytes.NewReader(r.b)
		dec := nbt.NewDecoderWithEncoding(br, nbt.NetworkBigEndian)
		dec.AllowZero = true
		dec.MaxElements = *budget
		if err := dec.Decode(dst); err != nil {
			r.Fail(err)
			return
		}
		*budget -= used
		r.b = r.b[len(r.b)-br.Len():]
		return
	}
	nr := &nbtRootReader{data: r.b}
	dec := nbt.NewDecoderWithEncoding(nr, nbt.NetworkBigEndian)
	dec.AllowZero = true
	dec.MaxElements = *budget
	if err := dec.Decode(dst); err != nil {
		r.Fail(err)
		return
	}
	*budget -= used
	r.b = r.b[nr.pos:]
}

type nbtElementCounter struct {
	data  []byte
	pos   int
	used  int
	limit int
	depth int
}

// countNetworkNBTElements counts NBT tags and list elements in the single root
// network NBT value starting at data[0], stopping early with nbt.ErrMaxElements
// if the count exceeds limit.
func countNetworkNBTElements(data []byte, limit int) (int, error) {
	if len(data) == 0 {
		return 0, errFrame
	}
	if limit < 1 {
		return 0, nbt.ErrMaxElements
	}
	if data[0] == tagEnd {
		return 1, nil
	}
	c := nbtElementCounter{data: data, pos: 1, used: 1, limit: limit}
	if err := c.walkPayload(data[0]); err != nil {
		return 0, err
	}
	return c.used, nil
}

func (c *nbtElementCounter) charge(n int) error {
	if n < 0 || c.used > c.limit-n {
		return nbt.ErrMaxElements
	}
	c.used += n
	return nil
}

func (c *nbtElementCounter) skip(n int) error {
	if n < 0 || c.pos > len(c.data)-n {
		return errFrame
	}
	c.pos += n
	return nil
}

func (c *nbtElementCounter) readByte() (byte, error) {
	if c.pos >= len(c.data) {
		return 0, errFrame
	}
	b := c.data[c.pos]
	c.pos++
	return b, nil
}

func (c *nbtElementCounter) readInt32() (int32, error) {
	if c.pos > len(c.data)-4 {
		return 0, errFrame
	}
	v := int32(binary.BigEndian.Uint32(c.data[c.pos : c.pos+4]))
	c.pos += 4
	return v, nil
}

func (c *nbtElementCounter) skipString() error {
	if c.pos > len(c.data)-2 {
		return errFrame
	}
	n := int(binary.BigEndian.Uint16(c.data[c.pos : c.pos+2]))
	c.pos += 2
	return c.skip(n)
}

func (c *nbtElementCounter) walkPayload(tag byte) error {
	switch tag {
	case tagEnd:
		return nil
	case 0x01: // Byte
		return c.skip(1)
	case 0x02: // Short
		return c.skip(2)
	case 0x03, 0x05: // Int, Float
		return c.skip(4)
	case 0x04, 0x06: // Long, Double
		return c.skip(8)
	case 0x07: // ByteArray
		n, err := c.readInt32()
		if err != nil {
			return err
		}
		if n < 0 {
			return errFrame
		}
		if err := c.charge(int(n)); err != nil {
			return err
		}
		return c.skip(int(n))
	case 0x08: // String
		return c.skipString()
	case 0x0b: // IntArray
		n, err := c.readInt32()
		if err != nil {
			return err
		}
		if n < 0 {
			return errFrame
		}
		if err := c.charge(int(n)); err != nil {
			return err
		}
		return c.skip(int(n) * 4)
	case 0x0c: // LongArray
		n, err := c.readInt32()
		if err != nil {
			return err
		}
		if n < 0 {
			return errFrame
		}
		if err := c.charge(int(n)); err != nil {
			return err
		}
		return c.skip(int(n) * 8)
	case 0x09: // List
		return c.walkList()
	case tagCompound:
		return c.walkCompound()
	default:
		return errFrame
	}
}

func (c *nbtElementCounter) walkList() error {
	if c.depth >= 512 {
		return errFrame
	}
	c.depth++
	defer func() { c.depth-- }()
	elemTag, err := c.readByte()
	if err != nil {
		return err
	}
	n, err := c.readInt32()
	if err != nil {
		return err
	}
	if n < 0 || (elemTag == tagEnd && n > 0) {
		return errFrame
	}
	if err := c.charge(int(n)); err != nil {
		return err
	}
	for range n {
		if err := c.walkPayload(elemTag); err != nil {
			return err
		}
	}
	return nil
}

func (c *nbtElementCounter) walkCompound() error {
	if c.depth >= 512 {
		return errFrame
	}
	c.depth++
	defer func() { c.depth-- }()
	for {
		tag, err := c.readByte()
		if err != nil {
			return err
		}
		if err := c.charge(1); err != nil {
			return err
		}
		if tag == tagEnd {
			return nil
		}
		if err := c.skipString(); err != nil {
			return err
		}
		if err := c.walkPayload(tag); err != nil {
			return err
		}
	}
}

// nbtRootReader adapts Java 1.20.2+ nameless non-compound root tags to
// net/nbt.NetworkBigEndian, which expects an empty 2-byte root name on
// non-compound root tags.
type nbtRootReader struct {
	data  []byte
	pos   int
	synth int
}

func (nr *nbtRootReader) Len() int { return (len(nr.data) - nr.pos) + nr.synth }

func (nr *nbtRootReader) ReadByte() (byte, error) {
	if nr.pos == 0 {
		b := nr.data[0]
		nr.pos = 1
		nr.synth = 2
		return b, nil
	}
	if nr.synth > 0 {
		nr.synth--
		return 0, nil
	}
	if nr.pos >= len(nr.data) {
		return 0, io.EOF
	}
	b := nr.data[nr.pos]
	nr.pos++
	return b, nil
}

func (nr *nbtRootReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n := 0
	if nr.pos == 0 {
		p[0] = nr.data[0]
		nr.pos = 1
		nr.synth = 2
		n = 1
	}
	for n < len(p) && nr.synth > 0 {
		p[n] = 0
		nr.synth--
		n++
	}
	if n < len(p) {
		if nr.pos >= len(nr.data) {
			if n > 0 {
				return n, nil
			}
			return 0, io.EOF
		}
		k := copy(p[n:], nr.data[nr.pos:])
		nr.pos += k
		n += k
	}
	return n, nil
}
