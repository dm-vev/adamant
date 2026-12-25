package block

import (
	"math/rand/v2"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
)

var hashBrittleIce = NextHash()

const (
	// brittleIceMaxAge is the final crack stage before brittle ice shatters.
	brittleIceMaxAge = 3
	// brittleIceStepDelay is the tick delay before brittle ice cracks after being stepped on.
	brittleIceStepDelay = 10 * time.Second / 20
)

// BrittleIce is a fragile translucent ice block introduced in the Deep Freeze
// update (Bedrock 1.26.70 / Java 26.4). It cracks through age stages 0 to 3
// when stepped on, landed on, or ticked, and shatters once cracked past age 3.
type BrittleIce struct {
	solid
	transparent

	// Age is the crack stage of the brittle ice, from 0 (intact) to 3 (heavily cracked).
	Age int
}

// age returns b.Age clamped to the valid Bedrock state range [0, 3].
func (b BrittleIce) age() int {
	return max(0, min(b.Age, brittleIceMaxAge))
}

// BreakInfo returns mining info matching ice: brittle ice only drops with Silk Touch.
func (BrittleIce) BreakInfo() BreakInfo {
	return newBreakInfo(0.5, alwaysHarvestable, pickaxeEffective, silkTouchOnlyDrop(BrittleIce{}))
}

// Friction matches ice slipperiness.
func (BrittleIce) Friction() float64 {
	return 0.98
}

// EntityStepOn schedules a crack update when a non-sneaking entity walks on the block.
func (b BrittleIce) EntityStepOn(pos cube.Pos, tx *world.Tx, e world.Entity) {
	if e == nil {
		return
	}
	if s, ok := e.(interface{ Sneaking() bool }); ok && s.Sneaking() {
		return
	}
	if !tx.HasScheduledBlockUpdate(pos, b) {
		tx.ScheduleBlockUpdate(pos, b, brittleIceStepDelay)
	}
}

// EntityLand immediately advances the crack stage when an entity lands on the block.
func (b BrittleIce) EntityLand(pos cube.Pos, tx *world.Tx, e world.Entity, _ *float64) {
	if e == nil {
		return
	}
	b.crack(pos, tx)
}

// ScheduledTick advances the crack stage, shattering the block once past age 3.
func (b BrittleIce) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	b.crack(pos, tx)
}

// RandomTick melts brittle ice when exposed to block light above 10, matching Ice.
func (b BrittleIce) RandomTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if tx.BlockLight(pos) > 10 {
		b.melt(pos, tx)
	}
}

// crack increments the crack stage or shatters the block if already at the maximum age.
// It reports whether the block shattered.
func (b BrittleIce) crack(pos cube.Pos, tx *world.Tx) bool {
	if age := b.age(); age < brittleIceMaxAge {
		tx.SetBlock(pos, BrittleIce{Age: age + 1}, &world.SetOpts{DisableBlockUpdates: true})
		return false
	}
	b.shatter(pos, tx)
	return true
}

// shatter breaks the brittle ice into air with break particles and a shattering sound.
func (b BrittleIce) shatter(pos cube.Pos, tx *world.Tx) {
	tx.SetBlock(pos, nil, nil)
	tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: b})
	tx.PlaySound(pos.Vec3Centre(), sound.GlassBreak{})
}

// melt turns brittle ice into still water, or removes it where water evaporates.
func (BrittleIce) melt(pos cube.Pos, tx *world.Tx) {
	if tx.World().Dimension().WaterEvaporates() {
		tx.SetBlock(pos, nil, nil)
		return
	}
	tx.SetBlock(pos, Water{Depth: 8, Still: true}, nil)
}

// EncodeItem ...
func (BrittleIce) EncodeItem() (name string, meta int16) {
	return "minecraft:brittle_ice", 0
}

// EncodeBlock ...
func (b BrittleIce) EncodeBlock() (string, map[string]any) {
	return "minecraft:brittle_ice", map[string]any{"age": int32(b.age())}
}

// Hash ...
func (b BrittleIce) Hash() (uint64, uint64) {
	return hashBrittleIce, uint64(b.age())
}

// allBrittleIce returns every brittle ice crack state.
func allBrittleIce() (blocks []world.Block) {
	for age := 0; age <= brittleIceMaxAge; age++ {
		blocks = append(blocks, BrittleIce{Age: age})
	}
	return
}

var (
	_ world.RandomTicker    = BrittleIce{}
	_ world.ScheduledTicker = BrittleIce{}
	_ EntityStepper         = BrittleIce{}
	_ EntityLander          = BrittleIce{}
)

// init registers brittle ice's block and item definitions.
func init() {
	registerAll(allBrittleIce())
	world.RegisterItem(BrittleIce{})
}
