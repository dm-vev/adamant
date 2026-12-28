package item

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"math"
	"strings"
)

const (
	maxDragonflyDataEntries = 256
	maxGobTypeNameBytes     = 256
)

// dragonflyDataMagic prefixes the safe non-gob binary encoding of Stack custom
// values. A valid gob stream never starts with a zero-length message (0x00).
var dragonflyDataMagic = []byte{0x00, 'A', 'D', 'F', 1}

const (
	dfValBool byte = iota + 1
	dfValInt
	dfValInt8
	dfValInt16
	dfValInt32
	dfValInt64
	dfValUint
	dfValUint8
	dfValUint16
	dfValUint32
	dfValUint64
	dfValFloat32
	dfValFloat64
	dfValString
	dfValBytes
)

// encodeSafeDragonflyData encodes values using a bounded, non-gob binary
// format. It returns (nil, false) if any value has an unsupported dynamic type
// or if the encoded output would exceed maxDragonflyDataBytes.
func encodeSafeDragonflyData(values []mapValue) ([]byte, bool) {
	if len(values) > maxDragonflyDataEntries {
		return nil, false
	}
	var buf bytes.Buffer
	buf.Write(dragonflyDataMagic)
	_ = binary.Write(&buf, binary.BigEndian, uint16(len(values)))
	for _, entry := range values {
		if len(entry.K) > math.MaxUint16 {
			return nil, false
		}
		_ = binary.Write(&buf, binary.BigEndian, uint16(len(entry.K)))
		buf.WriteString(entry.K)
		if !writeSafeDragonflyValue(&buf, entry.V) || buf.Len() > maxDragonflyDataBytes {
			return nil, false
		}
	}
	return buf.Bytes(), true
}

func writeSafeDragonflyValue(buf *bytes.Buffer, v any) bool {
	switch x := v.(type) {
	case bool:
		buf.WriteByte(dfValBool)
		if x {
			buf.WriteByte(1)
		} else {
			buf.WriteByte(0)
		}
	case int:
		buf.WriteByte(dfValInt)
		_ = binary.Write(buf, binary.BigEndian, int64(x))
	case int8:
		buf.WriteByte(dfValInt8)
		buf.WriteByte(byte(x))
	case int16:
		buf.WriteByte(dfValInt16)
		_ = binary.Write(buf, binary.BigEndian, x)
	case int32:
		buf.WriteByte(dfValInt32)
		_ = binary.Write(buf, binary.BigEndian, x)
	case int64:
		buf.WriteByte(dfValInt64)
		_ = binary.Write(buf, binary.BigEndian, x)
	case uint:
		buf.WriteByte(dfValUint)
		_ = binary.Write(buf, binary.BigEndian, uint64(x))
	case uint8:
		buf.WriteByte(dfValUint8)
		buf.WriteByte(x)
	case uint16:
		buf.WriteByte(dfValUint16)
		_ = binary.Write(buf, binary.BigEndian, x)
	case uint32:
		buf.WriteByte(dfValUint32)
		_ = binary.Write(buf, binary.BigEndian, x)
	case uint64:
		buf.WriteByte(dfValUint64)
		_ = binary.Write(buf, binary.BigEndian, x)
	case float32:
		buf.WriteByte(dfValFloat32)
		_ = binary.Write(buf, binary.BigEndian, math.Float32bits(x))
	case float64:
		buf.WriteByte(dfValFloat64)
		_ = binary.Write(buf, binary.BigEndian, math.Float64bits(x))
	case string:
		if len(x) > math.MaxUint16 {
			return false
		}
		buf.WriteByte(dfValString)
		_ = binary.Write(buf, binary.BigEndian, uint16(len(x)))
		buf.WriteString(x)
	case []byte:
		if len(x) > math.MaxUint16 {
			return false
		}
		buf.WriteByte(dfValBytes)
		_ = binary.Write(buf, binary.BigEndian, uint16(len(x)))
		buf.Write(x)
	default:
		return false
	}
	return true
}

