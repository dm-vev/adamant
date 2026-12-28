package nbt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"reflect"
	"sync"
	"unsafe"
)

// maxReflectArrayLen bounds the length passed to reflect.ArrayOf so untrusted
// inputs cannot permanently leak array types in the Go runtime type cache.
// Longer NBT arrays are decoded as slices when targeting any.
const maxReflectArrayLen = 256

// defaultMaxNetworkElements is the default MaxElements budget applied to
// NetworkLittleEndian decoders and Unmarshal calls when MaxElements is unset.
const defaultMaxNetworkElements = 262144

// ErrMaxElements is returned when a Decoder exceeds its configured MaxElements budget.
var ErrMaxElements = errors.New("nbt: maximum element count exceeded")

// Decoder reads NBT objects from an NBT input stream.
type Decoder struct {
	// Encoding is the variant to use for decoding the NBT passed. By default, the variant is set to
	// NetworkLittleEndian, which is the variant used for network NBT.
	Encoding Encoding
	// AllowZero, when set to true, prevents an error from being returned if the
	// first byte read from an io.Reader is 0x00 (TAG_End). This kind of data is
	// technically invalid, but some implementations do this to represent an
	// empty NBT tree.
	AllowZero bool
	// MaxElements, when positive, bounds the total number of tags and list
	// elements decoded by a single Decode call to stop heap amplification from
	// lists of empty compounds.
	MaxElements int

	r        offsetReader
	depth    int
	elements int
	encKind  encodingKind
	strCache *stringCache
}

func (d *Decoder) consumeElements(n int) error {
	if d.MaxElements <= 0 {
		return nil
	}
	if n < 0 || d.elements > d.MaxElements-n {
		return ErrMaxElements
	}
	d.elements += n
	return nil
}

func (d *Decoder) isNetworkEncoding() bool {
	return d.encKind == encNetworkLittleEndian || d.encKind == encNetworkBigEndian
}

func (d *Decoder) checkNetworkBytes(n int64) error {
	if !d.isNetworkEncoding() {
		return nil
	}
	off := d.r.offset()
	if off >= maximumNetworkOffset || n > maximumNetworkOffset-off {
		return MaximumBytesReadError{}
	}
	return nil
}

func (d *Decoder) minListElemSize(listType tagType) int64 {
	switch listType {
	case tagByte:
		return 1
	case tagInt16:
		return 2
	case tagInt32:
		if d.encKind == encNetworkLittleEndian {
			return 1
		}
		return 4
	case tagInt64:
		if d.encKind == encNetworkLittleEndian {
			return 1
		}
		return 8
	case tagFloat32:
		return 4
	case tagFloat64:
		return 8
	case tagString:
		if d.encKind == encNetworkLittleEndian {
			return 1
		}
		return 2
	case tagStruct:
		return 1
	case tagSlice:
		if d.encKind == encNetworkLittleEndian {
			return 2
		}
		return 5
	case tagByteArray, tagInt32Array, tagInt64Array:
		if d.encKind == encNetworkLittleEndian {
			return 1
		}
		return 4
	default:
		return 1
	}
}

func (d *Decoder) checkGenericListBudget(listType tagType, length int32) error {
	if listType == tagEnd && length > 0 {
		return UnexpectedTagError{Off: d.r.offset(), TagType: listType}
	}
	return d.checkNetworkBytes(int64(length) * d.minListElemSize(listType))
}

func (d *Decoder) checkArrayBudget(length int32, elemSize int64) error {
	if length < 0 {
		return BufferOverrunError{Op: "Array"}
	}
	if err := d.checkNetworkBytes(int64(length) * elemSize); err != nil {
		return err
	}
	return d.consumeElements(int(length))
}

func (d *Decoder) readInt32ListChecked() ([]int32, error) {
	n, err := d.readInt32()
	if err != nil || n < 0 {
		return nil, BufferOverrunError{Op: "Int32Slice"}
	}
	elemSize := int64(4)
	if d.encKind == encNetworkLittleEndian {
		elemSize = 1
	}
	if err := d.checkArrayBudget(n, elemSize); err != nil {
		return nil, err
	}
	return d.readInt32SlicePayload(n)
}

