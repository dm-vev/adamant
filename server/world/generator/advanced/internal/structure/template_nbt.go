package structure

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
)

type templateDecodeScratch struct {
	br        bytes.Reader
	gz        *gzip.Reader
	buf       bytes.Buffer
	rawBlocks []rawTemplateBlock
}

const (
	maxTemplateDecodeScratch = 8
	maxScratchBufCap         = 1 << 20
	maxScratchRawBlocksCap   = 65536
)

var freeTemplateDecodeScratch struct {
	sync.Mutex
	items []*templateDecodeScratch
}

func acquireTemplateDecodeScratch() *templateDecodeScratch {
	freeTemplateDecodeScratch.Lock()
	if n := len(freeTemplateDecodeScratch.items); n > 0 {
		s := freeTemplateDecodeScratch.items[n-1]
		freeTemplateDecodeScratch.items[n-1] = nil
		freeTemplateDecodeScratch.items = freeTemplateDecodeScratch.items[:n-1]
		freeTemplateDecodeScratch.Unlock()
		return s
	}
	freeTemplateDecodeScratch.Unlock()
	return &templateDecodeScratch{}
}

func releaseTemplateDecodeScratch(s *templateDecodeScratch) {
	if s.buf.Cap() > maxScratchBufCap {
		s.buf = bytes.Buffer{}
	} else {
		s.buf.Reset()
	}
	clear(s.rawBlocks)
	if cap(s.rawBlocks) > maxScratchRawBlocksCap {
		s.rawBlocks = nil
	} else {
		s.rawBlocks = s.rawBlocks[:0]
	}
	s.br.Reset(nil)
	freeTemplateDecodeScratch.Lock()
	if len(freeTemplateDecodeScratch.items) < maxTemplateDecodeScratch {
		freeTemplateDecodeScratch.items = append(freeTemplateDecodeScratch.items, s)
	}
	freeTemplateDecodeScratch.Unlock()
}

func decodeEmbeddedTemplate(name string) (*Template, error) {
	data, err := gamedata.Assets().ReadFile("assets/data/minecraft/structure/" + name + ".nbt")
	if err != nil {
		return nil, fmt.Errorf("structure %q: %w", name, err)
	}
	scratch := acquireTemplateDecodeScratch()
	defer releaseTemplateDecodeScratch(scratch)
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		scratch.br.Reset(data)
		if scratch.gz == nil {
			scratch.gz, err = gzip.NewReader(&scratch.br)
		} else {
			err = scratch.gz.Reset(&scratch.br)
		}
		if err != nil {
			scratch.gz = nil
			return nil, fmt.Errorf("structure %q gzip: %w", name, err)
		}
		scratch.buf.Reset()
		_, err = io.Copy(&scratch.buf, scratch.gz)
		closeErr := scratch.gz.Close()
		if err != nil {
			return nil, fmt.Errorf("structure %q gzip: %w", name, err)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("structure %q gzip: %w", name, closeErr)
		}
		data = scratch.buf.Bytes()
	}
	template, err := decodeTemplateNBT(data, scratch)
	if err != nil {
		return nil, fmt.Errorf("structure %q: %w", name, err)
	}
	return template, nil
}

