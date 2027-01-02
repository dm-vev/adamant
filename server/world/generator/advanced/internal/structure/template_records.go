package structure

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/world"
)

type rawTemplateBlock struct {
	pos      [3]int32
	state    int32
	hasPos   bool
	hasState bool
	nbt      map[string]any
}

func (r *nbtReader) readRawBlocks(tagType byte, dst []rawTemplateBlock) ([]rawTemplateBlock, error) {
	if tagType != nbtTagList {
		return nil, fmt.Errorf("blocks has tag type %d", tagType)
	}
	elemType, err := r.readByte()
	if err != nil {
		return nil, err
	}
	count, err := r.readInt32()
	if err != nil {
		return nil, err
	}
	if err := r.checkListHeader(elemType, count); err != nil {
		return nil, err
	}
	if elemType == nbtTagEnd {
		return dst[:0], nil
	}
	if elemType != nbtTagCompound {
		return nil, fmt.Errorf("blocks element has tag type %d", elemType)
	}
	n := int(count)
	if cap(dst) < n {
		dst = make([]rawTemplateBlock, n)
	} else {
		dst = dst[:n]
	}
	for i := range n {
		if err := r.readRawBlock(&dst[i], i); err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func (r *nbtReader) readRawBlock(dst *rawTemplateBlock, idx int) error {
	*dst = rawTemplateBlock{}
	for {
		t, err := r.readByte()
		if err != nil {
			return err
		}
		if t == nbtTagEnd {
			return nil
		}
		field, err := r.readStringBytes()
		if err != nil {
			return err
		}
		switch string(field) {
		case "pos":
			if err := r.readInt32List3(t, &dst.pos); err != nil {
				return fmt.Errorf("block %d pos: %w", idx, err)
			}
			dst.hasPos = true
		case "state":
			v, ok, err := r.readIntTag(t)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("block %d invalid state tag %d", idx, t)
			}
			// A TAG_Long can wrap to a valid palette index when narrowed.
			if v < 0 || v > math.MaxInt32 {
				return fmt.Errorf("block %d invalid state %d", idx, v)
			}
			dst.state = int32(v)
			dst.hasState = true
		case "nbt":
			if t != nbtTagCompound {
				return fmt.Errorf("block %d NBT has tag type %d", idx, t)
			}
			nbt, err := r.readCompound(3)
			if err != nil {
				return err
			}
			dst.nbt = nbt
		default:
			if err := r.skipPayload(t, 3); err != nil {
				return err
			}
		}
	}
}

func (r *nbtReader) readTemplateEntities(tagType byte) ([]Entity, error) {
	if tagType != nbtTagList {
		return nil, fmt.Errorf("entities has tag type %d", tagType)
	}
	elemType, err := r.readByte()
	if err != nil {
		return nil, err
	}
	count, err := r.readInt32()
	if err != nil {
		return nil, err
	}
	if err := r.checkListHeader(elemType, count); err != nil {
		return nil, err
	}
	if elemType == nbtTagEnd {
		return make([]Entity, 0), nil
	}
	if elemType != nbtTagCompound {
		return nil, fmt.Errorf("entity has tag type %d", elemType)
	}
	entities := make([]Entity, count)
	for i := range int(count) {
		if err := r.readTemplateEntity(&entities[i], int32(i)); err != nil {
			return nil, err
		}
	}
	return entities, nil
}

func (r *nbtReader) readTemplateEntity(dst *Entity, record int32) error {
	var hasPos, hasBlockPos, hasNBT bool
	dst.Record = record
	for {
		t, err := r.readByte()
		if err != nil {
			return err
		}
		if t == nbtTagEnd {
			break
		}
		field, err := r.readStringBytes()
		if err != nil {
			return err
		}
		switch string(field) {
		case "pos":
			if err := r.readFloat64List3(t, &dst.Pos); err != nil {
				return fmt.Errorf("entity %d pos: %w", record, err)
			}
			hasPos = true
		case "blockPos":
			if err := r.readInt32List3(t, &dst.BlockPos); err != nil {
				return fmt.Errorf("entity %d blockPos: %w", record, err)
			}
			hasBlockPos = true
		case "nbt":
			if t != nbtTagCompound {
				return fmt.Errorf("entity %d has no NBT compound", record)
			}
			nbt, err := r.readCompound(3)
			if err != nil {
				return err
			}
			dst.NBT = nbt
			hasNBT = true
		default:
			if err := r.skipPayload(t, 3); err != nil {
				return err
			}
		}
	}
	if !hasPos {
		return fmt.Errorf("entity %d pos: missing", record)
	}
	if !hasBlockPos {
		return fmt.Errorf("entity %d blockPos: missing", record)
	}
	if !hasNBT {
		return fmt.Errorf("entity %d has no NBT compound", record)
	}
	return nil
}

func buildBlocksFromRaw(raw []rawTemplateBlock, states []world.BlockState) ([]Block, error) {
	blocks := make([]Block, len(raw))
	// Track per-palette native-actor status lazily: 0=unchecked, 1=none, 2=hasNative.
	var nativeStatusBuf [128]uint8
	var nativeStatus []uint8
	if len(states) <= len(nativeStatusBuf) {
		nativeStatus = nativeStatusBuf[:len(states)]
	} else {
		nativeStatus = make([]uint8, len(states))
	}
	for i := range raw {
		rb := &raw[i]
		if !rb.hasPos {
			return nil, fmt.Errorf("block %d pos: missing", i)
		}
		if !rb.hasState || rb.state < 0 || int(rb.state) >= len(states) {
			return nil, fmt.Errorf("block %d invalid state %d", i, rb.state)
		}
		b := &blocks[i]
		b.Pos = rb.pos
		b.State = states[rb.state]
		b.NBT = rb.nbt
		switch nativeStatus[rb.state] {
		case 0:
			nativeBlock, ok, err := NativeBlockForState(b.State)
			if err != nil {
				return nil, fmt.Errorf("block %d native actor: %w", i, err)
			}
			if ok {
				nativeStatus[rb.state] = 2
				b.NativeBlock = nativeBlock
			} else {
				nativeStatus[rb.state] = 1
			}
		case 2:
			nativeBlock, ok, err := NativeBlockForState(b.State)
			if err != nil {
				return nil, fmt.Errorf("block %d native actor: %w", i, err)
			}
			if ok {
				b.NativeBlock = nativeBlock
			}
		}
	}
	return blocks, nil
}
