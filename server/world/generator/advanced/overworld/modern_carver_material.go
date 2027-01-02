package overworld

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

const (
	carverFlagComputed uint32 = 1 << iota
	carverFlagUncarvable
	carverFlagGrassOrMycelium
	carverFlagDirt
	carverFlagFluid
)

var defaultCarverFlags = sync.OnceValue(func() []atomic.Uint32 {
	return make([]atomic.Uint32, world.DefaultBlockRegistry.BlockCount())
})

func carverFlagsForDefaultRID(rid uint32) uint32 {
	table := defaultCarverFlags()
	if int(rid) >= len(table) {
		return 0
	}
	if flags := table[rid].Load(); flags != 0 {
		return flags
	}
	airRID := world.DefaultBlockRegistry.AirRuntimeID()
	canonical, err := world.CanonicalState(world.DefaultBlockRegistry, world.NativeState{Block: rid, Liquid: airRID})
	if err != nil {
		panic(err)
	}
	flags := carverFlagComputed
	if blockTagContains("uncarvable", normalizeResource(canonical.Name)) {
		flags |= carverFlagUncarvable
	}
	if canonical.Name == "minecraft:grass_block" || canonical.Name == "minecraft:mycelium" {
		flags |= carverFlagGrassOrMycelium
	}
	if canonical.Name == "minecraft:dirt" {
		flags |= carverFlagDirt
	}
	if name, _, ok := world.DefaultBlockRegistry.RuntimeIDToState(rid); ok {
		n := normalizeResource(name)
		if n == "water" || n == "lava" {
			flags |= carverFlagFluid
		}
	}
	table[rid].Store(flags)
	return flags
}

func (m *carvingMask) applySpanNative(pos world.ChunkPos, c *chunk.Chunk, x, z, bottomY, topY int32, aquifer modernCarverFluid, result *world.GenerationResult) {
	hasGrass := false
	worldX, worldZ := int32(pos[0])<<4+x, int32(pos[1])<<4+z
	lx, lz := uint8(x), uint8(z)
	airRID := world.DefaultBlockRegistry.AirRuntimeID()
	chunkMinY := int32(c.Range()[0])
	r := c.Range()
	for y := topY; y >= bottomY; y-- {
		blk, liq, stateID := c.Native(lx, int16(y), lz)
		if liq == airRID && stateID == 0 {
			flags := carverFlagsForDefaultRID(blk)
			if flags&carverFlagUncarvable != 0 {
				continue
			}
			if flags&carverFlagGrassOrMycelium != 0 {
				hasGrass = true
			}
		} else {
			currentCanonical, err := world.CanonicalState(world.DefaultBlockRegistry, world.NativeState{Block: blk, Liquid: liq, StateID: stateID})
			if err != nil {
				panic(err)
			}
			if blockTagContains("uncarvable", normalizeResource(currentCanonical.Name)) {
				continue
			}
			if currentCanonical.Name == "minecraft:grass_block" || currentCanonical.Name == "minecraft:mycelium" {
				hasGrass = true
			}
		}
		rid, isFluid, schedule, ok := aquifer.carveNativeSubstance(worldX, y, worldZ, 0)
		if !ok {
			continue
		}
		if liq == airRID && stateID == 0 {
			c.SetBlock(lx, int16(y), lz, 0, rid)
		} else {
			world.SetNativeState(c, lx, int16(y), lz, world.NativeState{Block: rid, Liquid: airRID})
		}
		if schedule && isFluid {
			result.MarkForPostProcessing(cube.Pos{int(worldX), int(y), int(worldZ)}, r)
		}
		if hasGrass && y > chunkMinY {
			belowY := y - 1
			bBlk, bLiq, bStateID := c.Native(lx, int16(belowY), lz)
			isDirt := false
			if bLiq == airRID && bStateID == 0 {
				isDirt = carverFlagsForDefaultRID(bBlk)&carverFlagDirt != 0
			} else {
				belowCanonical, err := world.CanonicalState(world.DefaultBlockRegistry, world.NativeState{Block: bBlk, Liquid: bLiq, StateID: bStateID})
				if err != nil {
					panic(err)
				}
				isDirt = belowCanonical.Name == "minecraft:dirt"
			}
			if isDirt {
				if topRID, ok := aquifer.carveNativeTopMaterial(worldX, belowY, worldZ, isFluid); ok {
					if bLiq == airRID && bStateID == 0 {
						c.SetBlock(lx, int16(belowY), lz, 0, topRID)
					} else {
						world.SetNativeState(c, lx, int16(belowY), lz, world.NativeState{Block: topRID, Liquid: airRID})
					}
					if carverFlagsForDefaultRID(topRID)&carverFlagFluid != 0 {
						result.MarkForPostProcessing(cube.Pos{int(worldX), int(belowY), int(worldZ)}, r)
					}
				}
			}
		}
	}
}

