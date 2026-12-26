package block

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Bed is a dyeable utility block that allows a player in the Overworld to sleep through the night and reset
// their spawn point to within a few blocks of the bed, as long as it is not broken or obstructed.
type Bed struct {
	transparent
	sourceWaterDisplacer

	// Colour is the colour of the bed.
	Colour item.Colour
	// Facing is the direction that the bed is Facing.
	Facing cube.Direction
	// Head is true if the bed is the head side.
	Head bool
	// Occupied is the saved block state; an occupant handle may be absent after loading.
	Occupied bool
	// Sleeper is the user that is using the bed. It is only set for the Head part of the bed.
	Sleeper *world.EntityHandle
}

// MaxCount always returns 1.
func (Bed) MaxCount() int {
	return 1
}

// Model ...
func (Bed) Model() world.BlockModel {
	return model.Bed{}
}

// SideClosed ...
func (Bed) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// BreakInfo ...
func (b Bed) BreakInfo() BreakInfo {
	return newBreakInfo(0.2, alwaysHarvestable, nothingEffective, oneOf(Bed{Colour: b.Colour})).withBreakHandler(func(pos cube.Pos, tx *world.Tx, _ item.User) {
		headSide, _, ok := b.head(pos, tx)
		if !ok {
			return
		}

		s := headSide.Sleeper
		if s == nil {
			return
		}

		ent, ok := s.Entity(tx)
		if !ok {
			return
		}

		sleeper, ok := ent.(world.Sleeper)
		if ok {
			sleeper.Wake()
		}
	})
}

// UseOnBlock ...
func (b Bed) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) (used bool) {
	if pos, _, used = firstReplaceable(tx, pos, face, b); !used {
		return
	}
	if !supportedFromBelow(pos, tx) {
		return
	}

	b.Head, b.Occupied, b.Sleeper = false, false, nil
	b.Facing = user.Rotation().Direction()

	side, sidePos := b, pos.Side(b.Facing.Face())
	side.Head = true

	if !replaceableWith(tx, sidePos, side) || sidePos.OutOfBounds(tx.Range()) || !tx.World().WithinBorder(sidePos) {
		return
	}
	if !supportedFromBelow(sidePos, tx) {
		return
	}

	ctx.IgnoreBBox = true
	_, isPlacer := user.(Placer)
	prev := tx.Block(sidePos)
	beforeFirst := ctx.CountSub
	place(tx, sidePos, side, user, ctx)
	if isPlacer && ctx.CountSub == beforeFirst {
		return false
	}
	beforeSecond := ctx.CountSub
	place(tx, pos, b, user, ctx)
	if isPlacer && ctx.CountSub == beforeSecond {
		tx.SetBlock(sidePos, prev, &world.SetOpts{DisableBlockUpdates: true})
		ctx.CountSub = beforeFirst
		return false
	}
	if isPlacer {
		ctx.CountSub = beforeFirst + 1
	}
	return placed(ctx)
}

// Activate ...
func (b Bed) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User, _ *item.UseContext) bool {
	s, ok := u.(world.Sleeper)
	if !ok {
		return false
	}

	w := tx.World()
	if w.Dimension() != world.Overworld {
		tx.SetBlock(pos, nil, nil)
		ExplosionConfig{
			SpawnFire: true,
		}.Explode(tx, world.BlockExplosionSource{
			Block:         b,
			Pos:           pos,
			ExplosionSize: 5,
		})
		return true
	}

	_, sidePos, ok := b.side(pos, tx)
	if !ok {
		return false
	}

	userPos := s.Position()
	if sidePos.Vec3Middle().Sub(userPos).Len() > 2 && pos.Vec3Middle().Sub(userPos).Len() > 2 {
		s.Messaget(chat.MessageBedTooFar)
		return true
	}

	headSide, headPos, ok := b.head(pos, tx)
	if !ok {
		return false
	}

	if _, safeSpawn := b.SafeSpawn(pos, tx); !safeSpawn {
		s.Messaget(chat.MessageBedObstructed)
		return false
	}

	if _, ok = tx.Liquid(headPos); ok {
		return false
	}

	previousSpawn := w.PlayerSpawn(s.UUID())
	if setter, ok := s.(interface {
		SetRespawnPosition(cube.Pos, world.Dimension)
	}); ok {
		setter.SetRespawnPosition(headPos, w.Dimension())
	} else if previousSpawn != headPos {
		w.SetPlayerSpawn(s.UUID(), headPos)
	}
	if previousSpawn != headPos {
		s.Messaget(chat.MessageRespawnPointSet)
	}

	if !tx.IsDarkOutside() {
		s.Messaget(chat.MessageNoSleep)
		return true
	}
	if headSide.Occupied {
		s.Messaget(chat.MessageBedIsOccupied)
		return true
	}

	if bedRestUnsafe(headPos, tx, s) {
		s.Messaget(chat.MessageNoSleepMonsters)
		return true
	}

	// If the sleeper is a player, bind the current world transaction so Sleep()
	// can run synchronously without reacquiring a new transaction.
	if binder, ok := s.(interface{ BindTransaction(*world.Tx) }); ok {
		binder.BindTransaction(tx)
	}

	s.Sleep(headPos)
	return true
}

