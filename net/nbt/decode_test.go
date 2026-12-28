package nbt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"testing"
)

// stream hides the length of the data from the decoder, as a connection
// does.
type stream struct{ r io.Reader }

func (s stream) Read(p []byte) (int, error) { return s.r.Read(p) }

var encodings = []Encoding{LittleEndian, NetworkLittleEndian, BigEndian, NetworkBigEndian}

// decodeAll decodes data with every encoding into every kind of value,
// from data of a known length and from a stream.
func decodeAll(data []byte) {
	type sample struct {
		Name  string  `nbt:"name"`
		Ints  []int32 `nbt:"ints"`
		Bytes [4]byte `nbt:"bytes"`
		List  []any   `nbt:"list"`
	}
	for _, e := range encodings {
		var a any
		var m map[string]any
		var s sample
		_ = UnmarshalEncoding(data, &a, e)
		_ = UnmarshalEncoding(data, &m, e)
		_ = UnmarshalEncoding(data, &s, e)
		_ = NewDecoderWithEncoding(stream{bytes.NewReader(data)}, e).Decode(&a)
	}
}

// root writes the start of a root compound, which has no name in the
// network format of Java.
func root(w *offsetWriter, e Encoding) {
	_ = w.WriteByte(byte(tagStruct))
	if e != NetworkBigEndian {
		_ = e.WriteString(w, "")
	}
}

// allocated returns the bytes f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestLengthsPastTheData decodes arrays and lists whose lengths no data
// follows: the decoder in gophertunnel overflowed n*4 into a negative
// length and panicked, and allocated what each length asked for.
func TestLengthsPastTheData(t *testing.T) {
	// The input fuzzing found: a list of ints of 0x30303030.
	decodeAll([]byte("\n\x00\x00\t\x01\x000\x030000"))
	for _, e := range encodings {
		for _, tag := range []byte{byte(tagByteArray), byte(tagInt32Array), byte(tagInt64Array), byte(tagSlice)} {
			var w bytes.Buffer
			ow := &offsetWriter{Writer: &w, WriteByte: w.WriteByte}
			root(ow, e)
			_ = ow.WriteByte(tag)
			_ = e.WriteString(ow, "x")
			if tag == byte(tagSlice) {
				_ = ow.WriteByte(byte(tagStruct))
			}
			_ = e.WriteInt32(ow, 0x7fffffff)
			data := append(w.Bytes(), make([]byte, 1000)...)
			if n := allocated(func() {
				var a any
				if err := UnmarshalEncoding(data, &a, e); err == nil {
					t.Errorf("tag %v of %T decoded", tag, e)
				}
				if err := NewDecoderWithEncoding(stream{bytes.NewReader(data)}, e).Decode(&a); err == nil {
					t.Errorf("tag %v of %T decoded from a stream", tag, e)
				}
			}); n > 4<<20 {
				t.Errorf("tag %v of %T: %d bytes allocated for 1000 bytes of data", tag, e, n)
			}
		}
	}
}

// TestListsNestedPastTheBound nests lists far deeper than the bound,
// which no tag read checked: the decoder recursed until the stack of the
// goroutine ran out.
func TestListsNestedPastTheBound(t *testing.T) {
	for _, e := range encodings {
		var w bytes.Buffer
		ow := &offsetWriter{Writer: &w, WriteByte: w.WriteByte}
		root(ow, e)
		_ = ow.WriteByte(byte(tagSlice))
		_ = e.WriteString(ow, "x")
		for range 1 << 20 {
			_ = ow.WriteByte(byte(tagSlice))
			_ = e.WriteInt32(ow, 1)
		}
		var a any
		if err := UnmarshalEncoding(w.Bytes(), &a, e); !errors.As(err, new(MaximumDepthReachedError)) {
			t.Fatalf("%T: %v, want the depth bound", e, err)
		}
	}
}

// TestManyListsOfNumbers decodes a compound of more lists of numbers than
// the bound of nesting: each left the depth one deeper in gophertunnel,
// which refused the 512th.
func TestManyListsOfNumbers(t *testing.T) {
	m := map[string]any{}
	for i := range 2000 {
		m[string(rune('a'+i%26))+string(rune(i))] = []int32{int32(i), 1}
	}
	for _, e := range encodings {
		b, err := MarshalEncoding(m, e)
		if err != nil {
			t.Fatal(err)
		}
		var back map[string]any
		if err := UnmarshalEncoding(b, &back, e); err != nil {
			t.Fatalf("%T: %v", e, err)
		}
		if len(back) != len(m) {
			t.Fatalf("%T: %d tags, want %d", e, len(back), len(m))
		}
	}
}