// decodeSafeDragonflyData decodes the bounded binary format written by
// encodeSafeDragonflyData, verifying every length against remaining bytes.
func decodeSafeDragonflyData(d []byte) ([]mapValue, bool) {
	if len(d) < len(dragonflyDataMagic)+2 || !bytes.Equal(d[:len(dragonflyDataMagic)], dragonflyDataMagic) {
		return nil, false
	}
	r := d[len(dragonflyDataMagic):]
	count := int(binary.BigEndian.Uint16(r[:2]))
	r = r[2:]
	if count > maxDragonflyDataEntries || count > len(r) {
		return nil, false
	}
	out := make([]mapValue, 0, count)
	for range count {
		if len(r) < 2 {
			return nil, false
		}
		kLen := int(binary.BigEndian.Uint16(r[:2]))
		r = r[2:]
		if kLen > len(r) {
			return nil, false
		}
		key := string(r[:kLen])
		r = r[kLen:]
		val, rest, ok := readSafeDragonflyValue(r)
		if !ok {
			return nil, false
		}
		r = rest
		out = append(out, mapValue{K: key, V: val})
	}
	if len(r) != 0 {
		return nil, false
	}
	return out, true
}

func readSafeDragonflyValue(r []byte) (any, []byte, bool) {
	if len(r) < 1 {
		return nil, nil, false
	}
	tag := r[0]
	r = r[1:]
	switch tag {
	case dfValBool:
		if len(r) < 1 {
			return nil, nil, false
		}
		return r[0] != 0, r[1:], true
	case dfValInt:
		if len(r) < 8 {
			return nil, nil, false
		}
		return int(int64(binary.BigEndian.Uint64(r[:8]))), r[8:], true
	case dfValInt8:
		if len(r) < 1 {
			return nil, nil, false
		}
		return int8(r[0]), r[1:], true
	case dfValInt16:
		if len(r) < 2 {
			return nil, nil, false
		}
		return int16(binary.BigEndian.Uint16(r[:2])), r[2:], true
	case dfValInt32:
		if len(r) < 4 {
			return nil, nil, false
		}
		return int32(binary.BigEndian.Uint32(r[:4])), r[4:], true
	case dfValInt64:
		if len(r) < 8 {
			return nil, nil, false
		}
		return int64(binary.BigEndian.Uint64(r[:8])), r[8:], true
	case dfValUint:
		if len(r) < 8 {
			return nil, nil, false
		}
		return uint(binary.BigEndian.Uint64(r[:8])), r[8:], true
	case dfValUint8:
		if len(r) < 1 {
			return nil, nil, false
		}
		return r[0], r[1:], true
	case dfValUint16:
		if len(r) < 2 {
			return nil, nil, false
		}
		return binary.BigEndian.Uint16(r[:2]), r[2:], true
	case dfValUint32:
		if len(r) < 4 {
			return nil, nil, false
		}
		return binary.BigEndian.Uint32(r[:4]), r[4:], true
	case dfValUint64:
		if len(r) < 8 {
			return nil, nil, false
		}
		return binary.BigEndian.Uint64(r[:8]), r[8:], true
	case dfValFloat32:
		if len(r) < 4 {
			return nil, nil, false
		}
		return math.Float32frombits(binary.BigEndian.Uint32(r[:4])), r[4:], true
	case dfValFloat64:
		if len(r) < 8 {
			return nil, nil, false
		}
		return math.Float64frombits(binary.BigEndian.Uint64(r[:8])), r[8:], true
	case dfValString:
		if len(r) < 2 {
			return nil, nil, false
		}
		n := int(binary.BigEndian.Uint16(r[:2]))
		r = r[2:]
		if n > len(r) {
			return nil, nil, false
		}
		return string(r[:n]), r[n:], true
	case dfValBytes:
		if len(r) < 2 {
			return nil, nil, false
		}
		n := int(binary.BigEndian.Uint16(r[:2]))
		r = r[2:]
		if n > len(r) {
			return nil, nil, false
		}
		out := make([]byte, n)
		copy(out, r[:n])
		return out, r[n:], true
	default:
		return nil, nil, false
	}
}

// decodeLegacyGobDragonflyData validates a legacy gob-encoded []mapValue
// stream before handing it to encoding/gob so crafted slice or array lengths
// cannot trigger multi-megabyte saferio pre-allocations.
func decodeLegacyGobDragonflyData(d []byte) ([]mapValue, bool) {
	if !validLegacyGobStream(d) {
		return nil, false
	}
	var values []mapValue
	if err := gob.NewDecoder(bytes.NewReader(d)).Decode(&values); err != nil {
		return nil, false
	}
	if len(values) > maxDragonflyDataEntries {
		values = values[:maxDragonflyDataEntries]
	}
	return values, true
}

