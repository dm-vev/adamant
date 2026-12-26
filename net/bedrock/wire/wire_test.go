package wire

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	var w Writer
	w.Bool(true)
	w.Uint8(200)
	w.Int8(-5)
	w.Uint16(65000)
	w.Int16(-30000)
	w.Uint32(4e9)
	w.Int32(math.MinInt32)
	w.Int32BE(2193)
	w.Uint64(math.MaxUint64)
	w.Int64(math.MinInt64)
	w.Float32(-1.5)
	w.Float64(math.Pi)
	w.Varuint32(math.MaxUint32)
	w.Varuint64(math.MaxUint64)
	w.Varint32(math.MinInt32)
	w.Varint32(-1)
	w.Varint64(math.MaxInt64)
	w.String("héllo")
	w.ByteSlice([]byte{1, 2, 3})
	w.ByteFloat(90)
	id := [16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	w.UUID(id)
	w.Bytes([]byte("rest"))

	r := NewReader(w.B)
	checks := []struct {
		got, want any
	}{
		{r.Bool(), true}, {r.Uint8(), uint8(200)}, {r.Int8(), int8(-5)}, {r.Uint16(), uint16(65000)},
		{r.Int16(), int16(-30000)}, {r.Uint32(), uint32(4e9)}, {r.Int32(), int32(math.MinInt32)},
		{r.Int32BE(), int32(2193)}, {r.Uint64(), uint64(math.MaxUint64)}, {r.Int64(), int64(math.MinInt64)},
		{r.Float32(), float32(-1.5)}, {r.Float64(), math.Pi}, {r.Varuint32(), uint32(math.MaxUint32)},
		{r.Varuint64(), uint64(math.MaxUint64)}, {r.Varint32(), int32(math.MinInt32)}, {r.Varint32(), int32(-1)},
		{r.Varint64(), int64(math.MaxInt64)}, {r.String(), "héllo"}, {string(r.ByteSlice()), "\x01\x02\x03"},
		{r.ByteFloat(), float32(90)}, {r.UUID(), id}, {string(r.Bytes()), "rest"},
	}
	for i, c := range checks {
		if c.got != c.want {
			t.Fatalf("field %d: %v, want %v", i, c.got, c.want)
		}
	}
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("err %v, %d bytes left", r.Err(), r.Len())
	}
}

// TestVarintBytes checks the encodings against known bytes: the zigzag of
// -1 is 1, of 1 is 2, and 300 takes two bytes.
func TestVarintBytes(t *testing.T) {
	for _, tc := range []struct {
		write func(*Writer)
		want  []byte
	}{
		{func(w *Writer) { w.Varint32(-1) }, []byte{1}},
		{func(w *Writer) { w.Varint32(1) }, []byte{2}},
		{func(w *Writer) { w.Varuint32(300) }, []byte{0xac, 0x02}},
		{func(w *Writer) { w.Varuint32(math.MaxUint32) }, []byte{0xff, 0xff, 0xff, 0xff, 0x0f}},
		{func(w *Writer) { w.UUID([16]byte{15: 1}) }, []byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}},
	} {
		var w Writer
		tc.write(&w)
		if !bytes.Equal(w.B, tc.want) {
			t.Fatalf("% x, want % x", w.B, tc.want)
		}
	}
	u32s := []uint32{0, 1, 127, 128, 16383, 16384, 1<<21 - 1, 1 << 21, math.MaxUint32}
	i32s := []int32{0, 1, -1, 63, -64, 64, -65, 8191, -8192, 8192, -8193, math.MaxInt32, math.MinInt32}
	u64s := []uint64{0, 1, 127, 128, 16383, 16384, math.MaxUint32, math.MaxUint32 + 1, math.MaxUint64}
	i64s := []int64{0, 1, -1, 63, -64, 8191, -8192, math.MaxInt32, math.MinInt32, math.MaxInt64, math.MinInt64}
	var w Writer
	for _, v := range u32s {
		w.Varuint32(v)
	}
	for _, v := range i32s {
		w.Varint32(v)
	}
	for _, v := range u64s {
		w.Varuint64(v)
	}
	for _, v := range i64s {
		w.Varint64(v)
	}
	r := NewReader(w.B)
	for _, want := range u32s {
		if got := r.Varuint32(); got != want {
			t.Fatalf("Varuint32: got %d, want %d", got, want)
		}
	}
	for _, want := range i32s {
		if got := r.Varint32(); got != want {
			t.Fatalf("Varint32: got %d, want %d", got, want)
		}
	}
	for _, want := range u64s {
		if got := r.Varuint64(); got != want {
			t.Fatalf("Varuint64: got %d, want %d", got, want)
		}
	}
	for _, want := range i64s {
		if got := r.Varint64(); got != want {
			t.Fatalf("Varint64: got %d, want %d", got, want)
		}
	}
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("varint boundaries: err=%v rem=%d", r.Err(), r.Len())
	}
}

