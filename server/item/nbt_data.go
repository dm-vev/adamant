package item

import (
	"bytes"
	"encoding/gob"
	"strings"
)

const (
	maxDragonflyDataEntries = 256
	maxGobTypeNameBytes     = 256
	maxGobTypeDefs          = 64
	maxGobDepth             = 16
)

const (
	gobBuiltinBool      int64 = 1
	gobBuiltinInt       int64 = 2
	gobBuiltinUint      int64 = 3
	gobBuiltinFloat     int64 = 4
	gobBuiltinBytes     int64 = 5
	gobBuiltinString    int64 = 6
	gobBuiltinComplex   int64 = 7
	gobBuiltinInterface int64 = 8
)

type gobKind uint8

const (
	gobKindInvalid gobKind = iota
	gobKindSlice
	gobKindStruct
	gobKindMap
	gobKindEncoder
)

type gobTypeInfo struct {
	kind   gobKind
	keyID  int64
	elemID int64
	fields []int64
}

type gobValidator struct {
	rem       []byte
	cur       []byte
	defs      map[int64]gobTypeInfo
	defCount  int
	sliceType int64
}

// decodeLegacyGobDragonflyData validates a gob-encoded []mapValue stream before
// handing it to encoding/gob so crafted slice, map, string, or array lengths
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
	v := gobValidator{rem: d, defs: make(map[int64]gobTypeInfo)}
	if !v.nextMsg() {
		return false
	}
	var id int64
	for {
		var ok bool
		id, ok = v.readInt()
		if !ok {
			return false
		}
		if id >= 0 {
			break
		}
		if !v.parseTypeDef(id, &v.cur) || len(v.cur) != 0 || !v.nextMsg() {
			return false
		}
	}
	if id == 0 {
		return false
	}
	v.sliceType = id
	if !v.validateMapValueSlice() {
		return false
	}
	return len(v.cur) == 0 && len(v.rem) == 0
}

func (v *gobValidator) nextMsg() bool {
	msgLen, rest, ok := gobReadUint(v.rem)
	if !ok || msgLen == 0 || msgLen > uint64(len(rest)) {
		return false
	}
	v.cur = rest[:msgLen]
	v.rem = rest[msgLen:]
	return true
}

func (v *gobValidator) readUint() (uint64, bool) {
	u, rest, ok := gobReadUint(v.cur)
	if ok {
		v.cur = rest
	}
	return u, ok
}

func (v *gobValidator) readInt() (int64, bool) {
	i, rest, ok := gobReadInt(v.cur)
	if ok {
		v.cur = rest
	}
	return i, ok
}

// parseTypeDef parses a gob wireType payload, rejecting ArrayType definitions
// and oversized field lists, and records the type structure under -negID.
func (v *gobValidator) parseTypeDef(negID int64, buf *[]byte) bool {
	if v.defCount >= maxGobTypeDefs {
		return false
	}
	v.defCount++
	typeID := -negID
	if typeID <= 0 {
		return false
	}
	var info gobTypeInfo
	fieldNum := uint64(0)
	for {
		delta, rest, ok := gobReadUint(*buf)
		if !ok {
			return false
		}
		*buf = rest
		if delta == 0 {
			break
		}
		fieldNum += delta
		if info.kind != gobKindInvalid {
			return false
		}
		switch fieldNum {
		case 1: // ArrayT — always reject to block huge fixed-size array allocations.
			return false
		case 2: // SliceT
			elemID, ok := parseGobSliceType(buf)
			if !ok {
				return false
			}
			info = gobTypeInfo{kind: gobKindSlice, elemID: elemID}
		case 3: // StructT
			fields, ok := parseGobStructType(buf)
			if !ok {
				return false
			}
			info = gobTypeInfo{kind: gobKindStruct, fields: fields}
		case 4: // MapT
			keyID, elemID, ok := parseGobMapType(buf)
			if !ok {
				return false
			}
			info = gobTypeInfo{kind: gobKindMap, keyID: keyID, elemID: elemID}
		case 5, 6, 7: // GobEncoderT, BinaryMarshalerT, TextMarshalerT
			if !skipGobCommonType(buf) {
				return false
			}
			info = gobTypeInfo{kind: gobKindEncoder}
		default:
			return false
		}
	}
	if info.kind == gobKindInvalid {
		return false
	}
	v.defs[typeID] = info
	return true
}

func skipGobCommonType(buf *[]byte) bool {
	fieldNum := uint64(0)
	for {
		delta, rest, ok := gobReadUint(*buf)
		if !ok {
			return false
		}
		*buf = rest
		if delta == 0 {
			return true
		}
		fieldNum += delta
		switch fieldNum {
		case 1: // Name string
			n, r, ok := gobReadUint(*buf)
			if !ok || n > maxGobTypeNameBytes || n > uint64(len(r)) {
				return false
			}
			*buf = r[n:]
		case 2: // Id typeId (int)
			_, r, ok := gobReadInt(*buf)
			if !ok {
				return false
			}
			*buf = r
		default:
			return false
		}
	}
}

