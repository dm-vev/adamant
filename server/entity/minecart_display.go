package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// DisplayBlock returns the display block, if any.
func (b *minecartBehaviour) DisplayBlock() (world.Block, bool) {
	if b.displayBlock != nil {
		return b.displayBlock, true
	}
	if b.displayTile != 0 {
		if bl, ok := blockFromDisplayTile(b.displayTile); ok {
			return bl, true
		}
	}
	return nil, false
}

// DisplayOffset returns the display offset.
func (b *minecartBehaviour) DisplayOffset() int {
	return b.displayOffset
}

// CustomDisplay reports if the minecart uses a custom display tile.
func (b *minecartBehaviour) CustomDisplay() bool {
	return b.customDisplay || b.displayBlock != nil || b.displayTile != 0
}

// SetDisplayBlock updates the display block on the minecart.
func (b *minecartBehaviour) SetDisplayBlock(bl world.Block, custom bool) {
	b.displayBlock = bl
	if bl == nil {
		b.customDisplay = false
		b.displayTile = 0
		if custom {
			b.displayOffset = 0
		}
		return
	}
	b.customDisplay = custom
	if tile, ok := displayTileFromBlock(bl); ok {
		b.displayTile = tile
	} else {
		b.displayTile = int32(world.BlockRuntimeID(bl))
	}
	if custom {
		b.displayOffset = minecartDisplayOffset
	}
}

// SetDisplayOffset updates the display offset.
func (b *minecartBehaviour) SetDisplayOffset(offset int) {
	b.displayOffset = offset
}

func readMinecartDisplayNBT(b *minecartBehaviour, m map[string]any) {
	if b == nil {
		return
	}
	if _, ok := m["CustomDisplayTile"]; ok {
		if readNBTBool(m["CustomDisplayTile"]) {
			b.customDisplay = true
			b.displayTile = int32(readNBTInt(m["DisplayTile"]))
			b.displayOffset = int(readNBTInt(m["DisplayOffset"]))
			if bl, ok := blockFromDisplayTile(b.displayTile); ok {
				b.displayBlock = bl
			}
		}
		return
	}
	if b.displayBlock != nil {
		if b.displayTile == 0 {
			if tile, ok := displayTileFromBlock(b.displayBlock); ok {
				b.displayTile = tile
			} else {
				b.displayTile = int32(world.BlockRuntimeID(b.displayBlock))
			}
		}
		if b.displayOffset == 0 {
			b.displayOffset = minecartDisplayOffset
		}
	}
}

func writeMinecartDisplayNBT(b *minecartBehaviour, m map[string]any) {
	if b == nil {
		return
	}
	hasDisplay := b.customDisplay || b.displayBlock != nil || b.displayTile != 0
	m["CustomDisplayTile"] = boolByte(hasDisplay)
	if !hasDisplay {
		return
	}
	displayTile := b.displayTile
	if b.displayBlock != nil {
		if tile, ok := displayTileFromBlock(b.displayBlock); ok {
			displayTile = tile
		} else if displayTile == 0 {
			displayTile = int32(world.BlockRuntimeID(b.displayBlock))
		}
	}
	offset := b.displayOffset
	if offset == 0 && b.displayBlock != nil {
		offset = minecartDisplayOffset
	}
	m["DisplayTile"] = displayTile
	m["DisplayOffset"] = int32(offset)
}

func blockFromDisplayTile(tile int32) (world.Block, bool) {
	if bl, ok := world.BlockByRuntimeID(uint32(tile)); ok {
		return bl, true
	}

	id := int(tile & 0xffff)
	meta := int((uint32(tile) >> 16) & 0xffff)
	switch id {
	case 46:
		return block.TNT{}, true
	case 54:
		return block.Chest{Facing: legacyHorizontalMetaToDirection(meta)}, true
	case 154:
		return block.Hopper{Facing: legacyHopperMetaToFace(meta)}, true
	default:
		return nil, false
	}
}

func displayTileFromBlock(bl world.Block) (int32, bool) {
	switch b := bl.(type) {
	case block.TNT:
		return 46, true
	case block.Chest:
		return 54 | (legacyHorizontalDirectionToMeta(b.Facing) << 16), true
	case block.Hopper:
		return 154 | (legacyHopperFaceToMeta(b.Facing) << 16), true
	default:
		return 0, false
	}
}

func legacyHorizontalDirectionToMeta(dir cube.Direction) int32 {
	switch dir {
	case cube.North:
		return 2
	case cube.South:
		return 3
	case cube.West:
		return 4
	case cube.East:
		return 5
	default:
		return 2
	}
}

func legacyHorizontalMetaToDirection(meta int) cube.Direction {
	switch meta {
	case 3:
		return cube.South
	case 4:
		return cube.West
	case 5:
		return cube.East
	default:
		return cube.North
	}
}

func legacyHopperFaceToMeta(face cube.Face) int32 {
	switch face {
	case cube.FaceNorth:
		return 2
	case cube.FaceSouth:
		return 3
	case cube.FaceWest:
		return 4
	case cube.FaceEast:
		return 5
	default:
		return 0
	}
}

func legacyHopperMetaToFace(meta int) cube.Face {
	switch meta {
	case 2:
		return cube.FaceNorth
	case 3:
		return cube.FaceSouth
	case 4:
		return cube.FaceWest
	case 5:
		return cube.FaceEast
	default:
		return cube.FaceDown
	}
}

func readNBTInt(v any) int32 {
	switch n := v.(type) {
	case int8:
		return int32(n)
	case uint8:
		return int32(n)
	case int16:
		return int32(n)
	case uint16:
		return int32(n)
	case int32:
		return n
	case uint32:
		return int32(n)
	case int64:
		return int32(n)
	case uint64:
		return int32(n)
	default:
		return 0
	}
}

func readNBTBool(v any) bool {
	switch n := v.(type) {
	case uint8:
		return n != 0
	case int8:
		return n != 0
	case int16:
		return n != 0
	case int32:
		return n != 0
	case int64:
		return n != 0
	case bool:
		return n
	default:
		return false
	}
}