// TestByteFloatWraps writes angles out of a turn, which wrap around.
func TestByteFloatWraps(t *testing.T) {
	for v, want := range map[float32]byte{0: 0, 90: 64, 359: 255, 360: 0, -10: 249, -90: 192, 720 + 45: 32} {
		var w Writer
		w.ByteFloat(v)
		if w.B[0] != want {
			t.Errorf("%v degrees: byte %d, want %d", v, w.B[0], want)
		}
	}
}

func TestReaderErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		data []byte
		read func(*Reader)
		want error
	}{
		"short int":         {[]byte{1, 2}, func(r *Reader) { r.Int32() }, ErrShort},
		"long varint":       {[]byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x01}, func(r *Reader) { r.Varuint32() }, ErrVarint},
		"varint over 32":    {[]byte{0xff, 0xff, 0xff, 0xff, 0x1f}, func(r *Reader) { r.Varuint32() }, ErrVarint},
		"string past end":   {[]byte{5, 'a'}, func(r *Reader) { _ = r.String() }, ErrShort},
		"string over limit": {[]byte{0x80, 0x80, 0x80, 0x01}, func(r *Reader) { _ = r.String() }, ErrTooLong},
		"count over max":    {[]byte{10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, func(r *Reader) { r.Count(5) }, ErrTooLarge},
		"count past end":    {[]byte{10, 0}, func(r *Reader) { r.Count(100) }, ErrShort},
		"count over list":   {[]byte{3, 0, 0, 0}, func(r *Reader) { r.MaxList = 2; r.Count(5) }, ErrTooLarge},
		"list over bound":   {[]byte{0, 0, 0, 0}, func(r *Reader) { r.MaxList = 2; r.List(3) }, ErrTooLarge},
		"list past end":     {[]byte{0, 0}, func(r *Reader) { r.List(3) }, ErrShort},
	} {
		r := NewReader(tc.data)
		tc.read(r)
		if !errors.Is(r.Err(), tc.want) {
			t.Fatalf("%s: %v, want %v", name, r.Err(), tc.want)
		}
		// Reads after an error return zero values.
		if r.Uint8() != 0 || r.String() != "" {
			t.Fatalf("%s: read a value after the error", name)
		}
	}
}

// TestAlloc charges memory to the bound of a Reader: up to it and not past,
// and without a bound anything.
func TestAlloc(t *testing.T) {
	r := NewReader([]byte{1})
	r.MaxAlloc = 10
	if !r.Alloc(6) || !r.Alloc(4) || r.Err() != nil || r.Allocated() != 10 {
		t.Fatalf("charged 10 to a bound of 10: %d, %v", r.Allocated(), r.Err())
	}
	if r.Alloc(1) || !errors.Is(r.Err(), ErrAlloc) || r.Allocated() != 10 {
		t.Fatalf("charged 11 to a bound of 10: %d, %v", r.Allocated(), r.Err())
	}
	if r.Uint8() != 0 || r.Alloc(0) {
		t.Fatal("read after the bound was passed")
	}
	r = NewReader(nil)
	first := r.Alloc(1 << 40)
	second := r.Alloc(1 << 40)
	if !first || !second || r.Err() != nil {
		t.Fatalf("charged to no bound: %v", r.Err())
	}
	r = NewReader(nil)
	r.MaxAlloc = 1
	if r.Alloc(2) {
		t.Fatal("charged 2 to a bound of 1")
	}
	r = NewReader(nil)
	if r.Alloc(-1) || !errors.Is(r.Err(), ErrAlloc) {
		t.Fatalf("negative Alloc: got %v, want ErrAlloc", r.Err())
	}
}

// TestSlice makes the slice of a list within the bounds of a Reader, with
// its memory charged, and none for a list past them.
func TestSlice(t *testing.T) {
	r := NewReader(make([]byte, 8))
	r.MaxAlloc = 24
	if s := Slice[int64](r, 3); len(s) != 3 || r.Err() != nil {
		t.Fatalf("slice of 3 longs in a bound of 24 bytes: %d, %v", len(s), r.Err())
	}
	if s := Slice[int64](r, 1); s != nil || !errors.Is(r.Err(), ErrAlloc) {
		t.Fatalf("slice of a long past the bound: %d, %v", len(s), r.Err())
	}
	r = NewReader(make([]byte, 2))
	r.MaxList = 2
	if s := Slice[byte](r, 2); len(s) != 2 {
		t.Fatalf("slice of 2: %d, %v", len(s), r.Err())
	}
	if s := Slice[byte](r, 3); s != nil || !errors.Is(r.Err(), ErrShort) {
		t.Fatalf("slice past the bytes left: %d, %v", len(s), r.Err())
	}
	if s := Slice[byte](NewReader(nil), 0); s == nil {
		t.Fatal("no slice of an empty list")
	}
}