func validLegacyGobStream(d []byte) bool {
	rem := d
	seenValue := false
	for len(rem) > 0 {
		msgLen, rest, ok := gobReadUint(rem)
		if !ok || msgLen == 0 || msgLen > uint64(len(rest)) {
			return false
		}
		msg := rest[:msgLen]
		rem = rest[msgLen:]
		typeID, payload, ok := gobReadInt(msg)
		if !ok {
			return false
		}
		if typeID < 0 {
			if !validGobTypeDef(payload) {
				return false
			}
			continue
		}
		if seenValue || !validGobMapValueSlice(payload) {
			return false
		}
		seenValue = true
	}
	return seenValue
}

// validGobTypeDef rejects type definitions that carry huge lengths (e.g.
// ArrayType with millions of elements).
func validGobTypeDef(payload []byte) bool {
	// Reject any WireType containing an ArrayType (field 1 of wireType is ArrayT).
	if len(payload) == 0 || payload[0] == 1 {
		return false
	}
	return true
}

// validGobMapValueSlice checks that a gob-encoded []mapValue payload has a
// bounded element count and that every string/interface value fits within the
// remaining bytes, preventing gob's saferio from pre-allocating 10 MiB on a
// short crafted payload.
func validGobMapValueSlice(payload []byte) bool {
	if len(payload) == 0 || payload[0] != 0 {
		return false
	}
	count, rem, ok := gobReadUint(payload[1:])
	if !ok || count > maxDragonflyDataEntries || count > uint64(len(rem)) {
		return false
	}
	for range count {
		fieldNum := uint64(0)
		for {
			delta, rest, ok := gobReadUint(rem)
			if !ok {
				return false
			}
			rem = rest
			if delta == 0 {
				break
			}
			fieldNum += delta
			switch fieldNum {
			case 1: // K string
				n, rest2, ok := gobReadUint(rem)
				if !ok || n > uint64(len(rest2)) {
					return false
				}
				rem = rest2[n:]
			case 2: // V any (interface)
				rest2, ok := validateGobInterfaceValue(rem)
				if !ok {
					return false
				}
				rem = rest2
			default:
				return false
			}
		}
	}
	return len(rem) == 0
}

func validateGobInterfaceValue(rem []byte) ([]byte, bool) {
	nameLen, rest, ok := gobReadUint(rem)
	if !ok || nameLen > maxGobTypeNameBytes || nameLen > uint64(len(rest)) {
		return nil, false
	}
	if nameLen == 0 {
		return rest, true
	}
	typeName := string(rest[:nameLen])
	rest = rest[nameLen:]
	if strings.HasPrefix(typeName, "[") && !strings.HasPrefix(typeName, "[]") {
		return nil, false
	}
	// Interface concrete value is preceded by a positive concrete type ID
	// (no inline type definitions are expected for standard built-in types).
	concreteID, rest, ok := gobReadInt(rest)
	if !ok || concreteID <= 0 {
		return nil, false
	}
	valLen, rest, ok := gobReadUint(rest)
	if !ok || valLen > uint64(len(rest)) {
		return nil, false
	}
	valBytes := rest[:valLen]
	rest = rest[valLen:]
	if typeName == "string" || strings.HasPrefix(typeName, "[]") {
		if len(valBytes) == 0 || valBytes[0] != 0 {
			return nil, false
		}
		if elemCount, valRest, ok := gobReadUint(valBytes[1:]); !ok || elemCount > uint64(len(valRest)) {
			return nil, false
		}
	}
	return rest, true
}

func gobReadUint(b []byte) (uint64, []byte, bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	if b[0] <= 0x7f {
		return uint64(b[0]), b[1:], true
	}
	n := int(-int8(b[0]))
	if n <= 0 || n > 8 || len(b) < 1+n {
		return 0, nil, false
	}
	var v uint64
	for i := range n {
		v = (v << 8) | uint64(b[1+i])
	}
	return v, b[1+n:], true
}

func gobReadInt(b []byte) (int64, []byte, bool) {
	u, rest, ok := gobReadUint(b)
	if !ok {
		return 0, nil, false
	}
	if u&1 == 1 {
		return ^int64(u >> 1), rest, true
	}
	return int64(u >> 1), rest, true
}
