package entity

import (
	"maps"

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

// Vehicle saves use root tags. Partial saves may override individual fields
// in the extended compound, including zero values and empty inventories.
func vehicleNBTFields(m map[string]any) map[string]any {
	extra := vehicleExtraState(m)
	if len(extra) == 0 {
		return m
	}
	fields := maps.Clone(m)
	maps.Copy(fields, extra)
	return fields
}

func vehicleExtraState(m map[string]any) map[string]any {
	state, ok := m["adamant:state"].(map[string]any)
	if !ok {
		state, _ = m["adamant:java"].(map[string]any)
	}
	return state
}

// The world merges these tags into its own copy of NativeNBT. Refresh only
// existing overrides so stale values cannot mask subsequent changes.
func vehicleNBTWithState(data *world.EntityData, tags map[string]any) map[string]any {
	state := vehicleExtraState(data.NativeNBT)
	var updates map[string]any
	for key, value := range tags {
		if _, ok := state[key]; ok {
			if updates == nil {
				updates = make(map[string]any)
			}
			updates[key] = value
		}
	}
	if updates != nil {
		tags["adamant:state"] = updates
	}
	return tags
}

func readMinecartDisplayNBT(b *minecartBehaviour, m map[string]any) {
	if b == nil {
		return
	}
	if flag, ok := m["CustomDisplayTile"]; ok {
		if !readNBTBool(flag) {
			b.SetDisplayBlock(nil, false)
			return
		}
		b.customDisplay = true
		if tile, ok := m["DisplayTile"]; ok {
			b.displayTile = readNBTInt(tile)
			if (b.displayTile == 46 || b.displayTile == 154) && readNBTBool(m["adamant:runtime_display"]) {
				b.displayBlock, _ = world.BlockByRuntimeID(uint32(b.displayTile))
			} else {
				b.displayBlock, _ = blockFromDisplayTile(b.displayTile)
			}
		}
	}
	// A built-in display can have an offset even if the flag is absent.
	if offset, ok := m["DisplayOffset"]; ok && b.CustomDisplay() {
		b.displayOffset = int(readNBTInt(offset))
	}
}

func writeMinecartDisplayNBT(b *minecartBehaviour, m map[string]any) {
	if b == nil {
		return
	}
	hasDisplay := b.CustomDisplay()
	m["CustomDisplayTile"] = boolByte(hasDisplay)
	if hasDisplay {
		m["DisplayTile"] = b.displayTile
		m["DisplayOffset"] = int32(b.displayOffset)
		// A runtime block can share an ID with a legacy display. Mark only
		// ambiguous IDs so both blocks can round-trip in this palette.
		if b.displayTile == 46 || b.displayTile == 154 {
			_, legacy := displayTileFromBlock(b.displayBlock)
			m["adamant:runtime_display"] = boolByte(!legacy)
		}
	}
}

func blockFromDisplayTile(tile int32) (world.Block, bool) {
	// The encoder uses packed legacy IDs for these three displays. Their
	// low values also occur in the runtime palette (e.g. TNT is 46).
	switch tile {
	case 46:
		return block.TNT{}, true
	case 54 | 2<<16, 54 | 3<<16, 54 | 4<<16, 54 | 5<<16:
		return block.Chest{Facing: legacyHorizontalMetaToDirection(int(tile >> 16))}, true
	case 154, 154 | 2<<16, 154 | 3<<16, 154 | 4<<16, 154 | 5<<16:
		return block.Hopper{Facing: legacyHopperMetaToFace(int(tile >> 16))}, true
	}
	return world.BlockByRuntimeID(uint32(tile))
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