// EntityLand ...
func (b Bed) EntityLand(_ cube.Pos, _ *world.Tx, e world.Entity, distance *float64) {
	if _, ok := e.(fallDistanceEntity); ok {
		*distance *= 0.5
	}
	if v, ok := e.(velocityEntity); ok {
		vel := v.Velocity()
		vel[1] = vel[1] * -2 / 3
		v.SetVelocity(vel)
	}
}

// velocityEntity represents an entity that can maintain a velocity.
type velocityEntity interface {
	// Velocity returns the current velocity of the entity.
	Velocity() mgl64.Vec3
	// SetVelocity sets the velocity of the entity.
	SetVelocity(mgl64.Vec3)
}

// NeighbourUpdateTick ...
func (b Bed) NeighbourUpdateTick(pos, changed cube.Pos, tx *world.Tx) {
	side, sidePos, ok := b.side(pos, tx)
	if changed != sidePos {
		return
	}
	if !ok || side.Head == b.Head || side.Colour != b.Colour {
		breakBlockNoDrops(b, pos, tx)
		return
	}
	if b.Occupied != side.Occupied {
		b.Occupied = side.Occupied
		tx.SetBlock(pos, b, nil)
	}
}

// EncodeItem ...
func (b Bed) EncodeItem() (name string, meta int16) {
	return "minecraft:bed", int16(b.Colour.Uint8())
}

// EncodeBlock ...
func (b Bed) EncodeBlock() (name string, properties map[string]interface{}) {
	return "minecraft:bed", map[string]interface{}{
		"direction":      int32(horizontalDirection(b.Facing)),
		"occupied_bit":   boolByte(b.Occupied),
		"head_piece_bit": boolByte(b.Head),
	}
}

// JavaCanonicalState returns the Java state of the bed, whose colour Java
// keeps in its block ID and Bedrock in its block actor.
func (b Bed) CanonicalState() world.BlockState {
	part := "foot"
	if b.Head {
		part = "head"
	}
	return world.BlockState{Name: "minecraft:" + colourNames[b.Colour.Uint8()%16] + "_bed", Properties: map[string]any{
		"facing": b.Facing.String(), "occupied": b.Occupied, "part": part,
	}}
}

// WithCanonicalState applies the state-backed properties of a Java bed while
// retaining the receiver's actor-only state.
func (b Bed) WithCanonicalState(name string, properties map[string]any) (world.Block, error) {
	name = strings.TrimPrefix(name, "minecraft:")
	if !strings.HasSuffix(name, "_bed") {
		return nil, fmt.Errorf("java bed: incompatible state %q", name)
	}
	colour, ok := actorColour(strings.TrimSuffix(name, "_bed"))
	if !ok {
		return nil, fmt.Errorf("java bed: unsupported colour in %q", name)
	}
	facing, err := actorString(properties, "facing", "north")
	if err != nil {
		return nil, fmt.Errorf("java bed: %w", err)
	}
	b.Facing, err = actorFacing(facing)
	if err != nil {
		return nil, fmt.Errorf("java bed: %w", err)
	}
	part, err := actorString(properties, "part", "foot")
	if err != nil || part != "foot" && part != "head" {
		return nil, fmt.Errorf("java bed: invalid part %v", properties["part"])
	}
	b.Occupied, err = actorBool(properties, "occupied")
	if err != nil {
		return nil, fmt.Errorf("java bed: %w", err)
	}
	b.Colour, b.Head = colour, part == "head"
	return b, nil
}

// EncodeNBT ...
func (b Bed) EncodeNBT() map[string]interface{} {
	return map[string]interface{}{
		"id":    "Bed",
		"color": b.Colour.Uint8(),
	}
}

// DecodeNBT ...
func (b Bed) DecodeNBT(data map[string]interface{}) interface{} {
	colours := item.Colours()
	color := int(nbtconv.Uint8(data, "color"))
	if color < len(colours) {
		b.Colour = colours[color]
	} else {
		b.Colour = item.ColourWhite()
	}
	return b
}

// head returns the head side of the bed. If neither side is a head side, the third return value is false.
func (b Bed) head(pos cube.Pos, tx *world.Tx) (Bed, cube.Pos, bool) {
	headSide, headPos, ok := b.side(pos, tx)
	if !ok {
		return Bed{}, cube.Pos{}, false
	}
	if b.Head {
		return b, pos, true
	}
	return headSide, headPos, true
}