// TestValuesThatCannotHoldTheData decodes into values of types that
// cannot hold what the data has, which panicked in reflect: an error is
// returned instead.
func TestValuesThatCannotHoldTheData(t *testing.T) {
	type myInt int32
	type myByte byte
	type named string
	type Inner int32
	data, err := MarshalEncoding(map[string]any{"ints": []int32{1, 2}, "bytes": [2]byte{1, 2}, "m": map[string]any{"a": int32(1)}, "inner": int32(3)}, LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var ints struct {
		Ints []myInt `nbt:"ints"`
	}
	var arr struct {
		Bytes [2]myByte `nbt:"bytes"`
	}
	var keys struct {
		M map[int]int32 `nbt:"m"`
	}
	var namedKeys struct {
		M map[named]int32 `nbt:"m"`
	}
	for _, v := range []any{&ints, &arr, &keys, &namedKeys} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%T: panic %v", v, r)
				}
			}()
			if err := UnmarshalEncoding(data, v, LittleEndian); err == nil {
				t.Fatalf("%T decoded", v)
			}
		}()
	}
	// A field of a type that is no struct embedded goes by its name.
	var embedded struct {
		Inner `nbt:"inner"`
		Ints  []int32        `nbt:"ints"`
		Bytes [2]byte        `nbt:"bytes"`
		M     map[string]any `nbt:"m"`
	}
	if err := UnmarshalEncoding(data, &embedded, LittleEndian); err != nil {
		t.Fatal(err)
	}
}

func FuzzDecode(f *testing.F) {
	for _, v := range []any{
		map[string]any{"a": []int32{1}, "b": [2]int64{1, 2}, "c": [3]byte{}, "d": []any{map[string]any{"e": "f"}}, "g": []any{[]any{int16(1)}}},
		map[string]any{"x": float32(1), "y": float64(2), "z": int64(3), "w": byte(4)},
	} {
		for _, e := range encodings {
			b, err := MarshalEncoding(v, e)
			if err != nil {
				f.Fatal(err)
			}
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) { decodeAll(data) })
}

func TestHardeningLargeArraysAndLimits(t *testing.T) {
	// Arrays longer than maxReflectArrayLen decode as slices instead of reflect.ArrayOf.
	big := struct {
		B [300]byte  `nbt:"b"`
		I [300]int32 `nbt:"i"`
		L [300]int64 `nbt:"l"`
	}{}
	raw, err := MarshalEncoding(big, BigEndian)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := UnmarshalEncoding(raw, &decoded, BigEndian); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["b"].(ByteArray); !ok {
		t.Fatalf("byte array >256 decoded as %T, want ByteArray", decoded["b"])
	}
	if _, ok := decoded["i"].(Int32Array); !ok {
		t.Fatalf("int32 array >256 decoded as %T, want Int32Array", decoded["i"])
	}
	if _, ok := decoded["l"].(Int64Array); !ok {
		t.Fatalf("int64 array >256 decoded as %T, want Int64Array", decoded["l"])
	}
	// Re-encoding decoded ByteArray/Int32Array/Int64Array must preserve array tags.
	reencoded, err := MarshalEncoding(decoded, BigEndian)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip struct {
		B [300]byte  `nbt:"b"`
		I [300]int32 `nbt:"i"`
		L [300]int64 `nbt:"l"`
	}
	if err := UnmarshalEncoding(reencoded, &roundtrip, BigEndian); err != nil {
		t.Fatalf("round-trip large arrays into fixed array struct failed: %v", err)
	}

	// NetworkBigEndian enforces maximumNetworkOffset.
	var huge bytes.Buffer
	huge.WriteByte(byte(tagStruct))
	huge.Write([]byte{byte(tagByteArray), 0, 1, 'a'})
	size := maximumNetworkOffset + 16
	huge.Write([]byte{byte(size >> 24), byte(size >> 16), byte(size >> 8), byte(size)})
	huge.Write(make([]byte, size))
	huge.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(huge.Bytes(), new(map[string]any), NetworkBigEndian); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkBigEndian >4MiB: got %v, want MaximumBytesReadError", err)
	}

	// MaxElements stops empty-compound list heap amplification.
	var bomb bytes.Buffer
	bomb.WriteByte(byte(tagStruct))
	bomb.Write([]byte{byte(tagSlice), 0, 1, 'x', byte(tagStruct), 0, 0, 0, 100})
	bomb.Write(make([]byte, 100)) // 100 empty compounds (TAG_End)
	bomb.WriteByte(byte(tagEnd))
	dec := NewDecoderWithEncoding(bytes.NewReader(bomb.Bytes()), NetworkBigEndian)
	dec.MaxElements = 50
	var out map[string]any
	if err := dec.Decode(&out); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("MaxElements bomb: got %v, want ErrMaxElements", err)
	}
}

