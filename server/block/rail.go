package block

import (
	"iter"
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	hashRail          = NextHash()
	hashPoweredRail   = NextHash()
	hashDetectorRail  = NextHash()
	hashActivatorRail = NextHash()
)

// RailDirection represents the shape of a rail block.
type RailDirection int32

const (
	RailNorthSouth RailDirection = iota
	RailEastWest
	RailAscendingEast
	RailAscendingWest
	RailAscendingNorth
	RailAscendingSouth
	RailSouthEast
	RailSouthWest
	RailNorthWest
	RailNorthEast
)

// Ascending reports if the rail direction is ascending.
func (r RailDirection) Ascending() bool {
	switch r {
	case RailAscendingEast, RailAscendingWest, RailAscendingNorth, RailAscendingSouth:
		return true
	default:
		return false
	}
}

// AscendingFace returns the direction the rail ascends towards.
func (r RailDirection) AscendingFace() (cube.Face, bool) {
	switch r {
	case RailAscendingEast:
		return cube.FaceEast, true
	case RailAscendingWest:
		return cube.FaceWest, true
	case RailAscendingNorth:
		return cube.FaceNorth, true
	case RailAscendingSouth:
		return cube.FaceSouth, true
	default:
		return cube.FaceDown, false
	}
}

// ConnectingFaces returns the horizontal faces that this rail connects to.
func (r RailDirection) ConnectingFaces() []cube.Face {
	switch r {
	case RailNorthSouth, RailAscendingNorth, RailAscendingSouth:
		return []cube.Face{cube.FaceNorth, cube.FaceSouth}
	case RailEastWest, RailAscendingEast, RailAscendingWest:
		return []cube.Face{cube.FaceEast, cube.FaceWest}
	case RailSouthEast:
		return []cube.Face{cube.FaceSouth, cube.FaceEast}
	case RailSouthWest:
		return []cube.Face{cube.FaceSouth, cube.FaceWest}
	case RailNorthWest:
		return []cube.Face{cube.FaceNorth, cube.FaceWest}
	case RailNorthEast:
		return []cube.Face{cube.FaceNorth, cube.FaceEast}
	default:
		return []cube.Face{cube.FaceNorth, cube.FaceSouth}
	}
}

// Rail is a basic rail block that can curve.
type Rail struct {
	transparent

	Direction RailDirection
}

// BreakInfo ...
func (r Rail) BreakInfo() BreakInfo {
	return newBreakInfo(0.7, alwaysHarvestable, nothingEffective, oneOf(r))
}

// Model ...
func (Rail) Model() world.BlockModel {
	// Rails have no collision box: entities pass through them and stand on
	// the block below, and minecarts move at the height of the rail block.
	return model.Empty{}
}

// SideClosed ...
func (Rail) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// NeighbourUpdateTick ...
func (r Rail) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !railCanStay(pos, tx, r.Direction) {
		breakBlock(r, pos, tx)
	}
}

// UseOnBlock ...
func (r Rail) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, r)
	if !used {
		return false
	}
	r.Direction = railPlaceDirection(pos, tx, r, true)
	if !railCanStay(pos, tx, r.Direction) {
		return false
	}
	place(tx, pos, r, user, ctx)
	return placed(ctx)
}

// EncodeItem ...
func (Rail) EncodeItem() (name string, meta int16) {
	return "minecraft:rail", 0
}

// EncodeBlock ...
func (r Rail) EncodeBlock() (string, map[string]any) {
	return "minecraft:rail", map[string]any{"rail_direction": int32(r.Direction)}
}

// Hash ...
func (r Rail) Hash() (uint64, uint64) {
	return hashRail, uint64(r.Direction)
}

// PoweredRail is a rail that can accelerate minecarts when powered.
type PoweredRail struct {
	transparent

	Direction RailDirection
	Powered   bool
}

// BreakInfo ...
func (r PoweredRail) BreakInfo() BreakInfo {
	return newBreakInfo(0.7, alwaysHarvestable, nothingEffective, oneOf(r))
}

// Model ...
func (PoweredRail) Model() world.BlockModel {
	// Rails have no collision box: entities pass through them and stand on
	// the block below, and minecarts move at the height of the rail block.
	return model.Empty{}
}

// SideClosed ...
func (PoweredRail) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// NeighbourUpdateTick ...
func (r PoweredRail) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	r.checkSupport(pos, tx)
}

