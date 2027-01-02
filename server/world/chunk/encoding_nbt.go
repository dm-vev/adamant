package chunk

import (
	"bytes"
	"encoding/binary"
	"math"
)

const (
	nbtTagEnd    byte = 0
	nbtTagByte   byte = 1
	nbtTagInt16  byte = 2
	nbtTagInt32  byte = 3
	nbtTagInt64  byte = 4
	nbtTagString byte = 8
	nbtTagStruct byte = 10
)

var (
	fastNBTEntryPrefix  = []byte{nbtTagStruct, 0, 0, nbtTagString, 4, 0, 'n', 'a', 'm', 'e'}
	fastNBTStatesHeader = []byte{nbtTagStruct, 6, 0, 's', 't', 'a', 't', 'e', 's'}
	fastNBTVersionHdr   = []byte{nbtTagEnd, nbtTagInt32, 7, 0, 'v', 'e', 'r', 's', 'i', 'o', 'n'}
)

func skipFastNBTCompound(data []byte) (int, bool) {
	if len(data) < 4 || data[0] != nbtTagStruct {
		return 0, false
	}
	_, pos, ok := readFastNBTStringBytes(data, 1)
	if !ok {
		return 0, false
	}
	return skipFastNBTFields(data, pos, 0)
}

func skipFastNBTFields(data []byte, pos, depth int) (int, bool) {
	for {
		if pos >= len(data) {
			return 0, false
		}
		tag := data[pos]
		pos++
		if tag == nbtTagEnd {
			return pos, true
		}
		_, nextPos, ok := readFastNBTStringBytes(data, pos)
		if !ok {
			return 0, false
		}
		pos = nextPos
		switch tag {
		case nbtTagByte:
			pos++
		case nbtTagInt16:
			pos += 2
		case nbtTagInt32:
			pos += 4
		case nbtTagInt64:
			pos += 8
		case nbtTagString:
			_, pos, ok = readFastNBTStringBytes(data, pos)
			if !ok {
				return 0, false
			}
		case nbtTagStruct:
			if depth >= 4 {
				return 0, false
			}
			pos, ok = skipFastNBTFields(data, pos, depth+1)
			if !ok {
				return 0, false
			}
		default:
			return 0, false
		}
		if pos > len(data) {
			return 0, false
		}
	}
}