func TestBoolSliceAndEncodeGuards(t *testing.T) {
	type withBools struct {
		Flags []bool `nbt:"flags"`
	}
	in := withBools{Flags: []bool{true, false, true, true, false}}
	raw, err := MarshalEncoding(in, LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var out withBools
	if err := UnmarshalEncoding(raw, &out, LittleEndian); err != nil {
		t.Fatalf("decode []bool failed: %v", err)
	}
	if len(out.Flags) != len(in.Flags) {
		t.Fatalf("got %d bools, want %d", len(out.Flags), len(in.Flags))
	}
	for i := range in.Flags {
		if out.Flags[i] != in.Flags[i] {
			t.Fatalf("flag[%d] = %v, want %v", i, out.Flags[i], in.Flags[i])
		}
	}

	// Nil pointer and nil interface element in slice return errors instead of panicking.
	var nilPtr *int32
	if _, err := Marshal(map[string]any{"p": nilPtr}); err == nil {
		t.Fatal("expected error encoding nil pointer")
	}
	if _, err := Marshal(map[string]any{"s": []any{nil}}); err == nil {
		t.Fatal("expected error encoding []any{nil}")
	}
	// Cyclic slice terminates with MaximumDepthReachedError instead of overflowing stack.
	cyc := []any{nil}
	cyc[0] = cyc
	if _, err := Marshal(map[string]any{"c": cyc}); !errors.As(err, new(MaximumDepthReachedError)) {
		t.Fatalf("cyclic slice: got %v, want MaximumDepthReachedError", err)
	}

	// MaxElements is enforced on primitive lists and arrays.
	arrData, err := MarshalEncoding(map[string]any{"b": ByteArray(make([]byte, 64))}, LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	dec := NewDecoderWithEncoding(bytes.NewReader(arrData), LittleEndian)
	dec.MaxElements = 32
	if err := dec.Decode(new(map[string]any)); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("ByteArray MaxElements: got %v, want ErrMaxElements", err)
	}

	listData, err := MarshalEncoding(map[string]any{"i": make([]int32, 64)}, LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	dec2 := NewDecoderWithEncoding(bytes.NewReader(listData), LittleEndian)
	dec2.MaxElements = 32
	if err := dec2.Decode(new(map[string]any)); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("[]int32 MaxElements: got %v, want ErrMaxElements", err)
	}
}

func TestNetworkGenericListAndVarintLimits(t *testing.T) {
	// Generic TAG_List(TAG_Float64) rejects oversized length before allocating/looping.
	var listF64 bytes.Buffer
	listF64.WriteByte(byte(tagStruct))
	listF64.Write([]byte{byte(tagSlice), 0, 1, 'f', byte(tagFloat64)})
	size := (maximumNetworkOffset / 8) + 16
	listF64.Write([]byte{byte(size >> 24), byte(size >> 16), byte(size >> 8), byte(size)})
	listF64.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(listF64.Bytes(), new(map[string]any), NetworkBigEndian); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkBigEndian float64 list: got %v, want MaximumBytesReadError", err)
	}

	// NetworkLittleEndian TAG_Int32Array varint loop stops at maximumNetworkOffset.
	var varInt32 bytes.Buffer
	varInt32.Write([]byte{byte(tagStruct), 0})
	varInt32.Write([]byte{byte(tagInt32Array), 1, 'i'})
	const count = 900_000
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], uint64(count<<1)) // zigzag positive
	varInt32.Write(tmp[:n])
	// Each 5-byte varint pushes offset past maximumNetworkOffset (4 MiB).
	elem := []byte{0x80, 0x80, 0x80, 0x80, 0x01}
	for range count {
		varInt32.Write(elem)
	}
	varInt32.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(varInt32.Bytes(), new(map[string]any), NetworkLittleEndian); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("NetworkLittleEndian int32 varint array default limit: got %v, want ErrMaxElements", err)
	}
	decVarInt32 := NewDecoderWithEncoding(bytes.NewReader(varInt32.Bytes()), NetworkLittleEndian)
	decVarInt32.MaxElements = count + 16
	if err := decVarInt32.Decode(new(map[string]any)); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkLittleEndian int32 varint array: got %v, want MaximumBytesReadError", err)
	}

	// NetworkLittleEndian TAG_List(TAG_String) loop stops at maximumNetworkOffset.
	var strList bytes.Buffer
	strList.Write([]byte{byte(tagStruct), 0})
	strList.Write([]byte{byte(tagSlice), 1, 's', byte(tagString)})
	n = binary.PutUvarint(tmp[:], uint64(count<<1))
	strList.Write(tmp[:n])
	sElem := []byte{4, 'a', 'b', 'c', 'd'}
	for range count {
		strList.Write(sElem)
	}
	strList.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(strList.Bytes(), new(map[string]any), NetworkLittleEndian); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("NetworkLittleEndian string list default limit: got %v, want ErrMaxElements", err)
	}
	decStrList := NewDecoderWithEncoding(bytes.NewReader(strList.Bytes()), NetworkLittleEndian)
	decStrList.MaxElements = count + 16
	if err := decStrList.Decode(new(map[string]any)); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkLittleEndian string list: got %v, want MaximumBytesReadError", err)
	}

	// Nested TAG_List(TAG_List) rejects oversized length before looping.
	var listList bytes.Buffer
	listList.WriteByte(byte(tagStruct))
	listList.Write([]byte{byte(tagSlice), 0, 1, 'l', byte(tagSlice)})
	nestedSize := (maximumNetworkOffset / 5) + 16
	listList.Write([]byte{byte(nestedSize >> 24), byte(nestedSize >> 16), byte(nestedSize >> 8), byte(nestedSize)})
	listList.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(listList.Bytes(), new(map[string]any), NetworkBigEndian); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkBigEndian nested list: got %v, want MaximumBytesReadError", err)
	}

	// NetworkLittleEndian TAG_List(TAG_List) rejects oversized length.
	var listListLE bytes.Buffer
	listListLE.Write([]byte{byte(tagStruct), 0, byte(tagSlice), 1, 'l', byte(tagSlice)})
	nestedLESize := (maximumNetworkOffset / 2) + 16
	n = binary.PutUvarint(tmp[:], uint64(nestedLESize<<1))
	listListLE.Write(tmp[:n])
	listListLE.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(listListLE.Bytes(), new(map[string]any), NetworkLittleEndian); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkLittleEndian nested list: got %v, want MaximumBytesReadError", err)
	}

	// Invalid TAG_List(TAG_End) with non-zero length returns UnexpectedTagError
	// across unmarshalSliceAny, decodeFastSlice, and unmarshalSliceTag.
	var endList bytes.Buffer
	endList.Write([]byte{byte(tagStruct), 0, 0})
	endList.Write([]byte{byte(tagSlice), 0, 1, 'e', byte(tagEnd), 0, 0, 0, 1})
	endList.WriteByte(byte(tagEnd))
	if err := UnmarshalEncoding(endList.Bytes(), new(map[string]any), BigEndian); !errors.As(err, new(UnexpectedTagError)) {
		t.Fatalf("TAG_List(TAG_End) any: got %v, want UnexpectedTagError", err)
	}
	type fastHolder struct {
		E []any `nbt:"e"`
	}
	if err := UnmarshalEncoding(endList.Bytes(), new(fastHolder), BigEndian); !errors.As(err, new(UnexpectedTagError)) {
		t.Fatalf("TAG_List(TAG_End) fast slice: got %v, want UnexpectedTagError", err)
	}
	type tagHolder struct {
		E []int16 `nbt:"e"`
	}
	if err := UnmarshalEncoding(endList.Bytes(), new(tagHolder), BigEndian); !errors.As(err, new(UnexpectedTagError)) {
		t.Fatalf("TAG_List(TAG_End) reflect slice: got %v, want UnexpectedTagError", err)
	}

	// NetworkLittleEndian decodeInt32ArrayPtr and decodeInt64ArrayPtr skip loops
	// enforce maximumNetworkOffset when NBT length != Go array length.
	type i32ArrHolder struct {
		I [1]int32 `nbt:"i"`
	}
	decI32Skip := NewDecoderWithEncoding(bytes.NewReader(varInt32.Bytes()), NetworkLittleEndian)
	decI32Skip.MaxElements = count + 16
	if err := decI32Skip.Decode(new(i32ArrHolder)); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkLittleEndian int32 array skip: got %v, want MaximumBytesReadError", err)
	}
	var varInt64 bytes.Buffer
	varInt64.Write([]byte{byte(tagStruct), 0})
	varInt64.Write([]byte{byte(tagInt64Array), 1, 'l'})
	n = binary.PutUvarint(tmp[:], uint64(count<<1))
	varInt64.Write(tmp[:n])
	for range count {
		varInt64.Write(elem)
	}
	varInt64.WriteByte(byte(tagEnd))
	type i64ArrHolder struct {
		L [1]int64 `nbt:"l"`
	}
	decI64Skip := NewDecoderWithEncoding(bytes.NewReader(varInt64.Bytes()), NetworkLittleEndian)
	decI64Skip.MaxElements = count + 16
	if err := decI64Skip.Decode(new(i64ArrHolder)); !errors.As(err, new(MaximumBytesReadError)) {
		t.Fatalf("NetworkLittleEndian int64 array skip: got %v, want MaximumBytesReadError", err)
	}
}