// ScheduledTick ...
func (r PoweredRail) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	r.checkSupport(pos, tx)
}

func (r PoweredRail) checkSupport(pos cube.Pos, tx *world.Tx) {
	if !railCanStay(pos, tx, r.Direction) {
		breakBlock(r, pos, tx)
		return
	}
}

// UseOnBlock ...
func (r PoweredRail) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, r)
	if !used {
		return false
	}
	r.Direction = railPlaceDirection(pos, tx, r, false)
	if !railCanStay(pos, tx, r.Direction) {
		return false
	}
	place(tx, pos, r, user, ctx)
	if !placed(ctx) {
		return false
	}
	tx.ScheduleBlockUpdate(pos, r, 0)
	return true
}

// EncodeItem ...
func (PoweredRail) EncodeItem() (name string, meta int16) {
	return "minecraft:golden_rail", 0
}

// EncodeBlock ...
func (r PoweredRail) EncodeBlock() (string, map[string]any) {
	return "minecraft:golden_rail", map[string]any{"rail_direction": int32(r.Direction), "rail_data_bit": boolByte(r.Powered)}
}

// Hash ...
func (r PoweredRail) Hash() (uint64, uint64) {
	return hashPoweredRail, uint64(r.Direction) | uint64(boolByte(r.Powered))<<4
}

// DetectorRail is a rail that emits power when a minecart passes over it.
type DetectorRail struct {
	transparent

	Direction RailDirection
	Powered   bool
}

// BreakInfo ...
func (r DetectorRail) BreakInfo() BreakInfo {
	return newBreakInfo(0.7, alwaysHarvestable, nothingEffective, oneOf(r))
}

// Model ...
func (DetectorRail) Model() world.BlockModel {
	// Rails have no collision box: entities pass through them and stand on
	// the block below, and minecarts move at the height of the rail block.
	return model.Empty{}
}

// SideClosed ...
func (DetectorRail) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// NeighbourUpdateTick ...
func (r DetectorRail) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if !railCanStay(pos, tx, r.Direction) {
		breakBlock(r, pos, tx)
		return
	}
}

// EntityInside ...
func (r DetectorRail) EntityInside(pos cube.Pos, tx *world.Tx, e world.Entity) {
	if r.Powered || !isMinecartEntity(e) {
		return
	}
	r.updatePowered(pos, tx, detectorRailHasMinecart(pos, tx))
}

// ComparatorOutput reads the first container minecart in the detection area.
// Bedrock queries containers independently of the rail's powered state.
func (DetectorRail) ComparatorOutput(tx *world.Tx, pos cube.Pos) uint8 {
	for e := range detectorRailMinecarts(pos, tx) {
		if container, ok := e.(interface{ Inventory() *inventory.Inventory }); ok {
			return comparatorSignalFromInventory(container.Inventory())
		}
	}
	return 0
}

// ScheduledTick ...
func (r DetectorRail) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	r.updatePowered(pos, tx, detectorRailHasMinecart(pos, tx))
}

func (r DetectorRail) RedstonePower(cube.Pos, *world.Tx, cube.Face) int {
	return r.RedstoneProducerPower()
}

// RedstoneProducerPower seeds the scene component when the rail is installed.
func (r DetectorRail) RedstoneProducerPower() int {
	if r.Powered {
		return 15
	}
	return 0
}

// RedstoneProducerOutput retains circuit strength across same-ID state edits.
func (r DetectorRail) RedstoneProducerOutput(power int) world.Block {
	r.Powered = power != 0
	return r
}

func (r DetectorRail) RedstoneStrongPower(_ cube.Pos, _ *world.Tx, face cube.Face) int {
	if face == cube.FaceDown && r.Powered {
		return 15
	}
	return 0
}

// UseOnBlock ...
func (r DetectorRail) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, r)
	if !used {
		return false
	}
	r.Direction = railPlaceDirection(pos, tx, r, false)
	if !railCanStay(pos, tx, r.Direction) {
		return false
	}
	place(tx, pos, r, user, ctx)
	if !placed(ctx) {
		return false
	}
	tx.ScheduleBlockUpdate(pos, r, 0)
	return true
}

// EncodeItem ...
func (DetectorRail) EncodeItem() (name string, meta int16) {
	return "minecraft:detector_rail", 0
}

// EncodeBlock ...
func (r DetectorRail) EncodeBlock() (string, map[string]any) {
	return "minecraft:detector_rail", map[string]any{"rail_direction": int32(r.Direction), "rail_data_bit": boolByte(r.Powered)}
}

