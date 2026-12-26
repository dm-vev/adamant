package java

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/nbt"
)

func TestWriterReaderScalarsAndArrays(t *testing.T) {
	id := [16]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	pos := Position{X: -12345, Y: -64, Z: 67890}
	bitSet := []int64{0x0102030405060708, -1, 0}

	w := NewWriter()
	w.Bool(true)
	w.Bool(false)
	w.Byte(0xab)
	w.Int8(-42)
	w.Int16(-12345)
	w.Uint16(65530)
	w.Int32(-987654321)
	w.Uint32(3000000000)
	w.Int64(-9000000000000000000)
	w.Uint64(18000000000000000000)
	w.Float32(-12.5)
	w.Float64(3.141592653589793)
	w.VarInt(-1)
	w.VarLong(-9223372036854775808)
	w.String("hello, 世界")
	w.ByteArray([]byte{1, 2, 3, 4})
	w.ByteArray(nil)
	w.BitSet(bitSet)
	w.ByteBitSet([]int64{0x0000000003fffffe})
	w.ByteBitSet(nil)
	w.ByteBitSet([]int64{0})
	w.FixedBitSet(10, []byte{0xff, 0x03})
	w.FixedBitSet(10, []byte{0x05})      // zero-padded to 2 bytes
	w.FixedBitSet(8, []byte{0xaa, 0xbb}) // truncated to 1 byte
	w.UUID(id)
	w.Position(pos)
	w.Angle(90)
	w.Angle(-90) // wraps to 270 deg (0xc0)
	w.Bytes([]byte{0xde, 0xad, 0xbe, 0xef})

	r := NewReader(w.B)
	if !r.Bool() || r.Bool() {
		t.Fatal("Bool mismatch")
	}
	if b := r.Byte(); b != 0xab {
		t.Fatalf("Byte = %#x", b)
	}
	if v := r.Int8(); v != -42 {
		t.Fatalf("Int8 = %d", v)
	}
	if v := r.Int16(); v != -12345 {
		t.Fatalf("Int16 = %d", v)
	}
	if v := r.Uint16(); v != 65530 {
		t.Fatalf("Uint16 = %d", v)
	}
	if v := r.Int32(); v != -987654321 {
		t.Fatalf("Int32 = %d", v)
	}
	if v := r.Uint32(); v != 3000000000 {
		t.Fatalf("Uint32 = %d", v)
	}
	if v := r.Int64(); v != -9000000000000000000 {
		t.Fatalf("Int64 = %d", v)
	}
	if v := r.Uint64(); v != 18000000000000000000 {
		t.Fatalf("Uint64 = %d", v)
	}
	if v := r.Float32(); v != -12.5 {
		t.Fatalf("Float32 = %v", v)
	}
	if v := r.Float64(); v != 3.141592653589793 {
		t.Fatalf("Float64 = %v", v)
	}
	if v := r.VarInt(); v != -1 {
		t.Fatalf("VarInt = %d", v)
	}
	if v := r.VarLong(); v != -9223372036854775808 {
		t.Fatalf("VarLong = %d", v)
	}
	if v := r.String(); v != "hello, 世界" {
		t.Fatalf("String = %q", v)
	}
	if v := r.ByteArray(); !bytes.Equal(v, []byte{1, 2, 3, 4}) {
		t.Fatalf("ByteArray = %x", v)
	}
	if v := r.ByteArray(); len(v) != 0 {
		t.Fatalf("empty ByteArray = %x", v)
	}
	if v := r.BitSet(); !reflect.DeepEqual(v, bitSet) {
		t.Fatalf("BitSet = %v, want %v", v, bitSet)
	}
	if v := r.ByteBitSet(); !reflect.DeepEqual(v, []int64{0x0000000003fffffe}) {
		t.Fatalf("ByteBitSet = %x, want [0x03fffffe]", v)
	}
	if v := r.ByteBitSet(); v != nil {
		t.Fatalf("empty ByteBitSet = %v, want nil", v)
	}
	if v := r.ByteBitSet(); v != nil {
		t.Fatalf("zero ByteBitSet = %v, want nil", v)
	}
	if v := r.FixedBitSet(10); !bytes.Equal(v, []byte{0xff, 0x03}) {
		t.Fatalf("FixedBitSet(10) = %x", v)
	}
	if v := r.FixedBitSet(10); !bytes.Equal(v, []byte{0x05, 0x00}) {
		t.Fatalf("FixedBitSet padded = %x", v)
	}
	if v := r.FixedBitSet(8); !bytes.Equal(v, []byte{0xaa}) {
		t.Fatalf("FixedBitSet truncated = %x", v)
	}
	if v := r.UUID(); v != id {
		t.Fatalf("UUID = %x", v)
	}
	if v := r.Position(); v != pos {
		t.Fatalf("Position = %+v, want %+v", v, pos)
	}
	if v := r.Angle(); v != 90 {
		t.Fatalf("Angle(90) = %v", v)
	}
	if v := r.Angle(); v != 270 {
		t.Fatalf("Angle(-90) = %v, want 270", v)
	}
	if v := r.Next(2); !bytes.Equal(v, []byte{0xde, 0xad}) {
		t.Fatalf("Next(2) = %x", v)
	}
	if v := r.Bytes(); !bytes.Equal(v, []byte{0xbe, 0xef}) {
		t.Fatalf("Bytes = %x", v)
	}
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("reader err=%v rem=%d", r.Err(), r.Len())
	}
}

