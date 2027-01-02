package structure

import (
	"fmt"
	"strconv"

	"github.com/dm-vev/adamant/server/world"
)

func (r *nbtReader) readMultiPalettes(tagType byte) ([][]world.BlockState, error) {
	if tagType != nbtTagList {
		return nil, fmt.Errorf("palettes has tag type %d", tagType)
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
		return make([][]world.BlockState, 0), nil
	}
	if elemType != nbtTagList {
		return nil, fmt.Errorf("palettes element has tag type %d", elemType)
	}
	out := make([][]world.BlockState, count)
	for pi := range int(count) {
		states, err := r.readPaletteStates(nbtTagList, pi)
		if err != nil {
			return nil, err
		}
		out[pi] = states
	}
	return out, nil
}

func (r *nbtReader) readPaletteStates(tagType byte, pi int) ([]world.BlockState, error) {
	if tagType != nbtTagList {
		return nil, fmt.Errorf("palette %d has tag type %d", pi, tagType)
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
		return make([]world.BlockState, 0), nil
	}
	if elemType != nbtTagCompound {
		return nil, fmt.Errorf("palette %d state has tag type %d", pi, elemType)
	}
	states := make([]world.BlockState, count)
	for i := range int(count) {
		st, err := r.readPaletteState(pi, i)
		if err != nil {
			return nil, err
		}
		states[i] = st
	}
	return states, nil
}

func (r *nbtReader) readPaletteState(pi, idx int) (world.BlockState, error) {
	var (
		nameCap, nameLow, nameID string
		hasCap, hasLow, hasID    bool
		propsCap, propsLow       map[string]any
		hasPropsCap, hasPropsLow bool
	)
	for {
		t, err := r.readByte()
		if err != nil {
			return world.BlockState{}, err
		}
		if t == nbtTagEnd {
			break
		}
		field, err := r.readStringBytes()
		if err != nil {
			return world.BlockState{}, err
		}
		switch string(field) {
		case "Name":
			if t == nbtTagString {
				if nameCap, err = r.readString(); err != nil {
					return world.BlockState{}, err
				}
				hasCap = true
				continue
			}
		case "name":
			if t == nbtTagString {
				if nameLow, err = r.readString(); err != nil {
					return world.BlockState{}, err
				}
				hasLow = true
				continue
			}
		case "id":
			if t == nbtTagString {
				if nameID, err = r.readString(); err != nil {
					return world.BlockState{}, err
				}
				hasID = true
				continue
			}
		case "Properties":
			if t == nbtTagCompound {
				if propsCap, err = r.readDecodedProperties(3); err != nil {
					return world.BlockState{}, err
				}
				hasPropsCap = true
				continue
			}
		case "properties":
			if t == nbtTagCompound {
				if propsLow, err = r.readDecodedProperties(3); err != nil {
					return world.BlockState{}, err
				}
				hasPropsLow = true
				continue
			}
		}
		if err := r.skipPayload(t, 3); err != nil {
			return world.BlockState{}, err
		}
	}
	var name string
	switch {
	case hasCap:
		name = nameCap
	case hasLow:
		name = nameLow
	case hasID:
		name = nameID
	default:
		return world.BlockState{}, fmt.Errorf("palette %d state %d has no name or id", pi, idx)
	}
	var props map[string]any
	if hasPropsCap {
		props = propsCap
	} else if hasPropsLow {
		props = propsLow
	}
	return world.BlockState{Name: name, Properties: props}, nil
}

func (r *nbtReader) readDecodedProperties(depth int) (map[string]any, error) {
	var props map[string]any
	for {
		t, err := r.readByte()
		if err != nil {
			return nil, err
		}
		if t == nbtTagEnd {
			return props, nil
		}
		key, err := r.readTagName()
		if err != nil {
			return nil, err
		}
		var val any
		if t == nbtTagString {
			text, err := r.readString()
			if err != nil {
				return nil, err
			}
			val = decodeStatePropertyString(text)
		} else {
			val, err = r.readPayload(t, depth)
			if err != nil {
				return nil, err
			}
		}
		if props == nil {
			props = make(map[string]any, 4)
		}
		props[key] = val
	}
}

func decodeStatePropertyString(text string) any {
	switch text {
	case "true":
		return true
	case "false":
		return false
	default:
		if len(text) > 0 {
			c := text[0]
			if c == '-' || c == '+' || (c >= '0' && c <= '9') {
				if n, err := strconv.ParseInt(text, 10, 32); err == nil {
					return int32(n)
				}
			}
		}
		return text
	}
}