func (m *carvingMask) applySpan(pos world.ChunkPos, c *chunk.Chunk, x, z, bottomY, topY int32, aquifer ModernCarverAquifer, result *world.GenerationResult) {
	hasGrass := false
	worldX, worldZ := int32(pos[0])<<4+x, int32(pos[1])<<4+z
	for y := topY; y >= bottomY; y-- {
		current := carverNativeState(c, worldX, y, worldZ)
		currentCanonical, err := world.CanonicalState(c.BlockRegistry(), current)
		if err != nil {
			panic(err)
		}
		if blockTagContains("uncarvable", normalizeResource(currentCanonical.Name)) {
			continue
		}
		if currentCanonical.Name == "minecraft:grass_block" || currentCanonical.Name == "minecraft:mycelium" {
			hasGrass = true
		}
		material, schedule := aquifer.CarveSubstance(worldX, y, worldZ, 0)
		if material == nil {
			continue
		}
		state := resolveCarverMaterial(c, material)
		world.SetNativeState(c, uint8(x), int16(y), uint8(z), state)
		markCarverPostProcessing(result, c, worldX, y, worldZ, schedule && featureStateHasFluid(c, state))
		if hasGrass && y > int32(c.Range()[0]) {
			belowY := y - 1
			below := carverNativeState(c, worldX, belowY, worldZ)
			belowCanonical, err := world.CanonicalState(c.BlockRegistry(), below)
			if err != nil {
				panic(err)
			}
			if belowCanonical.Name == "minecraft:dirt" {
				hasFluid := featureStateHasFluid(c, state)
				top, ok := aquifer.CarveTopMaterial(worldX, belowY, worldZ, hasFluid)
				if ok && top != nil {
					topState := resolveCarverMaterial(c, top)
					world.SetNativeState(c, uint8(x), int16(belowY), uint8(z), topState)
					markCarverPostProcessing(result, c, worldX, belowY, worldZ, featureStateHasFluid(c, topState))
				}
			}
		}
	}
}

func carverNativeState(c *chunk.Chunk, x, y, z int32) world.NativeState {
	return world.NativeStateAt(c, uint8(x&15), int16(y), uint8(z&15))
}

func resolveCarverMaterial(c *chunk.Chunk, material world.Block) world.NativeState {
	name, properties := material.EncodeBlock()
	rid, ok := c.BlockRegistry().StateToRuntimeID(name, properties)
	if !ok {
		panic(fmt.Sprintf("overworld: aquifer returned unregistered native carver material %s%v", name, properties))
	}
	return world.NativeState{Block: rid, Liquid: c.BlockRegistry().AirRuntimeID()}
}

func markCarverPostProcessing(result *world.GenerationResult, c *chunk.Chunk, x, y, z int32, mark bool) {
	if mark {
		result.MarkForPostProcessing(cube.Pos{int(x), int(y), int(z)}, c.Range())
	}
}

type modernCarverFluid struct {
	aquifer  *vanilla.OverworldAquifer
	surface  *modernSurface
	lattice  *vanilla.OverworldChunk
	chunk    *chunk.Chunk
	pos      world.ChunkPos
	airRID   uint32
	waterRID uint32
	lavaRID  uint32
}

func (a modernCarverFluid) CarveSubstance(x, y, z int32, density float32) (world.Block, bool) {
	material, schedule := a.aquifer.Substance(x, y, z, float64(density))
	switch material {
	case vanilla.AquiferSolid:
		return nil, false
	case vanilla.AquiferAir:
		return block.Air{}, false
	case vanilla.AquiferWater:
		return block.Water{Depth: 8, Still: true}, schedule
	case vanilla.AquiferLava:
		return block.Lava{Depth: 8, Still: true}, schedule
	default:
		panic("overworld: invalid aquifer material")
	}
}

func (a modernCarverFluid) CarveTopMaterial(x, y, z int32, hasFluid bool) (world.Block, bool) {
	rid, matched := a.surface.TopMaterial(a.pos, a.chunk, a.lattice, x, y, z, hasFluid)
	if !matched {
		return nil, false
	}
	material, ok := world.BlockByRuntimeID(rid)
	if !ok {
		panic(fmt.Sprintf("overworld: invalid carver top material runtime ID %d", rid))
	}
	return material, true
}

func (a modernCarverFluid) carveNativeSubstance(x, y, z int32, density float32) (rid uint32, isFluid, schedule, ok bool) {
	material, sched := a.aquifer.Substance(x, y, z, float64(density))
	switch material {
	case vanilla.AquiferSolid:
		return 0, false, false, false
	case vanilla.AquiferAir:
		return a.airRID, false, false, true
	case vanilla.AquiferWater:
		return a.waterRID, true, sched, true
	case vanilla.AquiferLava:
		return a.lavaRID, true, sched, true
	default:
		panic("overworld: invalid aquifer material")
	}
}

func (a modernCarverFluid) carveNativeTopMaterial(x, y, z int32, hasFluid bool) (uint32, bool) {
	return a.surface.TopMaterial(a.pos, a.chunk, a.lattice, x, y, z, hasFluid)
}