func TestVarLongVectors(t *testing.T) {
	vectors := map[int64]string{
		0:                    "00",
		1:                    "01",
		127:                  "7f",
		128:                  "8001",
		255:                  "ff01",
		2147483647:           "ffffffff07",
		9223372036854775807:  "ffffffffffffffff7f",
		-1:                   "ffffffffffffffffff01",
		-2147483648:          "80808080f8ffffffff01",
		-9223372036854775808: "80808080808080808001",
	}
	for v, wantHex := range vectors {
		w := NewWriter()
		w.VarLong(v)
		if got := hex.EncodeToString(w.B); got != wantHex {
			t.Fatalf("VarLong(%d) = %s, want %s", v, got, wantHex)
		}
		r := NewReader(w.B)
		if got := r.VarLong(); r.Err() != nil || r.Len() != 0 || got != v {
			t.Fatalf("read VarLong(%d) = %d, err=%v rem=%d", v, got, r.Err(), r.Len())
		}
	}
	r := NewReader([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01})
	_ = r.VarLong()
	if r.Err() == nil {
		t.Fatal("11-byte VarLong did not fail")
	}
}

func TestPositionPacking(t *testing.T) {
	cases := []Position{
		{0, 0, 0},
		{33554431, 2047, 33554431},
		{-33554432, -2048, -33554432},
		{-1, -1, -1},
		{18357644, 831, -20882616},
	}
	for _, p := range cases {
		packed := p.Pack()
		if got := UnpackPosition(packed); got != p {
			t.Fatalf("Position %+v -> %#x -> %+v", p, packed, got)
		}
		w := NewWriter()
		w.Position(p)
		if len(w.B) != 8 || int64(binary.BigEndian.Uint64(w.B)) != packed {
			t.Fatalf("Position wire bytes mismatch for %+v", p)
		}
		r := NewReader(w.B)
		if got := r.Position(); r.Err() != nil || got != p {
			t.Fatalf("Reader.Position %+v -> %+v, err=%v", p, got, r.Err())
		}
	}
}