// TestSub reads bytes read from a Reader with its limits and what is left
// of its budget: what the Sub charges counts against the Reader once
// joined, and its error fails the Reader.
func TestSub(t *testing.T) {
	r := NewReader([]byte{3, 'a', 'b', 'c', 9})
	r.MaxList, r.MaxString, r.MaxAlloc = 2, 2, 10
	r.Alloc(4)
	d := r.Sub(r.Next(4))
	if d.Len() != 4 || d.Count(5) != 0 || !errors.Is(d.Err(), ErrTooLarge) {
		t.Fatalf("a list of 3 in a Sub of a bound of 2: %v", d.Err())
	}
	if d = r.Sub(r.Bytes()); d.Len() != 1 || !d.Alloc(6) || d.Alloc(1) {
		t.Fatal("the Sub charged other than what was left of the budget")
	}
	r.Join(d)
	if !errors.Is(r.Err(), ErrAlloc) {
		t.Fatalf("joined a failed Sub: %v", r.Err())
	}
	if d := NewReader(nil).Sub([]byte{3, 'a', 'b', 'c'}); d.String() != "abc" {
		t.Fatalf("a Sub of no bound: %v", d.Err())
	}
	r = NewReader(nil)
	r.MaxString, r.MaxAlloc = 2, 10
	if d := r.Sub([]byte{3, 'a', 'b', 'c'}); d.String() != "" || !errors.Is(d.Err(), ErrTooLong) {
		t.Fatalf("a string of 3 in a Sub of a bound of 2: %v", d.Err())
	}
	d = r.Sub(nil)
	d.Alloc(8)
	r.Join(d)
	if r.Err() != nil {
		t.Fatalf("joined a Sub within the bound: %v", r.Err())
	}
	if r.Alloc(3) {
		t.Fatal("charged 11 to a bound of 10 through a Sub")
	}
}

// TestQuote quotes strings a peer sent as %q does, cut past 64 bytes.
func TestQuote(t *testing.T) {
	long := strings.Repeat("a", 65)
	for s, want := range map[string]string{
		"a\x00":     `"a\x00"`,
		long[:64]:   `"` + long[:64] + `"`,
		long:        `"` + long[:64] + `"...`,
		long + "\n": `"` + long[:64] + `"...`,
	} {
		if got := Quote(s); got != want {
			t.Errorf("Quote(%q) = %s, want %s", s, got, want)
		}
	}
}

func FuzzReader(f *testing.F) {
	f.Add([]byte{5, 'h', 'e', 'l', 'l', 'o', 0xac, 0x02})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := NewReader(b)
		for r.Err() == nil && r.Len() > 0 {
			_ = r.String()
			_ = r.Varint64()
			_ = r.UUID()
			r.Count(1 << 10)
		}
	})
}

func BenchmarkWriteMovement(b *testing.B) {
	w := Writer{B: make([]byte, 0, 64)}
	for range b.N {
		w.B = w.B[:0]
		w.Varuint64(12345)
		w.Uint8(3)
		w.Float32(1)
		w.Float32(64)
		w.Float32(-3)
		w.ByteFloat(90)
		w.ByteFloat(45)
		w.ByteFloat(45)
	}
}

func BenchmarkReadMovement(b *testing.B) {
	var w Writer
	w.Varuint64(12345)
	w.Uint8(3)
	w.Float32(1)
	w.Float32(64)
	w.Float32(-3)
	w.ByteFloat(90)
	w.ByteFloat(45)
	w.ByteFloat(45)
	data := w.B
	b.ReportAllocs()
	for b.Loop() {
		r := NewReader(data)
		_ = r.Varuint64()
		_ = r.Uint8()
		_ = r.Float32()
		_ = r.Float32()
		_ = r.Float32()
		_ = r.ByteFloat()
		_ = r.ByteFloat()
		_ = r.ByteFloat()
	}
}

func BenchmarkVarintAndUUID(b *testing.B) {
	id := [16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	b.Run("Write", func(b *testing.B) {
		w := Writer{B: make([]byte, 0, 64)}
		b.ReportAllocs()
		for b.Loop() {
			w.B = w.B[:0]
			w.Varuint32(18)
			w.Varuint32(300)
			w.Varuint32(150000)
			w.Varint32(-42)
			w.Varuint64(123456789)
			w.UUID(id)
		}
	})
	var sample Writer
	sample.Varuint32(18)
	sample.Varuint32(300)
	sample.Varuint32(150000)
	sample.Varint32(-42)
	sample.Varuint64(123456789)
	sample.UUID(id)
	data := sample.B
	b.Run("Read", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			r := NewReader(data)
			_ = r.Varuint32()
			_ = r.Varuint32()
			_ = r.Varuint32()
			_ = r.Varint32()
			_ = r.Varuint64()
			_ = r.UUID()
		}
	})
}