func (d *Decoder) readInt32SlicePayload(n int32) ([]int32, error) {
	if d.encKind == encNetworkLittleEndian {
		c, err := d.r.capacity(int64(n), 1)
		if err != nil {
			return nil, BufferOverrunError{Op: "Int32Slice"}
		}
		m := make([]int32, 0, c)
		for range n {
			if d.r.offset() >= maximumNetworkOffset {
				return nil, MaximumBytesReadError{}
			}
			x, err := d.readInt32()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int32Slice"}
			}
			m = append(m, x)
		}
		return m, nil
	}
	b, err := d.r.fixed(int64(n) * 4)
	if err != nil {
		return nil, BufferOverrunError{Op: "Int32Slice"}
	}
	s := make([]int32, int(n))
	if d.encKind == encBigEndian || d.encKind == encNetworkBigEndian {
		for i := range s {
			s[i] = int32(binary.BigEndian.Uint32(b[i*4:]))
		}
	} else {
		for i := range s {
			s[i] = int32(binary.LittleEndian.Uint32(b[i*4:]))
		}
	}
	return s, nil
}

func (d *Decoder) readInt64ListChecked() ([]int64, error) {
	n, err := d.readInt32()
	if err != nil || n < 0 {
		return nil, BufferOverrunError{Op: "Int64Slice"}
	}
	elemSize := int64(8)
	if d.encKind == encNetworkLittleEndian {
		elemSize = 1
	}
	if err := d.checkArrayBudget(n, elemSize); err != nil {
		return nil, err
	}
	return d.readInt64SlicePayload(n)
}

func (d *Decoder) readInt64SlicePayload(n int32) ([]int64, error) {
	if d.encKind == encNetworkLittleEndian {
		c, err := d.r.capacity(int64(n), 1)
		if err != nil {
			return nil, BufferOverrunError{Op: "Int64Slice"}
		}
		m := make([]int64, 0, c)
		for range n {
			if d.r.offset() >= maximumNetworkOffset {
				return nil, MaximumBytesReadError{}
			}
			x, err := d.readInt64()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int64Slice"}
			}
			m = append(m, x)
		}
		return m, nil
	}
	b, err := d.r.fixed(int64(n) * 8)
	if err != nil {
		return nil, BufferOverrunError{Op: "Int64Slice"}
	}
	s := make([]int64, int(n))
	if d.encKind == encBigEndian || d.encKind == encNetworkBigEndian {
		for i := range s {
			s[i] = int64(binary.BigEndian.Uint64(b[i*8:]))
		}
	} else {
		for i := range s {
			s[i] = int64(binary.LittleEndian.Uint64(b[i*8:]))
		}
	}
	return s, nil
}

type stringCache struct {
	keys      [64]string
	vals      [32]string
	dirtyKeys uint64
	dirtyVals uint32
}

func (c *stringCache) reset() {
	for m := c.dirtyKeys; m != 0; m &= m - 1 {
		c.keys[bits.TrailingZeros64(m)] = ""
	}
	c.dirtyKeys = 0
	for m := c.dirtyVals; m != 0; m &= m - 1 {
		c.vals[bits.TrailingZeros32(m)] = ""
	}
	c.dirtyVals = 0
}

type decodeState struct {
	dec   Decoder
	cache stringCache
}

var decodeStatePool = sync.Pool{
	New: func() any {
		s := &decodeState{}
		s.dec.strCache = &s.cache
		return s
	},
}

var stringCachePool = sync.Pool{
	New: func() any {
		return &stringCache{}
	},
}

var mapStringAnyType = reflect.TypeOf(map[string]any(nil))

// NewDecoder returns a new Decoder for the input stream reader passed.
func NewDecoder(r io.Reader) *Decoder {
	dec := &Decoder{Encoding: NetworkLittleEndian, MaxElements: defaultMaxNetworkElements}
	initOffsetReader(&dec.r, r)
	return dec
}

// NewDecoderWithEncoding returns a new Decoder for the input stream reader passed with a specific encoding.
func NewDecoderWithEncoding(r io.Reader, encoding Encoding) *Decoder {
	dec := &Decoder{Encoding: encoding}
	if encodingKindOf(encoding) == encNetworkLittleEndian {
		dec.MaxElements = defaultMaxNetworkElements
	}
	initOffsetReader(&dec.r, r)
	return dec
}

// Decode reads the next NBT object from the input stream and stores it into the pointer to an object passed.
// See the Unmarshal docs for the conversion between NBT tags to Go types.
func (d *Decoder) Decode(v any) error {
	if v == nil {
		return NonPointerTypeError{ActualType: nil}
	}
	d.depth = 0
	d.elements = 0
	d.encKind = encodingKindOf(d.Encoding)
	switch dst := v.(type) {
	case *map[string]any:
		if dst != nil {
			return d.decodeRootMapAny(dst)
		}
	case *any:
		if dst != nil {
			return d.decodeRootAny(dst)
		}
	}
	val := reflect.ValueOf(v)
	if val.Kind() != reflect.Pointer || val.IsNil() {
		return NonPointerTypeError{ActualType: val.Type()}
	}
	t, tagName, err := d.tag()
	if err != nil {
		return err
	}
	if t == tagEnd && d.AllowZero {
		return nil
	}
	elem := val.Elem()
	if t == tagStruct && elem.Kind() == reflect.Struct {
		d.depth++
		if err := d.decodeStructPtr(elem.Addr().UnsafePointer(), getStructInfo(elem.Type()), tagName); err != nil {
			return err
		}
		d.depth--
		return nil
	}
	return d.unmarshalTag(elem, t, tagName)
}