func decodeTemplateNBT(data []byte, scratch *templateDecodeScratch) (*Template, error) {
	r := nbtReader{buf: data}
	rootType, err := r.readByte()
	if err != nil {
		return nil, fmt.Errorf("NBT: %w", err)
	}
	if rootType != nbtTagCompound {
		return nil, fmt.Errorf("NBT: nbt: root tag type %d, expected compound", rootType)
	}
	if _, err := r.readStringBytes(); err != nil {
		return nil, fmt.Errorf("NBT: %w", err)
	}
	var (
		t                                             = &Template{}
		hasSize, hasBlocks, hasSinglePal, hasMultiPal bool
		singlePal                                     []world.BlockState
		multiPal                                      [][]world.BlockState
		rawBlocks                                     []rawTemplateBlock
	)
	if scratch != nil {
		rawBlocks = scratch.rawBlocks[:0]
	}
	for {
		tagType, err := r.readByte()
		if err != nil {
			return nil, fmt.Errorf("NBT: %w", err)
		}
		if tagType == nbtTagEnd {
			break
		}
		field, err := r.readStringBytes()
		if err != nil {
			return nil, fmt.Errorf("NBT: %w", err)
		}
		switch string(field) {
		case "size":
			if err := r.readInt32List3(tagType, &t.Size); err != nil {
				return nil, fmt.Errorf("size: %w", err)
			}
			hasSize = true
		case "palette":
			if singlePal, err = r.readPaletteStates(tagType, 0); err != nil {
				return nil, err
			}
			hasSinglePal = true
		case "palettes":
			if multiPal, err = r.readMultiPalettes(tagType); err != nil {
				return nil, err
			}
			hasMultiPal = true
		case "blocks":
			if rawBlocks, err = r.readRawBlocks(tagType, rawBlocks); err != nil {
				return nil, err
			}
			if scratch != nil {
				scratch.rawBlocks = rawBlocks
			}
			hasBlocks = true
		case "entities":
			if t.Entities, err = r.readTemplateEntities(tagType); err != nil {
				return nil, err
			}
		default:
			if err := r.skipPayload(tagType, 1); err != nil {
				return nil, fmt.Errorf("NBT: %w", err)
			}
		}
	}
	if !hasSize {
		return nil, fmt.Errorf("size: missing")
	}
	var palettes [][]world.BlockState
	switch {
	case hasMultiPal:
		palettes = multiPal
	case hasSinglePal:
		palettes = [][]world.BlockState{singlePal}
	default:
		return nil, fmt.Errorf("missing palettes")
	}
	if !hasBlocks {
		return nil, fmt.Errorf("palette 0: missing blocks")
	}
	t.Palettes = make([][]Block, len(palettes))
	for pi, states := range palettes {
		blocks, err := buildBlocksFromRaw(rawBlocks, states)
		if err != nil {
			return nil, fmt.Errorf("palette %d: %w", pi, err)
		}
		t.Palettes[pi] = blocks
	}
	return t, nil
}

func (r *nbtReader) readIntTag(tagType byte) (int64, bool, error) {
	switch tagType {
	case nbtTagByte:
		v, err := r.readByte()
		return int64(int8(v)), true, err
	case nbtTagShort:
		v, err := r.readInt16()
		return int64(v), true, err
	case nbtTagInt:
		v, err := r.readInt32()
		return int64(v), true, err
	case nbtTagLong:
		v, err := r.readInt64()
		return v, true, err
	default:
		return 0, false, nil
	}
}

func (r *nbtReader) readInt32List3(tagType byte, out *[3]int32) error {
	if tagType != nbtTagList {
		return fmt.Errorf("expected list tag, got %d", tagType)
	}
	elemType, err := r.readByte()
	if err != nil {
		return err
	}
	length, err := r.readInt32()
	if err != nil {
		return err
	}
	if length != 3 {
		return fmt.Errorf("expected three-element list, got length %d", length)
	}
	for i := range 3 {
		v, ok, err := r.readIntTag(elemType)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("element %d has tag type %d", i, elemType)
		}
		out[i] = int32(v)
	}
	return nil
}

func (r *nbtReader) readFloat64List3(tagType byte, out *[3]float64) error {
	if tagType != nbtTagList {
		return fmt.Errorf("expected list tag, got %d", tagType)
	}
	elemType, err := r.readByte()
	if err != nil {
		return err
	}
	length, err := r.readInt32()
	if err != nil {
		return err
	}
	if length != 3 {
		return fmt.Errorf("expected three-element list, got length %d", length)
	}
	for i := range 3 {
		switch elemType {
		case nbtTagFloat:
			v, err := r.readFloat32()
			if err != nil {
				return err
			}
			out[i] = float64(v)
		case nbtTagDouble:
			v, err := r.readFloat64()
			if err != nil {
				return err
			}
			out[i] = v
		default:
			return fmt.Errorf("element %d has tag type %d", i, elemType)
		}
	}
	return nil
}