// Hash ...
func (r DetectorRail) Hash() (uint64, uint64) {
	return hashDetectorRail, uint64(r.Direction) | uint64(boolByte(r.Powered))<<4
}

// ActivatorRail is a rail that activates minecart behaviours when powered.
type ActivatorRail struct {
	transparent

	Direction RailDirection
	Powered   bool
}

// BreakInfo ...
func (r ActivatorRail) BreakInfo() BreakInfo {
	return newBreakInfo(0.7, alwaysHarvestable, nothingEffective, oneOf(r))
}

// Model ...
func (ActivatorRail) Model() world.BlockModel {
	// Rails have no collision box: entities pass through them and stand on
	// the block below, and minecarts move at the height of the rail block.
	return model.Empty{}
}

// SideClosed ...
func (ActivatorRail) SideClosed(cube.Pos, cube.Pos, *world.Tx) bool {
	return false
}

// NeighbourUpdateTick ...
func (r ActivatorRail) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	r.checkSupport(pos, tx)
}

// ScheduledTick ...
func (r ActivatorRail) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	r.checkSupport(pos, tx)
}

func (r ActivatorRail) checkSupport(pos cube.Pos, tx *world.Tx) {
	if !railCanStay(pos, tx, r.Direction) {
		breakBlock(r, pos, tx)
		return
	}
}

// UseOnBlock ...
func (r ActivatorRail) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, r)
	if !used {
		return false
	}
	r.Direction = railPlaceDirection(pos, tx, r, false)
	if !railCanStay(pos, tx, r.Direction) {
		return false
	}
	place(tx, pos, r, user, ctx)
	if !placed(ctx) {
		return false
	}
	tx.ScheduleBlockUpdate(pos, r, 0)
	return true
}

// EncodeItem ...
func (ActivatorRail) EncodeItem() (name string, meta int16) {
	return "minecraft:activator_rail", 0
}

// EncodeBlock ...
func (r ActivatorRail) EncodeBlock() (string, map[string]any) {
	return "minecraft:activator_rail", map[string]any{"rail_direction": int32(r.Direction), "rail_data_bit": boolByte(r.Powered)}
}

// Hash ...
func (r ActivatorRail) Hash() (uint64, uint64) {
	return hashActivatorRail, uint64(r.Direction) | uint64(boolByte(r.Powered))<<4
}

type railBlock interface {
	world.Block
	RailDirection() RailDirection
	RailPowered() (bool, bool)
}

// RailDirection returns the rail direction of r.
func (r Rail) RailDirection() RailDirection { return r.Direction }

// RailPowered returns the powered state and false for base rails.
func (Rail) RailPowered() (bool, bool) { return false, false }

// RailDirection returns the rail direction of r.
func (r PoweredRail) RailDirection() RailDirection { return r.Direction }

// RailPowered returns the powered state and true for powered rails.
func (r PoweredRail) RailPowered() (bool, bool) { return r.Powered, true }

// RailDirection returns the rail direction of r.
func (r DetectorRail) RailDirection() RailDirection { return r.Direction }

// RailPowered returns the powered state and true for detector rails.
func (r DetectorRail) RailPowered() (bool, bool) { return r.Powered, true }

// RailDirection returns the rail direction of r.
func (r ActivatorRail) RailDirection() RailDirection { return r.Direction }

// RailPowered returns the powered state and true for activator rails.
func (r ActivatorRail) RailPowered() (bool, bool) { return r.Powered, true }

func railAt(pos cube.Pos, tx *world.Tx) (railBlock, bool) {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return nil, false
	}
	if r, ok := b.(railBlock); ok {
		return r, true
	}
	return nil, false
}

// IsRail reports if the block is any rail type.
func IsRail(b world.Block) bool {
	_, ok := b.(railBlock)
	return ok
}

// RailInfo returns the direction and powered state for a rail.
func RailInfo(b world.Block) (RailDirection, bool, bool) {
	r, ok := b.(railBlock)
	if !ok {
		return RailNorthSouth, false, false
	}
	powered, hasPower := r.RailPowered()
	return r.RailDirection(), powered, hasPower
}

