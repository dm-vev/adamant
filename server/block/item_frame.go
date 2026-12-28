package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"math/rand/v2"
)

// ItemFrame is a block entity that displays the item or block that is inside it.
type ItemFrame struct {
	empty
	transparent
	sourceWaterDisplacer

	// Facing is the direction from the frame to the block.
	Facing cube.Face
	// Item is the item that is displayed inside the frame.
	Item item.Stack
	// Rotations is the number of rotations for the item in the frame. Each rotation is 45 degrees, with the exception
	// being maps having 90 degree rotations.
	Rotations int
	// DropChance is the chance of the item dropping when the frame is broken. In vanilla, this is always 1.0.
	DropChance float64
	// Glowing makes the frame the glowing variant.
	Glowing bool
}

func (i ItemFrame) MapFrameData() (world.MapFrameInfo, bool) {
	mapItem, ok := i.Item.Item().(item.FilledMap)
	if !ok {
		return world.MapFrameInfo{}, false
	}
	return world.MapFrameInfo{
		NativeID: mapItem.NativeID, HasNativeID: mapItem.HasNativeID,
		CanonicalID: mapItem.CanonicalID, HasCanonicalID: mapItem.HasCanonicalID,
	}, true
}

// Activate ...
func (i ItemFrame) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	if !i.Item.Empty() {
		step := 8
		if _, ok := i.Item.Item().(item.FilledMap); ok {
			step = 4
		}
		i.Rotations = (i.Rotations + 1) % step
		tx.PlaySound(pos.Vec3Centre(), sound.ItemFrameRotate{})
	} else if u == nil {
		return true
	} else if held, _ := u.HeldItems(); !held.Empty() {
		i.Item = held.Grow(-held.Count() + 1)
		ctx.SubtractFromCount(1)
		tx.PlaySound(pos.Vec3Centre(), sound.ItemAdd{})
	} else {
		return true
	}

	tx.SetBlock(pos, i, nil)
	notifyComparatorUpdate(pos.Side(i.Facing), tx)
	return true
}

// Punch ...
func (i ItemFrame) Punch(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User) {
	if i.Item.Empty() {
		return
	}

	if g, ok := u.(interface {
		GameMode() world.GameMode
	}); ok {
		if rand.Float64() <= i.DropChance && !g.GameMode().CreativeInventory() {
			dropItem(tx, i.Item, pos.Vec3Centre())
		}
	}
	i.Item, i.Rotations = item.Stack{}, 0
	tx.PlaySound(pos.Vec3Centre(), sound.ItemFrameRemove{})
	tx.SetBlock(pos, i, nil)
	notifyComparatorUpdate(pos.Side(i.Facing), tx)
}

// UseOnBlock ...
func (i ItemFrame) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, face, used := firstReplaceable(tx, pos, face, i)
	if !used {
		return false
	}
	if _, ok := tx.Block(pos.Side(face.Opposite())).Model().(model.Empty); ok {
		return false
	}
	i.Facing = face.Opposite()
	i.DropChance = 1.0

	place(tx, pos, i, user, ctx)
	return placed(ctx)
}

// BreakInfo ...
func (i ItemFrame) BreakInfo() BreakInfo {
	return newBreakInfo(0.25, alwaysHarvestable, nothingEffective, oneOf(ItemFrame{Glowing: i.Glowing})).withBreakHandler(func(pos cube.Pos, tx *world.Tx, _ item.User) {
		if !i.Item.Empty() {
			dropItem(tx, i.Item, pos.Vec3Centre())
		}
		name := "entity.item_frame.break"
		if i.Glowing {
			name = "entity.glow_item_frame.break"
		}
		tx.PlaySound(pos.Vec3Centre(), sound.Custom{Name: name, Volume: 1, Pitch: 1})
	})
}

// EncodeItem ...
func (i ItemFrame) EncodeItem() (name string, meta int16) {
	if i.Glowing {
		return "minecraft:glow_frame", 0
	}
	return "minecraft:frame", 0
}

// EncodeBlock ...
func (i ItemFrame) EncodeBlock() (name string, properties map[string]any) {
	name = "minecraft:frame"
	if i.Glowing {
		name = "minecraft:glow_frame"
	}
	_, isMap := i.Item.Item().(item.FilledMap)
	return name, map[string]any{
		"facing_direction":     int32(i.Facing.Opposite()),
		"item_frame_map_bit":   boolByte(isMap),
		"item_frame_photo_bit": uint8(0),
	}
}

// DecodeNBT ...
func (i ItemFrame) DecodeNBT(data map[string]any) any {
	i.DropChance = float64(nbtconv.Float32(data, "ItemDropChance"))
	i.Rotations = int(nbtconv.Uint8(data, "ItemRotation"))
	i.Item = item.MapNBT(data, "Item")
	return i
}

// EncodeNBT ...
func (i ItemFrame) EncodeNBT() map[string]any {
	m := map[string]any{
		"ItemDropChance": float32(i.DropChance),
		"ItemRotation":   uint8(i.Rotations),
		"id":             "ItemFrame",
	}
	if i.Glowing {
		m["id"] = "GlowItemFrame"
	}
	if !i.Item.Empty() {
		m["Item"] = item.WriteNBT(i.Item)
	}
	return m
}

// Pick returns the item that is picked when the block is picked.
func (i ItemFrame) Pick() item.Stack {
	if i.Item.Empty() {
		return item.NewStack(ItemFrame{Glowing: i.Glowing}, 1)
	}
	return i.Item.Grow(-i.Item.Count() + 1)
}

// ComparatorOutput returns the redstone signal output for a comparator.
func (i ItemFrame) ComparatorOutput(*world.Tx, cube.Pos) uint8 {
	if i.Item.Empty() {
		return 0
	}
	rot := i.Rotations % 8
	if rot < 0 {
		rot += 8
	}
	return uint8(rot + 1)
}

// SideClosed ...
func (ItemFrame) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// NeighbourUpdateTick ...
func (i ItemFrame) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if _, ok := tx.Block(pos.Side(i.Facing)).Model().(model.Empty); ok {
		breakBlock(i, pos, tx)
	}
}

var hashFrame = NextHash()

// Hash ...
func (i ItemFrame) Hash() (uint64, uint64) {
	_, isMap := i.Item.Item().(item.FilledMap)
	return hashFrame, uint64(i.Facing) | uint64(boolByte(i.Glowing))<<3 | uint64(boolByte(isMap))<<4
}

// allItemFrames returns the states of frames, empty and holding a map, as
// Bedrock keeps item_frame_map_bit for a frame showing a map.
func allItemFrames() (frames []world.Block) {
	for _, f := range cube.Faces() {
		for _, glowing := range []bool{true, false} {
			frames = append(frames, ItemFrame{Facing: f, Glowing: glowing})
			frames = append(frames, ItemFrame{Facing: f, Glowing: glowing, Item: item.NewStack(item.FilledMap{}, 1)})
		}
	}
	return
}