func TestTypedNilPointerAndUpfrontPreallocBounds(t *testing.T) {
	raw, err := Marshal(map[string]any{"x": int32(1)})
	if err != nil {
		t.Fatal(err)
	}
	type sample struct {
		X int32 `nbt:"x"`
	}
	var (
		nilMap    *map[string]any
		nilAny    *any
		nilStruct *sample
		nilInt    *int32
	)
	for _, dst := range []any{nilMap, nilAny, nilStruct, nilInt} {
		var target NonPointerTypeError
		if err := Unmarshal(raw, dst); !errors.As(err, &target) {
			t.Fatalf("Unmarshal(%T(nil)): got %v, want NonPointerTypeError", dst, err)
		}
	}

	// Disk encodings (LittleEndian / BigEndian) allow large legitimate lists
	// (> defaultMaxNetworkElements) without a global MaxElements cap.
	const diskCount = defaultMaxNetworkElements + 5000
	var diskBuf bytes.Buffer
	ow := &offsetWriter{Writer: &diskBuf, WriteByte: diskBuf.WriteByte}
	root(ow, LittleEndian)
	_ = ow.WriteByte(byte(tagSlice))
	_ = LittleEndian.WriteString(ow, "e")
	_ = ow.WriteByte(byte(tagByte))
	_ = LittleEndian.WriteInt32(ow, diskCount)
	diskBuf.Write(make([]byte, diskCount))
	_ = ow.WriteByte(byte(tagEnd))
	var diskOut map[string]any
	if err := UnmarshalEncoding(diskBuf.Bytes(), &diskOut, LittleEndian); err != nil {
		t.Fatalf("disk LittleEndian > defaultMaxNetworkElements failed: %v", err)
	}

	// NetworkLittleEndian rejects > defaultMaxNetworkElements empty compounds by default.
	var netBomb bytes.Buffer
	netBomb.Write([]byte{byte(tagStruct), 0, byte(tagSlice), 1, 'e', byte(tagStruct)})
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], uint64((defaultMaxNetworkElements+10)<<1))
	netBomb.Write(tmp[:n])
	netBomb.Write(make([]byte, defaultMaxNetworkElements+10))
	netBomb.WriteByte(byte(tagEnd))
	if err := Unmarshal(netBomb.Bytes(), new(map[string]any)); !errors.Is(err, ErrMaxElements) {
		t.Fatalf("NetworkLittleEndian empty compound bomb: got %v, want ErrMaxElements", err)
	}

	// Upfront capacity check divides remaining bytes by element wire size (8 for float64)
	// and caps preallocation at maxPreallocElements across all encodings.
	var f64Bomb bytes.Buffer
	f64OW := &offsetWriter{Writer: &f64Bomb, WriteByte: f64Bomb.WriteByte}
	root(f64OW, LittleEndian)
	_ = f64OW.WriteByte(byte(tagSlice))
	_ = LittleEndian.WriteString(f64OW, "f")
	_ = f64OW.WriteByte(byte(tagFloat64))
	_ = LittleEndian.WriteInt32(f64OW, 200_000) // needs 1.6 MiB, only 1 MiB follows
	f64Bomb.Write(make([]byte, 1<<20))
	alloc := allocated(func() {
		if err := UnmarshalEncoding(f64Bomb.Bytes(), new(map[string]any), LittleEndian); err == nil {
			t.Error("oversized float64 list decoded")
		}
		type customF64 float64
		type holder struct {
			F []customF64 `nbt:"f"`
		}
		if err := UnmarshalEncoding(f64Bomb.Bytes(), new(holder), LittleEndian); err == nil {
			t.Error("oversized custom float64 slice decoded")
		}
	})
	if alloc > 512<<10 {
		t.Fatalf("oversized float64 list allocated %d bytes upfront", alloc)
	}
}
