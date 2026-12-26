package block

import (
	"math/rand/v2"
	"sync"
	"time"
	"weak"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
)

type brittleIceChainKey struct {
	w   weak.Pointer[world.World]
	pos cube.Pos
}

var (
	brittleIceChainMu sync.Mutex
	brittleIceChains  = make(map[brittleIceChainKey]int64)
)

func markBrittleIceChain(tx *world.Tx, pos cube.Pos) {
	if tx == nil || tx.World() == nil {
		return
	}
	now := tx.CurrentTick()
	key := brittleIceChainKey{w: weak.Make(tx.World()), pos: pos}
	brittleIceChainMu.Lock()
	if len(brittleIceChains) > 256 {
		for k, tick := range brittleIceChains {
			if w := k.w.Value(); w == nil || (w == tx.World() && now-tick > 200) {
				delete(brittleIceChains, k)
			}
		}
	}
	brittleIceChains[key] = now
	brittleIceChainMu.Unlock()
}

func popBrittleIceChain(tx *world.Tx, pos cube.Pos) bool {
	if tx == nil || tx.World() == nil {
		return false
	}
	key := brittleIceChainKey{w: weak.Make(tx.World()), pos: pos}
	brittleIceChainMu.Lock()
	_, ok := brittleIceChains[key]
	if ok {
		delete(brittleIceChains, key)
	}
	brittleIceChainMu.Unlock()
	return ok
}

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

// brittleIceCanCrack reports whether e is heavy enough and not immune to cracking brittle ice.
func brittleIceCanCrack(e world.Entity) bool {
	if e == nil {
		return false
	}
	if s, ok := e.(interface{ Sneaking() bool }); ok && s.Sneaking() {
		return false
	}
	if g, ok := e.(interface{ GameMode() world.GameMode }); ok && g.GameMode() == world.GameModeSpectator {
		return false
	}
	switch e.H().Type().EncodeEntity() {
	case "minecraft:stray", "minecraft:frostbite",
		"minecraft:item", "minecraft:xp_orb", "minecraft:arrow",
		"minecraft:snowball", "minecraft:ice_ball", "minecraft:egg",
		"minecraft:ender_pearl", "minecraft:eye_of_ender_signal",
		"minecraft:splash_potion", "minecraft:lingering_potion",
		"minecraft:xp_bottle", "minecraft:fireworks_rocket",
		"minecraft:wind_charge_projectile", "minecraft:breeze_wind_charge",
		"minecraft:thrown_trident", "minecraft:fishing_hook",
		"minecraft:small_fireball", "minecraft:fireball", "minecraft:dragon_fireball",
		"minecraft:wither_skull", "minecraft:wither_skull_dangerous",
		"minecraft:falling_block", "minecraft:area_effect_cloud",
		"minecraft:text_display", "minecraft:block_display", "minecraft:item_display",
		"minecraft:leash_knot", "minecraft:painting", "minecraft:item_frame", "minecraft:glow_item_frame",
		"minecraft:bat", "minecraft:parrot", "minecraft:bee", "minecraft:allay", "minecraft:vex",
		"minecraft:phantom", "minecraft:blaze", "minecraft:ghast", "minecraft:happy_ghast":
		return false
	}
	return true
}

// hasEntityStanding reports whether an entity capable of cracking brittle ice is on top of pos.
func (BrittleIce) hasEntityStanding(pos cube.Pos, tx *world.Tx) bool {
	// tx.EntitiesWithin checks strict inequality on entity origin, so expand
	// slightly around the top face to catch entities standing flush on y+1
	// or overlapping the edge with their footprint.
	query := cube.Box(float64(pos[0])-0.5, float64(pos[1])+0.9, float64(pos[2])-0.5, float64(pos[0])+1.5, float64(pos[1])+1.5, float64(pos[2])+1.5)
	top := cube.Box(float64(pos[0]), float64(pos[1])+0.99, float64(pos[2]), float64(pos[0])+1, float64(pos[1])+1.25, float64(pos[2])+1)
	for e := range tx.EntitiesWithin(query) {
		if !brittleIceCanCrack(e) {
			continue
		}
		if e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(top) {
			return true
		}
	}
	return false
}

// EntityStepOn schedules a crack update when a non-sneaking entity walks on the block.
func (b BrittleIce) EntityStepOn(pos cube.Pos, tx *world.Tx, e world.Entity) {
	if !brittleIceCanCrack(e) {
		return
	}
	if !tx.HasScheduledBlockUpdate(pos, b) {
		tx.ScheduleBlockUpdate(pos, b, brittleIceStepDelay)
	}
}

// EntityLand immediately advances the crack stage when an entity lands on the block.
func (b BrittleIce) EntityLand(pos cube.Pos, tx *world.Tx, e world.Entity, _ *float64) {
	if !brittleIceCanCrack(e) {
		return
	}
	b.crack(pos, tx)
}

// ScheduledTick advances the crack stage when an eligible entity is still standing on the block,
// or shatters an age-3 block queued by an adjacent shatter.
func (b BrittleIce) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if popBrittleIceChain(tx, pos) && b.age() == brittleIceMaxAge {
		b.shatter(pos, tx)
		return
	}
	if !b.hasEntityStanding(pos, tx) {
		return
	}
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

// shatter breaks the brittle ice into air with break particles and a shattering sound,
// propagating crack damage to horizontally adjacent brittle ice.
func (b BrittleIce) shatter(pos cube.Pos, tx *world.Tx) {
	tx.SetBlock(pos, nil, nil)
	tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: b})
	tx.PlaySound(pos.Vec3Centre(), sound.GlassBreak{})
	for _, face := range cube.HorizontalFaces() {
		sidePos := pos.Side(face)
		if adj, ok := tx.Block(sidePos).(BrittleIce); ok {
			if age := adj.age(); age < brittleIceMaxAge {
				tx.SetBlock(sidePos, BrittleIce{Age: age + 1}, &world.SetOpts{DisableBlockUpdates: true})
			} else {
				markBrittleIceChain(tx, sidePos)
				tx.ScheduleBlockUpdate(sidePos, adj, brittleIceStepDelay)
			}
		}
	}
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