func parseGobSliceType(buf *[]byte) (int64, bool) {
	var elemID int64
	fieldNum := uint64(0)
	for {
		delta, rest, ok := gobReadUint(*buf)
		if !ok {
			return 0, false
		}
		*buf = rest
		if delta == 0 {
			return elemID, elemID > 0
		}
		fieldNum += delta
		switch fieldNum {
		case 1:
			if !skipGobCommonType(buf) {
				return 0, false
			}
		case 2:
			id, r, ok := gobReadInt(*buf)
			if !ok {
				return 0, false
			}
			elemID = id
			*buf = r
		default:
			return 0, false
		}
	}
}

func parseGobMapType(buf *[]byte) (int64, int64, bool) {
	var keyID, elemID int64
	fieldNum := uint64(0)
	for {
		delta, rest, ok := gobReadUint(*buf)
		if !ok {
			return 0, 0, false
		}
		*buf = rest
		if delta == 0 {
			return keyID, elemID, keyID > 0 && elemID > 0
		}
		fieldNum += delta
		switch fieldNum {
		case 1:
			if !skipGobCommonType(buf) {
				return 0, 0, false
			}
		case 2:
			id, r, ok := gobReadInt(*buf)
			if !ok {
				return 0, 0, false
			}
			keyID = id
			*buf = r
		case 3:
			id, r, ok := gobReadInt(*buf)
			if !ok {
				return 0, 0, false
			}
			elemID = id
			*buf = r
		default:
			return 0, 0, false
		}
	}
}

func parseGobStructType(buf *[]byte) ([]int64, bool) {
	var fields []int64
	fieldNum := uint64(0)
	for {
		delta, rest, ok := gobReadUint(*buf)
		if !ok {
			return nil, false
		}
		*buf = rest
		if delta == 0 {
			return fields, true
		}
		fieldNum += delta
		switch fieldNum {
		case 1:
			if !skipGobCommonType(buf) {
				return nil, false
			}
		case 2:
			n, r, ok := gobReadUint(*buf)
			if !ok || n > maxDragonflyDataEntries || n > uint64(len(r)) {
				return nil, false
			}
			*buf = r
			fields = make([]int64, 0, n)
			for range n {
				fid, ok := parseGobFieldType(buf)
				if !ok {
					return nil, false
				}
				fields = append(fields, fid)
			}
		default:
			return nil, false
		}
	}
}

func parseGobFieldType(buf *[]byte) (int64, bool) {
	var typeID int64
	fieldNum := uint64(0)
	for {
		delta, rest, ok := gobReadUint(*buf)
		if !ok {
			return 0, false
		}
		*buf = rest
		if delta == 0 {
			return typeID, typeID > 0
		}
		fieldNum += delta
		switch fieldNum {
		case 1:
			n, r, ok := gobReadUint(*buf)
			if !ok || n > maxGobTypeNameBytes || n > uint64(len(r)) {
				return 0, false
			}
			*buf = r[n:]
		case 2:
			id, r, ok := gobReadInt(*buf)
			if !ok {
				return 0, false
			}
			typeID = id
			*buf = r
		default:
			return 0, false
		}
	}
}

// validateMapValueSlice checks that a gob-encoded []mapValue stream has a
// bounded element count and validates every key and interface value, handling
// inline/split type-definition messages emitted by encoding/gob for non-builtin
// types such as []string, []int, maps, and registered structs.
func (v *gobValidator) validateMapValueSlice() bool {
	if def, ok := v.defs[v.sliceType]; !ok || def.kind != gobKindSlice {
		return false
	}
	if len(v.cur) == 0 || v.cur[0] != 0 {
		return false
	}
	v.cur = v.cur[1:]
	count, ok := v.readUint()
	if !ok || count > maxDragonflyDataEntries || count > uint64(len(v.cur)+len(v.rem)) {
		return false
	}
	for range count {
		if !v.validateMapValueElement() {
			return false
		}
	}
	return true
}

func (v *gobValidator) validateMapValueElement() bool {
	fieldNum := uint64(0)
	for {
		delta, ok := v.readUint()
		if !ok {
			return false
		}
		if delta == 0 {
			return true
		}
		fieldNum += delta
		switch fieldNum {
		case 1: // K string
			n, ok := v.readUint()
			if !ok || n > uint64(len(v.cur)) {
				return false
			}
			v.cur = v.cur[n:]
		case 2: // V any (interface)
			if !v.validateInterfaceField() {
				return false
			}
		default:
			return false
		}
	}
}