func (r DetectorRail) updatePowered(pos cube.Pos, tx *world.Tx, powered bool) {
	if r.Powered == powered {
		if powered {
			tx.ScheduleBlockUpdate(pos, r, gameTicks(20))
		}
		return
	}
	r.Powered = powered
	tx.SetBlock(pos, r, nil)
	tx.DoBlockUpdatesAround(pos)
	tx.DoBlockUpdatesAround(pos.Side(cube.FaceDown))
	tx.Redstone().SetProducerStrength(pos, r.RedstoneProducerPower())
	if powered {
		tx.ScheduleBlockUpdate(pos, r, gameTicks(20))
	}
}

func detectorRailHasMinecart(pos cube.Pos, tx *world.Tx) bool {
	for range detectorRailMinecarts(pos, tx) {
		return true
	}
	return false
}

func detectorRailMinecarts(pos cube.Pos, tx *world.Tx) iter.Seq[world.Entity] {
	return func(yield func(world.Entity) bool) {
		box := detectorRailDetectionBox(pos)
		minCell, maxCell := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
		// EntitiesWithin filters positions. Include the neighbouring cart origins,
		// then apply the typed native fetch's inclusive binary32 AABB comparisons.
		for e := range tx.EntitiesWithin(box.Grow(1)) {
			if !isMinecartEntity(e) {
				continue
			}
			// Native fetch visits only chunks touched by the query itself. A
			// body extending in from a neighbouring owner chunk is not fetched.
			owner, present := tx.EntityChunk(e)
			if !present || int(owner[0]) < minCell[0]>>4 || int(owner[0]) > maxCell[0]>>4 || int(owner[1]) < minCell[2]>>4 || int(owner[1]) > maxCell[2]>>4 {
				continue
			}
			body := e.H().Type().BBox(e).Translate(e.Position())
			lo, hi := body.Min(), body.Max()
			minPos, maxPos := box.Min(), box.Max()
			if float64(float32(lo[0])) > maxPos[0] || minPos[0] > float64(float32(hi[0])) ||
				float64(float32(lo[1])) > maxPos[1] || minPos[1] > float64(float32(hi[1])) ||
				float64(float32(lo[2])) > maxPos[2] || minPos[2] > float64(float32(hi[2])) {
				continue
			}
			if !yield(e) {
				return
			}
		}
	}
}

// Both DetectorRailBlock::_checkPressed and getComparatorSignal construct
// this binary32 box: horizontal inset 0.2, from block Y to Y + 0.8.
func detectorRailDetectionBox(pos cube.Pos) cube.BBox {
	lo := mgl64.Vec3{float64(float32(int32(pos[0])) + 0.2), float64(float32(int32(pos[1]))), float64(float32(int32(pos[2])) + 0.2)}
	hi := mgl64.Vec3{float64(float32(int32(pos[0])+1) - 0.2), float64(float32(int32(pos[1])+1) - 0.2), float64(float32(int32(pos[2])+1) - 0.2)}
	// AABB construction normalises its bounds even where binary32 rounding
	// collapses or reverses the inset near the coordinate limit.
	return cube.Box(min(lo[0], hi[0]), min(lo[1], hi[1]), min(lo[2], hi[2]), max(lo[0], hi[0]), max(lo[1], hi[1]), max(lo[2], hi[2]))
}

func isMinecartEntity(e world.Entity) bool {
	switch e.H().Type().EncodeEntity() {
	case "minecraft:minecart", "minecraft:chest_minecart", "minecraft:hopper_minecart", "minecraft:tnt_minecart", "minecraft:command_block_minecart":
		return true
	}
	return false
}

func allRails() (rails []world.Block) {
	for d := RailNorthSouth; d <= RailNorthEast; d++ {
		rails = append(rails, Rail{Direction: d})
	}
	return
}

func allPoweredRails() (rails []world.Block) {
	for _, powered := range []bool{false, true} {
		for d := RailNorthSouth; d <= RailAscendingSouth; d++ {
			rails = append(rails, PoweredRail{Direction: d, Powered: powered})
		}
	}
	return
}

func allDetectorRails() (rails []world.Block) {
	for _, powered := range []bool{false, true} {
		for d := RailNorthSouth; d <= RailAscendingSouth; d++ {
			rails = append(rails, DetectorRail{Direction: d, Powered: powered})
		}
	}
	return
}

func allActivatorRails() (rails []world.Block) {
	for _, powered := range []bool{false, true} {
		for d := RailNorthSouth; d <= RailAscendingSouth; d++ {
			rails = append(rails, ActivatorRail{Direction: d, Powered: powered})
		}
	}
	return
}