func canFastEncodeStates(states map[string]any) bool {
	for k, v := range states {
		if len(k) > math.MaxInt16 {
			return false
		}
		switch tv := v.(type) {
		case uint8, bool, int16, int32, int64:
		case string:
			if len(tv) > math.MaxInt16 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func writeFastNBTString(buf *bytes.Buffer, s string) {
	var lenBuf [2]byte
	binary.LittleEndian.PutUint16(lenBuf[:], uint16(len(s)))
	_, _ = buf.Write(lenBuf[:])
	_, _ = buf.WriteString(s)
}

func writeFastBlockEntry(buf *bytes.Buffer, e blockEntry) bool {
	if len(e.Name) > math.MaxInt16 || !canFastEncodeStates(e.State) {
		return false
	}
	_, _ = buf.Write(fastNBTEntryPrefix)
	writeFastNBTString(buf, e.Name)
	_, _ = buf.Write(fastNBTStatesHeader)
	var num [8]byte
	for k, v := range e.State {
		switch tv := v.(type) {
		case uint8:
			_ = buf.WriteByte(nbtTagByte)
			writeFastNBTString(buf, k)
			_ = buf.WriteByte(tv)
		case bool:
			_ = buf.WriteByte(nbtTagByte)
			writeFastNBTString(buf, k)
			if tv {
				_ = buf.WriteByte(1)
			} else {
				_ = buf.WriteByte(0)
			}
		case int16:
			_ = buf.WriteByte(nbtTagInt16)
			writeFastNBTString(buf, k)
			binary.LittleEndian.PutUint16(num[:2], uint16(tv))
			_, _ = buf.Write(num[:2])
		case int32:
			_ = buf.WriteByte(nbtTagInt32)
			writeFastNBTString(buf, k)
			binary.LittleEndian.PutUint32(num[:4], uint32(tv))
			_, _ = buf.Write(num[:4])
		case int64:
			_ = buf.WriteByte(nbtTagInt64)
			writeFastNBTString(buf, k)
			binary.LittleEndian.PutUint64(num[:8], uint64(tv))
			_, _ = buf.Write(num[:8])
		case string:
			_ = buf.WriteByte(nbtTagString)
			writeFastNBTString(buf, k)
			writeFastNBTString(buf, tv)
		}
	}
	_, _ = buf.Write(fastNBTVersionHdr)
	binary.LittleEndian.PutUint32(num[:4], uint32(e.Version))
	num[4] = nbtTagEnd
	_, _ = buf.Write(num[:5])
	return true
}

func readFastNBTStringBytes(data []byte, pos int) ([]byte, int, bool) {
	if pos+2 > len(data) {
		return nil, 0, false
	}
	n := int(int16(binary.LittleEndian.Uint16(data[pos : pos+2])))
	pos += 2
	if n < 0 || pos+n > len(data) {
		return nil, 0, false
	}
	return data[pos : pos+n], pos + n, true
}

func parseFastNBTStates(data []byte, pos int, scratch map[string]any) (int, map[string]any, int, bool) {
	if pos >= len(data) {
		return 0, scratch, 0, false
	}
	if data[pos] == nbtTagEnd {
		return pos + 1, scratch, 0, true
	}
	if scratch == nil {
		scratch = make(map[string]any, 4)
	} else {
		clear(scratch)
	}
	count := 0
	for {
		if pos >= len(data) {
			return 0, scratch, 0, false
		}
		tag := data[pos]
		pos++
		if tag == nbtTagEnd {
			return pos, scratch, count, true
		}
		keyBytes, nextPos, ok := readFastNBTStringBytes(data, pos)
		if !ok {
			return 0, scratch, 0, false
		}
		pos = nextPos
		var val any
		switch tag {
		case nbtTagByte:
			if pos >= len(data) {
				return 0, scratch, 0, false
			}
			val = data[pos]
			pos++
		case nbtTagInt16:
			if pos+2 > len(data) {
				return 0, scratch, 0, false
			}
			val = int16(binary.LittleEndian.Uint16(data[pos : pos+2]))
			pos += 2
		case nbtTagInt32:
			if pos+4 > len(data) {
				return 0, scratch, 0, false
			}
			val = int32(binary.LittleEndian.Uint32(data[pos : pos+4]))
			pos += 4
		case nbtTagInt64:
			if pos+8 > len(data) {
				return 0, scratch, 0, false
			}
			val = int64(binary.LittleEndian.Uint64(data[pos : pos+8]))
			pos += 8
		case nbtTagString:
			sBytes, np, ok := readFastNBTStringBytes(data, pos)
			if !ok {
				return 0, scratch, 0, false
			}
			val = string(sBytes)
			pos = np
		default:
			return 0, scratch, 0, false
		}
		key := string(keyBytes)
		if _, dup := scratch[key]; dup {
			return 0, scratch, 0, false
		}
		scratch[key] = val
		count++
	}
}

func tryDecodeFastBlockEntry(buf *bytes.Buffer, blocks BlockRegistry, scratch map[string]any) (uint32, map[string]any, bool) {
	data := buf.Bytes()
	if len(data) < 4 || data[0] != nbtTagStruct {
		return 0, scratch, false
	}
	_, pos, ok := readFastNBTStringBytes(data, 1)
	if !ok {
		return 0, scratch, false
	}
	var (
		nameBytes  []byte
		version    int32
		stateCount int
		hasName    bool
		hasVersion bool
		hasStates  bool
	)
	for {
		if pos >= len(data) {
			return 0, scratch, false
		}
		tag := data[pos]
		pos++
		if tag == nbtTagEnd {
			break
		}
		keyBytes, nextPos, ok := readFastNBTStringBytes(data, pos)
		if !ok {
			return 0, scratch, false
		}
		pos = nextPos
		switch string(keyBytes) {
		case "name":
			if tag != nbtTagString || hasName {
				return 0, scratch, false
			}
			nameBytes, pos, ok = readFastNBTStringBytes(data, pos)
			if !ok {
				return 0, scratch, false
			}
			hasName = true
		case "version":
			if tag != nbtTagInt32 || hasVersion || pos+4 > len(data) {
				return 0, scratch, false
			}
			version = int32(binary.LittleEndian.Uint32(data[pos : pos+4]))
			pos += 4
			hasVersion = true
		case "states":
			if tag != nbtTagStruct || hasStates {
				return 0, scratch, false
			}
			pos, scratch, stateCount, ok = parseFastNBTStates(data, pos, scratch)
			if !ok {
				return 0, scratch, false
			}
			hasStates = true
		default:
			return 0, scratch, false
		}
	}
	if !hasName || !hasVersion || !hasStates || version != CurrentBlockVersion {
		return 0, scratch, false
	}
	if len(derivedProperties[string(nameBytes)]) != 0 {
		return 0, scratch, false
	}
	var props map[string]any
	if stateCount != 0 {
		props = scratch
	}
	rid, ok := blocks.StateToRuntimeID(string(nameBytes), props)
	if !ok {
		return 0, scratch, false
	}
	_, canonical, found := blocks.RuntimeIDToState(rid)
	if found {
		if len(canonical) != stateCount {
			return 0, scratch, false
		}
		for key := range canonical {
			if _, supplied := props[key]; !supplied {
				return 0, scratch, false
			}
		}
	}
	buf.Next(pos)
	return rid, scratch, true
}