// Unmarshal decodes a slice of NBT data into a pointer to a Go values passed. Marshal will use the
// NetworkLittleEndian encoding by default. To use a specific encoding, use UnmarshalEncoding.
//
// The Go value passed must be a pointer to a value. Anything else will return an error before decoding.
// The following NBT tags are decoded in the Go value passed as such:
//
//	TAG_Byte: byte/uint8(/any) or bool
//	TAG_Short: int16(/any)
//	TAG_Int: int32(/any)
//	TAG_Long: int64(/any)
//	TAG_Float: float32(/any)
//	TAG_Double: float64(/any)
//	TAG_ByteArray: [...]byte(/any) (The value must be a byte array, not a slice)
//	TAG_String: string(/any)
//	TAG_List: []any(/any) (The value type of the slice may vary. Depending on the type of
//	          values in the List tag, it might be of the type of any of the other tags, such as []int64.
//
// TAG_Compound: struct{...}/map[string]any(/any)
// TAG_IntArray: [...]int32(/any) (The value must be an int32 array, not a slice)
// TAG_LongArray: [...]int64(/any) (The value must be an int64 array, not a slice)
//
// Unmarshal returns an error if the data is decoded into a struct and the struct does not have all fields
// that the matching TAG_Compound in the NBT has, in order to prevent the loss of data. For varying data, the
// data should be decoded into a map.
// Nil maps and slices are initialised and filled out automatically by Unmarshal.
//
// Unmarshal accepts struct fields with the 'nbt' struct tag. The 'nbt' struct tag allows setting the name of
// a field that some tag should be decoded in. Setting the struct tag to '-' means that field will never be
// filled by the decoding of the data passed.
func Unmarshal(data []byte, v any) error {
	return UnmarshalEncoding(data, v, NetworkLittleEndian)
}

// UnmarshalEncoding decodes a slice of NBT data into a pointer to a Go values passed using the NBT encoding
// passed. Its functionality is identical to that of Unmarshal, except that it allows a specific encoding.
func UnmarshalEncoding(data []byte, v any, encoding Encoding) error {
	s := decodeStatePool.Get().(*decodeState)
	s.dec.Encoding = encoding
	s.dec.AllowZero = false
	if encodingKindOf(encoding) == encNetworkLittleEndian {
		s.dec.MaxElements = defaultMaxNetworkElements
	} else {
		s.dec.MaxElements = 0
	}
	s.dec.depth = 0
	s.dec.elements = 0
	s.dec.r.off = 0
	s.dec.r.initSlice(data)
	err := s.dec.Decode(v)
	s.dec.Encoding = nil
	s.dec.r.rem = nil
	s.cache.reset()
	decodeStatePool.Put(s)
	return err
}

// These types are initialised once and re-used for each Unmarshal call.
var stringType = reflect.TypeOf("")
var byteType = reflect.TypeOf(byte(0))
var int32Type = reflect.TypeOf(int32(0))
var int64Type = reflect.TypeOf(int64(0))

func (d *Decoder) decodeRootMapAny(dst *map[string]any) error {
	t, tagName, err := d.tag()
	if err != nil {
		return err
	}
	if t == tagEnd && d.AllowZero {
		if *dst == nil {
			*dst = make(map[string]any)
		} else {
			clear(*dst)
		}
		return nil
	}
	if t != tagStruct {
		return d.unmarshalTag(reflect.ValueOf(dst).Elem(), t, tagName)
	}
	var borrowed *stringCache
	if d.strCache == nil {
		borrowed = stringCachePool.Get().(*stringCache)
		d.strCache = borrowed
	}
	d.depth++
	m, err := d.unmarshalCompoundAny()
	if borrowed != nil {
		borrowed.reset()
		d.strCache = nil
		stringCachePool.Put(borrowed)
	}
	if err != nil {
		return err
	}
	d.depth--
	*dst = m
	return nil
}