func (v *gobValidator) validateInterfaceField() bool {
	nameLen, ok := v.readUint()
	if !ok || nameLen > maxGobTypeNameBytes || nameLen > uint64(len(v.cur)) {
		return false
	}
	if nameLen == 0 {
		return true
	}
	typeName := string(v.cur[:nameLen])
	v.cur = v.cur[nameLen:]
	if strings.HasPrefix(typeName, "[") && !strings.HasPrefix(typeName, "[]") {
		return false
	}
	// encoding/gob emits one or more negative type-definition messages
	// (the first inline, splitting the outer message) before the positive
	// concrete type ID when an interface value holds a non-builtin type.
	id, ok := v.readInt()
	if !ok {
		return false
	}
	for id < 0 {
		if !v.parseTypeDef(id, &v.cur) || len(v.cur) != 0 || !v.nextMsg() {
			return false
		}
		id, ok = v.readInt()
		if !ok {
			return false
		}
	}
	if id <= 0 {
		return false
	}
	valLen, ok := v.readUint()
	if !ok || valLen > uint64(len(v.cur)) {
		return false
	}
	valBytes := v.cur[:valLen]
	v.cur = v.cur[valLen:]
	return v.validateTopValue(id, valBytes, 0)
}

func (v *gobValidator) validateTopValue(id int64, valBytes []byte, depth int) bool {
	if id >= 1 && id <= 8 {
		if len(valBytes) < 2 {
			return false
		}
		rest := valBytes[1:]
		if !v.validateValueBody(id, &rest, depth) {
			return false
		}
		return len(rest) == 0
	}
	def, ok := v.defs[id]
	if !ok {
		return false
	}
	if def.kind == gobKindStruct {
		rest := valBytes
		return v.validateStructBody(def.fields, &rest, depth+1) && len(rest) == 0
	}
	if len(valBytes) < 2 {
		return false
	}
	rest := valBytes[1:]
	return v.validateValueBody(id, &rest, depth) && len(rest) == 0
}

func (v *gobValidator) validateValueBody(id int64, buf *[]byte, depth int) bool {
	if depth > maxGobDepth {
		return false
	}
	switch id {
	case gobBuiltinBool, gobBuiltinInt, gobBuiltinUint, gobBuiltinFloat:
		_, r, ok := gobReadUint(*buf)
		if !ok {
			return false
		}
		*buf = r
		return true
	case gobBuiltinComplex:
		_, r, ok := gobReadUint(*buf)
		if !ok {
			return false
		}
		_, r, ok = gobReadUint(r)
		if !ok {
			return false
		}
		*buf = r
		return true
	case gobBuiltinString, gobBuiltinBytes:
		n, r, ok := gobReadUint(*buf)
		if !ok || n > uint64(len(r)) {
			return false
		}
		*buf = r[n:]
		return true
	case gobBuiltinInterface:
		return v.validateNestedInterface(buf, depth+1)
	}
	def, ok := v.defs[id]
	if !ok {
		return false
	}
	switch def.kind {
	case gobKindEncoder:
		n, r, ok := gobReadUint(*buf)
		if !ok || n > uint64(len(r)) {
			return false
		}
		*buf = r[n:]
		return true
	case gobKindSlice:
		n, r, ok := gobReadUint(*buf)
		if !ok || n > uint64(len(r)) {
			return false
		}
		*buf = r
		for range n {
			if !v.validateValueBody(def.elemID, buf, depth+1) {
				return false
			}
		}
		return true
	case gobKindMap:
		n, r, ok := gobReadUint(*buf)
		if !ok || n > uint64(len(r)) {
			return false
		}
		*buf = r
		for range n {
			if !v.validateValueBody(def.keyID, buf, depth+1) || !v.validateValueBody(def.elemID, buf, depth+1) {
				return false
			}
		}
		return true
	case gobKindStruct:
		return v.validateStructBody(def.fields, buf, depth+1)
	default:
		return false
	}
}

func (v *gobValidator) validateStructBody(fields []int64, buf *[]byte, depth int) bool {
	if depth > maxGobDepth {
		return false
	}
	fieldIdx := -1
	for {
		delta, r, ok := gobReadUint(*buf)
		if !ok {
			return false
		}
		*buf = r
		if delta == 0 {
			return true
		}
		if delta > uint64(len(fields)) {
			return false
		}
		fieldIdx += int(delta)
		if fieldIdx < 0 || fieldIdx >= len(fields) {
			return false
		}
		if !v.validateValueBody(fields[fieldIdx], buf, depth) {
			return false
		}
	}
}

func (v *gobValidator) validateNestedInterface(buf *[]byte, depth int) bool {
	if depth > maxGobDepth {
		return false
	}
	nameLen, r, ok := gobReadUint(*buf)
	if !ok || nameLen > maxGobTypeNameBytes || nameLen > uint64(len(r)) {
		return false
	}
	if nameLen == 0 {
		*buf = r
		return true
	}
	typeName := string(r[:nameLen])
	r = r[nameLen:]
	if strings.HasPrefix(typeName, "[") && !strings.HasPrefix(typeName, "[]") {
		return false
	}
	id, r, ok := gobReadInt(r)
	if !ok || id <= 0 {
		return false
	}
	valLen, r, ok := gobReadUint(r)
	if !ok || valLen > uint64(len(r)) {
		return false
	}
	valBytes := r[:valLen]
	*buf = r[valLen:]
	return v.validateTopValue(id, valBytes, depth)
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