func TestNetworkNBT(t *testing.T) {
	type nbtExtra struct {
		Text  string `nbt:"text"`
		Color string `nbt:"color"`
	}
	type nbtMsg struct {
		Text  string     `nbt:"text"`
		Bold  bool       `nbt:"bold"`
		Extra []nbtExtra `nbt:"extra"`
	}
	detStruct := nbtMsg{
		Text:  "Hello",
		Bold:  true,
		Extra: []nbtExtra{{Text: "!", Color: "gold"}},
	}
	wantCompoundBytes, err := nbt.MarshalEncoding(detStruct, nbt.NetworkBigEndian)
	if err != nil {
		t.Fatal(err)
	}

	w := NewWriter()
	if err := w.NetworkNBT(detStruct); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w.B, wantCompoundBytes) {
		t.Fatalf("compound bytes mismatch:\ngot:  %x\nwant: %x", w.B, wantCompoundBytes)
	}

	compound := map[string]any{
		"text": "Hello",
		"bold": true,
		"extra": []any{
			map[string]any{"text": "!", "color": "gold"},
		},
	}
	wantCompound := map[string]any{
		"text": "Hello",
		"bold": byte(1),
		"extra": []any{
			map[string]any{"text": "!", "color": "gold"},
		},
	}

	// Sequential NetworkNBT payloads (compound, nil/TAG_End, string, list) followed by a bool.
	w.Reset()
	if err := w.NetworkNBT(compound); err != nil {
		t.Fatal(err)
	}
	if err := w.NetworkNBT(nil); err != nil {
		t.Fatal(err)
	}
	if err := w.NetworkNBT("plain text"); err != nil {
		t.Fatal(err)
	}
	if err := w.NetworkNBT([]any{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	w.Bool(true)

	// Verify Java nameless root string format: 0x08 + uint16(10) + "plain text" (no 2-byte root name).
	wantStringTag := append([]byte{0x08, 0x00, 0x0a}, "plain text"...)
	if !bytes.Contains(w.B, wantStringTag) {
		t.Fatalf("missing nameless root TAG_String %x in %x", wantStringTag, w.B)
	}

	r := NewReader(w.B)
	gotCompound := r.NetworkNBT()
	if !reflect.DeepEqual(gotCompound, wantCompound) {
		t.Fatalf("got compound %#v, want %#v", gotCompound, wantCompound)
	}
	if gotNil := r.NetworkNBT(); gotNil != nil {
		t.Fatalf("got nil tag = %#v, want nil", gotNil)
	}
	if gotStr := r.NetworkNBT(); gotStr != "plain text" {
		t.Fatalf("got string tag = %#v", gotStr)
	}
	if gotList := r.NetworkNBT(); !reflect.DeepEqual(gotList, []any{"a", "b"}) {
		t.Fatalf("got list tag = %#v", gotList)
	}
	if !r.Bool() || r.Err() != nil || r.Len() != 0 {
		t.Fatalf("trailing bool failed: err=%v len=%d", r.Err(), r.Len())
	}

	// Typed struct decode via DecodeNetworkNBT.
	type msg struct {
		Text string `nbt:"text"`
	}
	w2 := NewWriter()
	if err := w2.NetworkNBT(msg{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	w2.VarInt(42)
	r2 := NewReader(w2.B)
	var out msg
	r2.DecodeNetworkNBT(&out)
	if out.Text != "hi" || r2.VarInt() != 42 || r2.Err() != nil || r2.Len() != 0 {
		t.Fatalf("DecodeNetworkNBT failed: out=%+v err=%v len=%d", out, r2.Err(), r2.Len())
	}

	// RawNetworkNBT copies pre-encoded nameless-root bytes verbatim; empty maps to TAG_End.
	w3 := NewWriter()
	if err := w3.NetworkNBT(RawNetworkNBT(wantCompoundBytes)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w3.B, wantCompoundBytes) {
		t.Fatalf("RawNetworkNBT mismatch:\ngot:  %x\nwant: %x", w3.B, wantCompoundBytes)
	}
	w3.Reset()
	if err := w3.NetworkNBT(RawNetworkNBT(nil)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w3.B, []byte{0x00}) {
		t.Fatalf("empty RawNetworkNBT = %x, want 00", w3.B)
	}
}

func TestOptionalAndSliceHelpers(t *testing.T) {
	w := NewWriter()
	WriteOptional(w, Some("abc"), (*Writer).String)
	WriteOptional(w, None[int32](), (*Writer).VarInt)
	WriteSlice(w, []int32{10, 20, -1}, (*Writer).VarInt)

	r := NewReader(w.B)
	optStr := ReadOptional(r, (*Reader).String)
	optInt := ReadOptional(r, (*Reader).VarInt)
	list := ReadSlice(r, 16, (*Reader).VarInt)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("err=%v len=%d", r.Err(), r.Len())
	}
	if v, ok := optStr.Value(); !ok || v != "abc" {
		t.Fatalf("optStr = %+v", optStr)
	}
	if _, ok := optInt.Value(); ok {
		t.Fatalf("optInt = %+v, want unset", optInt)
	}
	if !reflect.DeepEqual(list, []int32{10, 20, -1}) {
		t.Fatalf("list = %v", list)
	}
}

func TestReaderValidationAndStickyErrors(t *testing.T) {
	// Surrogate-pair emoji counts as 2 UTF-16 code units.
	w := NewWriter()
	w.String("😀") // 4 UTF-8 bytes, 2 UTF-16 units
	if got := NewReader(w.B).StringMax(2); got != "😀" {
		t.Fatalf("StringMax(2) = %q", got)
	}
	rTooLong := NewReader(w.B)
	if got := rTooLong.StringMax(1); got != "" || rTooLong.Err() == nil {
		t.Fatalf("StringMax(1) should fail on emoji, got %q err=%v", got, rTooLong.Err())
	}

	// Hostile length prefixes must fail without allocating.
	hostileBitSet := AppendVarInt(nil, math.MaxInt32)
	rBitSet := NewReader(hostileBitSet)
	if bs := rBitSet.BitSet(); bs != nil || rBitSet.Err() == nil {
		t.Fatalf("hostile BitSet should fail: %v %v", bs, rBitSet.Err())
	}

	rByteBitSet := NewReader(hostileBitSet)
	if bs := rByteBitSet.ByteBitSet(); bs != nil || rByteBitSet.Err() == nil {
		t.Fatalf("hostile ByteBitSet should fail: %v %v", bs, rByteBitSet.Err())
	}

	hostileByteArray := AppendVarInt(nil, math.MaxInt32)
	rBA := NewReader(hostileByteArray)
	if ba := rBA.ByteArray(); ba != nil || rBA.Err() == nil {
		t.Fatalf("hostile ByteArray should fail: %v %v", ba, rBA.Err())
	}

	// Sticky error behavior.
	r := NewReader([]byte{0x01})
	if v := r.Uint16(); v != 0 || r.Err() == nil {
		t.Fatalf("expected short read error")
	}
	if s := r.String(); s != "" || r.Err() == nil || r.Len() != 0 {
		t.Fatalf("sticky error failed: s=%q err=%v len=%d", s, r.Err(), r.Len())
	}

	// Invalid UTF-8 string fails.
	wBadUTF8 := NewWriter()
	wBadUTF8.ByteArray([]byte{0xff, 0xfe})
	rBadUTF8 := NewReader(wBadUTF8.B)
	if s := rBadUTF8.String(); s != "" || rBadUTF8.Err() == nil {
		t.Fatalf("invalid UTF-8 should fail, got %q", s)
	}
}

func TestListenerExtendedFieldsAndSample(t *testing.T) {
	l, err := Listen("127.0.0.1:0", func() Status {
		return Status{
			Name:        "26.3",
			Protocol:    777,
			Description: "Sample test",
			Online:      1,
			Max:         10,
			Sample: []StatusPlayer{
				{Name: "Notch", ID: "069a79f4-44e9-4726-a5be-fca90e38aaf5"},
			},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	raw, _, err := QueryStatus(l.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Version struct {
			Name     string
			Protocol int32
		}
		Players struct {
			Online, Max int
			Sample      []StatusPlayer
		}
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.Version.Protocol != 777 || len(st.Players.Sample) != 1 || st.Players.Sample[0].Name != "Notch" {
		t.Fatalf("unexpected status JSON: %s", raw)
	}

	nc, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	c := NewConn(nc)
	w := NewWriter()
	w.VarInt(777)
	w.String("play.example.com")
	w.Uint16(25565)
	w.VarInt(stateTransfer)
	_ = c.WritePacket(0x00, w.B)

	w.Reset()
	w.String("Alex")
	w.UUID(OfflineUUID("Alex"))
	_ = c.WritePacket(0x00, w.B)

	login, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer login.Conn.Close()
	if login.Name != "Alex" || login.Protocol != 777 || login.Host != "play.example.com" || login.Port != 25565 || !login.Transfer {
		t.Fatalf("unexpected login fields: %+v", login)
	}
	if !strings.HasPrefix(FormatUUID(login.UUID), "6") && len(FormatUUID(login.UUID)) != 36 {
		t.Fatalf("unexpected UUID %x", login.UUID)
	}
}

func TestSharedNetworkNBTElementBudget(t *testing.T) {
	// A list of 20000 empty compounds (~40003 elements) fits under maxNetworkNBTElements (65536) once,
	// but decoding two of them from the same Reader (or via SubReader) must fail.
	items := make([]map[string]any, 20000)
	for i := range items {
		items[i] = map[string]any{}
	}
	w := NewWriter()
	if err := w.NetworkNBT(map[string]any{"items": items}); err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Clone(w.B)
	var combined []byte
	combined = append(combined, chunk...)
	combined = append(combined, chunk...)

	r := NewReader(combined)
	var first, second any
	r.DecodeNetworkNBT(&first)
	if r.Err() != nil {
		t.Fatalf("first NBT decode failed unexpectedly: %v", r.Err())
	}
	sub := r.SubReader(chunk)
	sub.DecodeNetworkNBT(&second)
	if !errors.Is(sub.Err(), nbt.ErrMaxElements) {
		t.Fatalf("second NBT decode via SubReader got %v, want nbt.ErrMaxElements", sub.Err())
	}
}