func (d *Decoder) decodeRootAny(dst *any) error {
	t, _, err := d.tag()
	if err != nil {
		return err
	}
	if t == tagEnd && d.AllowZero {
		return nil
	}
	var borrowed *stringCache
	if d.strCache == nil {
		borrowed = stringCachePool.Get().(*stringCache)
		d.strCache = borrowed
	}
	v, err := d.unmarshalAny(t)
	if borrowed != nil {
		borrowed.reset()
		d.strCache = nil
		stringCachePool.Put(borrowed)
	}
	if err != nil {
		return err
	}
	*dst = v
	return nil
}

func (d *Decoder) readInt16() (int16, error) {
	switch d.encKind {
	case encLittleEndian, encNetworkLittleEndian:
		return littleEndian{}.Int16(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Int16(&d.r)
	default:
		return d.Encoding.Int16(&d.r)
	}
}

func (d *Decoder) readInt32() (int32, error) {
	switch d.encKind {
	case encLittleEndian:
		return littleEndian{}.Int32(&d.r)
	case encNetworkLittleEndian:
		return networkLittleEndian{}.Int32(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Int32(&d.r)
	default:
		return d.Encoding.Int32(&d.r)
	}
}

func (d *Decoder) readInt64() (int64, error) {
	switch d.encKind {
	case encLittleEndian:
		return littleEndian{}.Int64(&d.r)
	case encNetworkLittleEndian:
		return networkLittleEndian{}.Int64(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Int64(&d.r)
	default:
		return d.Encoding.Int64(&d.r)
	}
}

func (d *Decoder) readFloat32() (float32, error) {
	switch d.encKind {
	case encLittleEndian, encNetworkLittleEndian:
		return littleEndian{}.Float32(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Float32(&d.r)
	default:
		return d.Encoding.Float32(&d.r)
	}
}

func (d *Decoder) readFloat64() (float64, error) {
	switch d.encKind {
	case encLittleEndian, encNetworkLittleEndian:
		return littleEndian{}.Float64(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Float64(&d.r)
	default:
		return d.Encoding.Float64(&d.r)
	}
}

func (d *Decoder) readString() (string, error) {
	switch d.encKind {
	case encLittleEndian:
		return littleEndian{}.String(&d.r)
	case encNetworkLittleEndian:
		return networkLittleEndian{}.String(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.String(&d.r)
	default:
		return d.Encoding.String(&d.r)
	}
}

func (d *Decoder) readStringBytes() ([]byte, error) {
	switch d.encKind {
	case encLittleEndian:
		return littleEndian{}.stringBytes(&d.r)
	case encNetworkLittleEndian:
		return networkLittleEndian{}.stringBytes(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.stringBytes(&d.r)
	default:
		s, err := d.Encoding.String(&d.r)
		if err != nil {
			return nil, err
		}
		return []byte(s), nil
	}
}

func (d *Decoder) readInternedKey() (string, error) {
	b, err := d.readStringBytes()
	if err != nil {
		return "", err
	}
	n := len(b)
	if n == 0 {
		return "", nil
	}
	if n == 1 {
		return string(b), nil
	}
	if s, ok := lookupStaticKey(b); ok {
		return s, nil
	}
	if d.depth > 1 {
		if sc := d.strCache; sc != nil && n <= 32 {
			h := staticHashBytes(b)
			idx := h >> 26
			if cached := sc.keys[idx]; len(cached) == n && cached == string(b) {
				return cached, nil
			}
			s := string(b)
			sc.keys[idx] = s
			sc.dirtyKeys |= uint64(1) << idx
			return s, nil
		}
	}
	return string(b), nil
}

func (d *Decoder) readInternedVal() (string, error) {
	b, err := d.readStringBytes()
	if err != nil {
		return "", err
	}
	n := len(b)
	if n == 0 {
		return "", nil
	}
	if n == 1 {
		return string(b), nil
	}
	if s, ok := lookupStaticVal(b); ok {
		return s, nil
	}
	if sc := d.strCache; sc != nil && n <= 32 {
		h := staticHashBytes(b)
		idx := h >> 27
		if cached := sc.vals[idx]; len(cached) == n && cached == string(b) {
			return cached, nil
		}
		s := string(b)
		sc.vals[idx] = s
		sc.dirtyVals |= uint32(1) << idx
		return s, nil
	}
	return string(b), nil
}

func (d *Decoder) readInt32Slice() ([]int32, error) {
	switch d.encKind {
	case encLittleEndian:
		return littleEndian{}.Int32Slice(&d.r)
	case encNetworkLittleEndian:
		return networkLittleEndian{}.Int32Slice(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Int32Slice(&d.r)
	default:
		return d.Encoding.Int32Slice(&d.r)
	}
}

func (d *Decoder) readInt64Slice() ([]int64, error) {
	switch d.encKind {
	case encLittleEndian:
		return littleEndian{}.Int64Slice(&d.r)
	case encNetworkLittleEndian:
		return networkLittleEndian{}.Int64Slice(&d.r)
	case encBigEndian, encNetworkBigEndian:
		return bigEndian{}.Int64Slice(&d.r)
	default:
		return d.Encoding.Int64Slice(&d.r)
	}
}

// unmarshalCompoundAny decodes a TAG_Compound directly into a freshly allocated map[string]any without reflection.
func (d *Decoder) unmarshalCompoundAny() (map[string]any, error) {
	hint := 0
	if d.depth == 1 {
		if rem := len(d.r.rem); rem >= 400 {
			hint = 32
		} else if rem >= 120 {
			hint = 16
		} else if rem >= 32 {
			hint = 8
		}
	}
	m := make(map[string]any, hint)
	for {
		nestedTagType, nestedTagName, err := d.tagInterned()
		if err != nil {
			return nil, err
		}
		if !nestedTagType.IsValid() {
			return nil, UnknownTagError{Off: d.r.offset(), Op: "Map", TagType: nestedTagType}
		}
		if nestedTagType == tagEnd {
			return m, nil
		}
		val, err := d.unmarshalAny(nestedTagType)
		if err != nil {
			return nil, err
		}
		m[nestedTagName] = val
	}
}

// unmarshalAny decodes a tag of type t directly into a Go any value without reflection (except for rare array lengths).
func (d *Decoder) unmarshalAny(t tagType) (any, error) {
	switch t {
	case tagByte:
		v, err := d.r.readByte()
		if err != nil {
			return nil, BufferOverrunError{Op: "Byte"}
		}
		return v, nil
	case tagInt16:
		v, err := d.readInt16()
		if err != nil {
			return nil, err
		}
		return boxInt16(v), nil
	case tagInt32:
		v, err := d.readInt32()
		if err != nil {
			return nil, err
		}
		return boxInt32(v), nil
	case tagInt64:
		v, err := d.readInt64()
		if err != nil {
			return nil, err
		}
		return boxInt64(v), nil
	case tagFloat32:
		v, err := d.readFloat32()
		if err != nil {
			return nil, err
		}
		return boxFloat32(v), nil
	case tagFloat64:
		v, err := d.readFloat64()
		if err != nil {
			return nil, err
		}
		return boxFloat64(v), nil
	case tagString:
		return d.readInternedVal()
	case tagSlice:
		return d.unmarshalSliceAny()
	case tagStruct:
		d.depth++
		m, err := d.unmarshalCompoundAny()
		if err != nil {
			return nil, err
		}
		d.depth--
		return m, nil
	case tagByteArray:
		return d.unmarshalByteArrayAny()
	case tagInt32Array:
		return d.unmarshalInt32ArrayAny()
	case tagInt64Array:
		return d.unmarshalInt64ArrayAny()
	case tagEnd:
		return nil, UnexpectedTagError{Off: d.r.offset(), TagType: tagEnd}
	default:
		return nil, UnknownTagError{Off: d.r.offset(), TagType: t, Op: "Match"}
	}
}

func (d *Decoder) unmarshalByteArrayAny() (any, error) {
	length, err := d.readInt32()
	if err != nil {
		return nil, err
	}
	if length < 0 {
		return nil, BufferOverrunError{Op: "ByteArray"}
	}
	if err := d.checkArrayBudget(length, 1); err != nil {
		return nil, err
	}
	switch length {
	case 0:
		return [0]byte{}, nil
	case 4:
		if d.r.hasBytes(4) {
			var a [4]byte
			_ = d.r.readInto(a[:])
			return a, nil
		}
	case 8:
		if d.r.hasBytes(8) {
			var a [8]byte
			_ = d.r.readInto(a[:])
			return a, nil
		}
	case 16:
		if d.r.hasBytes(16) {
			var a [16]byte
			_ = d.r.readInto(a[:])
			return a, nil
		}
	}
	if int(length) > maxReflectArrayLen {
		b, err := d.r.fixed(int64(length))
		if err != nil {
			return nil, BufferOverrunError{Op: "ByteArray"}
		}
		return ByteArray(b), nil
	}
	if d.r.hasBytes(int64(length)) {
		arr := reflect.New(reflect.ArrayOf(int(length), byteType))
		_ = d.r.readInto(unsafe.Slice((*byte)(arr.UnsafePointer()), int(length)))
		return arr.Elem().Interface(), nil
	}
	b, err := d.r.fixed(int64(length))
	if err != nil {
		return nil, BufferOverrunError{Op: "ByteArray"}
	}
	value := reflect.New(reflect.ArrayOf(int(length), byteType)).Elem()
	reflect.Copy(value, reflect.ValueOf(b))
	return value.Interface(), nil
}

func (d *Decoder) unmarshalInt32ArrayAny() (any, error) {
	n, err := d.readInt32()
	if err != nil || n < 0 {
		return nil, BufferOverrunError{Op: "Int32Slice"}
	}
	elemSize := int64(4)
	if d.encKind == encNetworkLittleEndian {
		elemSize = 1
	}
	if err := d.checkArrayBudget(n, elemSize); err != nil {
		return nil, err
	}
	if n == 4 {
		var a [4]int32
		for i := range a {
			x, err := d.readInt32()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int32Slice"}
			}
			a[i] = x
		}
		return a, nil
	}
	if d.encKind == encNetworkLittleEndian {
		c, err := d.r.capacity(int64(n), 1)
		if err != nil {
			return nil, BufferOverrunError{Op: "Int32Slice"}
		}
		s := make([]int32, 0, c)
		for range n {
			if d.r.offset() >= maximumNetworkOffset {
				return nil, MaximumBytesReadError{}
			}
			x, err := d.readInt32()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int32Slice"}
			}
			s = append(s, x)
		}
		if len(s) > maxReflectArrayLen {
			return Int32Array(s), nil
		}
		value := reflect.New(reflect.ArrayOf(len(s), int32Type)).Elem()
		reflect.Copy(value, reflect.ValueOf(s))
		return value.Interface(), nil
	}
	if int(n) > maxReflectArrayLen {
		b, err := d.r.fixed(int64(n) * 4)
		if err != nil {
			return nil, BufferOverrunError{Op: "Int32Slice"}
		}
		s := make([]int32, int(n))
		if d.encKind == encBigEndian || d.encKind == encNetworkBigEndian {
			for i := range s {
				s[i] = int32(binary.BigEndian.Uint32(b[i*4:]))
			}
		} else {
			for i := range s {
				s[i] = int32(binary.LittleEndian.Uint32(b[i*4:]))
			}
		}
		return Int32Array(s), nil
	}
	if d.r.hasBytes(int64(n) * 4) {
		arr := reflect.New(reflect.ArrayOf(int(n), int32Type))
		dst := unsafe.Slice((*int32)(arr.UnsafePointer()), int(n))
		for i := range dst {
			x, err := d.readInt32()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int32Slice"}
			}
			dst[i] = x
		}
		return arr.Elem().Interface(), nil
	}
	b, err := d.r.fixed(int64(n) * 4)
	if err != nil {
		return nil, BufferOverrunError{Op: "Int32Slice"}
	}
	if n == 0 {
		return [0]int32{}, nil
	}
	arr := reflect.New(reflect.ArrayOf(int(n), int32Type))
	dst := unsafe.Slice((*int32)(arr.UnsafePointer()), int(n))
	if d.encKind == encBigEndian || d.encKind == encNetworkBigEndian {
		for i := range dst {
			dst[i] = int32(binary.BigEndian.Uint32(b[i*4:]))
		}
	} else {
		for i := range dst {
			dst[i] = int32(binary.LittleEndian.Uint32(b[i*4:]))
		}
	}
	return arr.Elem().Interface(), nil
}

func (d *Decoder) unmarshalInt64ArrayAny() (any, error) {
	n, err := d.readInt32()
	if err != nil || n < 0 {
		return nil, BufferOverrunError{Op: "Int64Slice"}
	}
	elemSize := int64(8)
	if d.encKind == encNetworkLittleEndian {
		elemSize = 1
	}
	if err := d.checkArrayBudget(n, elemSize); err != nil {
		return nil, err
	}
	if n == 2 {
		var a [2]int64
		for i := range a {
			x, err := d.readInt64()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int64Slice"}
			}
			a[i] = x
		}
		return a, nil
	}
	if d.encKind == encNetworkLittleEndian {
		c, err := d.r.capacity(int64(n), 1)
		if err != nil {
			return nil, BufferOverrunError{Op: "Int64Slice"}
		}
		s := make([]int64, 0, c)
		for range n {
			if d.r.offset() >= maximumNetworkOffset {
				return nil, MaximumBytesReadError{}
			}
			x, err := d.readInt64()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int64Slice"}
			}
			s = append(s, x)
		}
		if len(s) > maxReflectArrayLen {
			return Int64Array(s), nil
		}
		value := reflect.New(reflect.ArrayOf(len(s), int64Type)).Elem()
		reflect.Copy(value, reflect.ValueOf(s))
		return value.Interface(), nil
	}
	if int(n) > maxReflectArrayLen {
		b, err := d.r.fixed(int64(n) * 8)
		if err != nil {
			return nil, BufferOverrunError{Op: "Int64Slice"}
		}
		s := make([]int64, int(n))
		if d.encKind == encBigEndian || d.encKind == encNetworkBigEndian {
			for i := range s {
				s[i] = int64(binary.BigEndian.Uint64(b[i*8:]))
			}
		} else {
			for i := range s {
				s[i] = int64(binary.LittleEndian.Uint64(b[i*8:]))
			}
		}
		return Int64Array(s), nil
	}
	if d.r.hasBytes(int64(n) * 8) {
		arr := reflect.New(reflect.ArrayOf(int(n), int64Type))
		dst := unsafe.Slice((*int64)(arr.UnsafePointer()), int(n))
		for i := range dst {
			x, err := d.readInt64()
			if err != nil {
				return nil, BufferOverrunError{Op: "Int64Slice"}
			}
			dst[i] = x
		}
		return arr.Elem().Interface(), nil
	}
	b, err := d.r.fixed(int64(n) * 8)
	if err != nil {
		return nil, BufferOverrunError{Op: "Int64Slice"}
	}
	if n == 0 {
		return [0]int64{}, nil
	}
	arr := reflect.New(reflect.ArrayOf(int(n), int64Type))
	dst := unsafe.Slice((*int64)(arr.UnsafePointer()), int(n))
	if d.encKind == encBigEndian || d.encKind == encNetworkBigEndian {
		for i := range dst {
			dst[i] = int64(binary.BigEndian.Uint64(b[i*8:]))
		}
	} else {
		for i := range dst {
			dst[i] = int64(binary.LittleEndian.Uint64(b[i*8:]))
		}
	}
	return arr.Elem().Interface(), nil
}

func (d *Decoder) unmarshalSliceAny() (any, error) {
	if d.depth >= maximumNestingDepth {
		return nil, MaximumDepthReachedError{}
	}
	if err := d.checkNetworkBytes(0); err != nil {
		return nil, err
	}
	d.depth++
	listTypeByte, err := d.r.readByte()
	if err != nil {
		return nil, BufferOverrunError{Op: "Slice"}
	}
	listType := tagType(listTypeByte)
	if !listType.IsValid() {
		return nil, UnknownTagError{Off: d.r.offset(), TagType: listType, Op: "Slice"}
	}
	switch listType {
	case tagByte:
		length, err := d.readInt32()
		if err != nil || length < 0 {
			return nil, BufferOverrunError{Op: "ByteSlice"}
		}
		if err := d.checkArrayBudget(length, 1); err != nil {
			return nil, err
		}
		if length == 0 {
			d.depth--
			return emptyAnySlice, nil
		}
		b, err := d.r.fixed(int64(length))
		if err != nil {
			return nil, BufferOverrunError{Op: "ByteSlice"}
		}
		d.depth--
		return b, nil
	case tagInt32:
		s, err := d.readInt32ListChecked()
		if err != nil {
			return nil, err
		}
		d.depth--
		return s, nil
	case tagInt64:
		s, err := d.readInt64ListChecked()
		if err != nil {
			return nil, err
		}
		d.depth--
		return s, nil
	default:
		length, err := d.readInt32()
		if err != nil {
			return nil, err
		}
		if length == 0 {
			d.depth--
			return emptyAnySlice, nil
		}
		s, err := d.unmarshalGenericSliceAny(listType, length)
		if err != nil {
			return nil, err
		}
		d.depth--
		return s, nil
	}
}

func (d *Decoder) unmarshalGenericSliceAny(listType tagType, length int32) ([]any, error) {
	if length < 0 {
		return nil, BufferOverrunError{Op: "Slice"}
	}
	if err := d.checkGenericListBudget(listType, length); err != nil {
		return nil, err
	}
	n, err := d.r.capacity(int64(length), d.minListElemSize(listType))
	if err != nil {
		return nil, BufferOverrunError{Op: "Slice"}
	}
	if err := d.consumeElements(int(length)); err != nil {
		return nil, err
	}
	s := make([]any, 0, n)
	switch listType {
	case tagStruct:
		for range length {
			d.depth++
			m, err := d.unmarshalCompoundAny()
			if err != nil {
				return nil, err
			}
			d.depth--
			s = append(s, m)
		}
	case tagFloat32:
		for range length {
			v, err := d.readFloat32()
			if err != nil {
				return nil, err
			}
			s = append(s, boxFloat32(v))
		}
	case tagString:
		for range length {
			if d.isNetworkEncoding() && d.r.offset() >= maximumNetworkOffset {
				return nil, MaximumBytesReadError{}
			}
			v, err := d.readInternedVal()
			if err != nil {
				return nil, err
			}
			s = append(s, v)
		}
	case tagInt16:
		for range length {
			v, err := d.readInt16()
			if err != nil {
				return nil, err
			}
			s = append(s, boxInt16(v))
		}
	case tagFloat64:
		for range length {
			v, err := d.readFloat64()
			if err != nil {
				return nil, err
			}
			s = append(s, boxFloat64(v))
		}
	default:
		for range length {
			v, err := d.unmarshalAny(listType)
			if err != nil {
				return nil, err
			}
			s = append(s, v)
		}
	}
	return s, nil
}

// tag reads a tag from the decoder, and its name if the tag type is not a TAG_End.
func (d *Decoder) tag() (t tagType, tagName string, err error) {
	if d.depth >= maximumNestingDepth {
		return 0, "", MaximumDepthReachedError{}
	}
	if d.r.offset() >= maximumNetworkOffset && (d.encKind == encNetworkLittleEndian || d.encKind == encNetworkBigEndian) {
		return 0, "", MaximumBytesReadError{}
	}
	if err := d.consumeElements(1); err != nil {
		return 0, "", err
	}
	tagTypeByte, err := d.r.readByte()
	if err != nil {
		return 0, "", BufferOverrunError{Op: "ReadTag"}
	}
	t = tagType(tagTypeByte)
	if d.encKind == encNetworkBigEndian && t == tagStruct && d.depth == 0 {
		// As of Minecraft Java 1.20.2, the name of the root compound tag is not written over the network.
		return t, "", nil
	}
	if t != tagEnd {
		// Only read a tag name if the tag's type is not TAG_End.
		tagName, err = d.readString()
	}
	return t, tagName, err
}

// tagInterned reads a tag and interns short tag names in d.strCache to deduplicate repeated compound keys.
func (d *Decoder) tagInterned() (t tagType, tagName string, err error) {
	if d.depth >= maximumNestingDepth {
		return 0, "", MaximumDepthReachedError{}
	}
	if d.r.offset() >= maximumNetworkOffset && (d.encKind == encNetworkLittleEndian || d.encKind == encNetworkBigEndian) {
		return 0, "", MaximumBytesReadError{}
	}
	if err := d.consumeElements(1); err != nil {
		return 0, "", err
	}
	tagTypeByte, err := d.r.readByte()
	if err != nil {
		return 0, "", BufferOverrunError{Op: "ReadTag"}
	}
	t = tagType(tagTypeByte)
	if d.encKind == encNetworkBigEndian && t == tagStruct && d.depth == 0 {
		return t, "", nil
	}
	if t != tagEnd {
		tagName, err = d.readInternedKey()
	}
	return t, tagName, err
}

// tagBytes reads a tag and its name into a temporary byte slice valid until the next read on d.r.
func (d *Decoder) tagBytes() (t tagType, tagName []byte, err error) {
	if d.depth >= maximumNestingDepth {
		return 0, nil, MaximumDepthReachedError{}
	}
	if d.r.offset() >= maximumNetworkOffset && (d.encKind == encNetworkLittleEndian || d.encKind == encNetworkBigEndian) {
		return 0, nil, MaximumBytesReadError{}
	}
	if err := d.consumeElements(1); err != nil {
		return 0, nil, err
	}
	tagTypeByte, err := d.r.readByte()
	if err != nil {
		return 0, nil, BufferOverrunError{Op: "ReadTag"}
	}
	t = tagType(tagTypeByte)
	if d.encKind == encNetworkBigEndian && t == tagStruct && d.depth == 0 {
		return t, nil, nil
	}
	if t != tagEnd {
		tagName, err = d.readStringBytes()
	}
	return t, tagName, err
}

// isAny checks if a reflect.Value has the type `any` or `interface{}`.
func isAny(v reflect.Value) bool {
	return v.Kind() == reflect.Interface && v.NumMethod() == 0
}

// wrapListInvalidType formats InvalidTypeError inside a list element to match the legacy error message.
func wrapListInvalidType(err error, off int64, elemType reflect.Type, tagName string, i int, listType tagType) error {
	if e, ok := err.(InvalidTypeError); ok {
		return InvalidTypeError{
			Off:       off,
			FieldType: elemType,
			Field:     fmt.Sprintf("%v[%v].%v", tagName, i, e.Field),
			TagType:   listType,
		}
	}
	return err
}