// side returns the other side of the bed. If the other side is not a bed, the third return value is false.
func (b Bed) side(pos cube.Pos, tx *world.Tx) (Bed, cube.Pos, bool) {
	face := b.Facing.Face()
	if b.Head {
		face = face.Opposite()
	}

	sidePos := pos.Side(face)
	o, ok := tx.Block(sidePos).(Bed)
	return o, sidePos, ok
}

// allBeds returns all possible beds.
func allBeds() (beds []world.Block) {
	for _, d := range cube.Directions() {
		for _, occupied := range []bool{false, true} {
			beds = append(beds, Bed{Facing: d, Occupied: occupied})
			beds = append(beds, Bed{Facing: d, Head: true, Occupied: occupied})
		}
	}
	return
}

// CanRespawnOn ...
func (Bed) CanRespawnOn() bool {
	return true
}

// RespawnOn ...
func (Bed) RespawnOn(cube.Pos, item.User, *world.Tx) {}

// RespawnBlock represents a block using which a player can set their spawn point.
type RespawnBlock interface {
	// CanRespawnOn defines if a player can use this block to respawn.
	CanRespawnOn() bool
	// RespawnOn is called when a player respawns using this block.
	RespawnOn(pos cube.Pos, u item.User, tx *world.Tx)
}

// bedOffsets is a map of offsets for each face of the bed. The offsets are relative to the heel side of the bed.
var bedOffsets = map[cube.Face][]cube.Pos{
	cube.FaceNorth: {{-1, 0, 0}, {-1, 0, 1}, {0, 0, 1}, {1, 0, 1}, {1, 0, 0}, {1, 0, -1}, {1, 0, -2}, {0, 0, -2}, {-1, 0, -2}, {-1, 0, -1}, {0, 1, -1}, {0, 1, 0}},
	cube.FaceEast:  {{0, 0, -1}, {-1, 0, -1}, {-1, 0, 0}, {-1, 0, 1}, {-1, 0, 1}, {0, 0, 1}, {1, 0, 1}, {2, 0, 1}, {2, 0, 0}, {2, 0, -1}, {1, 0, -1}, {1, 1, 0}, {0, 1, 0}},
	cube.FaceSouth: {{1, 0, 0}, {1, 0, -1}, {0, 0, -1}, {-1, 0, -1}, {-1, 0, 0}, {-1, 0, 1}, {-1, 0, 2}, {0, 0, 2}, {1, 0, 2}, {1, 0, 1}, {0, 1, 1}, {0, 1, 0}},
	cube.FaceWest:  {{0, 0, 1}, {1, 0, 1}, {1, 0, 0}, {1, 0, -1}, {1, 0, -1}, {0, 0, -1}, {-1, 0, -1}, {-2, 0, -1}, {-2, 0, 0}, {-2, 0, 1}, {-1, 0, 1}, {-1, 1, 0}, {0, 1, 0}},
}

// SafeSpawn returns a safe spawn position close to the bed.
func (b Bed) SafeSpawn(pos cube.Pos, tx *world.Tx) (cube.Pos, bool) {
	_, headPos, ok := b.head(pos, tx)
	if !ok {
		return cube.Pos{}, false
	}

	heelPos := headPos.Side(b.Facing.Opposite().Face())

	for _, offset := range bedOffsets[b.Facing.Face()] {
		offsetPos := heelPos.Add(offset)
		if !safeBedSpawnPos(offsetPos, tx) {
			continue
		}
		return offsetPos, true
	}
	return cube.Pos{}, false
}

func safeBedSpawnPos(pos cube.Pos, tx *world.Tx) bool {
	if pos.OutOfBounds(tx.Range()) {
		return false
	}
	below := pos.Side(cube.FaceDown)
	belowBlock := tx.Block(below)
	if _, isBed := belowBlock.(Bed); !isBed && !belowBlock.Model().FaceSolid(below, cube.FaceUp, tx) {
		return false
	}
	above := pos.Side(cube.FaceUp)
	if above.OutOfBounds(tx.Range()) {
		return false
	}
	if len(tx.Block(pos).Model().BBox(pos, tx)) != 0 || len(tx.Block(above).Model().BBox(above, tx)) != 0 {
		return false
	}
	if _, ok := tx.Liquid(pos); ok {
		return false
	}
	if _, ok := tx.Liquid(above); ok {
		return false
	}
	return true
}

// supportedFromBelow ...
func supportedFromBelow(pos cube.Pos, tx *world.Tx) bool {
	below := pos.Side(cube.FaceDown)
	return tx.Block(below).Model().FaceSolid(below, cube.FaceUp, tx)
}
