package overworld

import (
	"fmt"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

const (
	surfaceAir = iota
	surfaceBedrock
	surfaceDeepslate
	surfaceStone
	surfaceDirt
	surfaceGrass
	surfacePodzol
	surfaceCoarseDirt
	surfaceMycelium
	surfaceCalcite
	surfaceGravel
	surfaceSand
	surfaceSandstone
	surfaceRedSand
	surfaceRedSandstone
	surfaceTerracotta
	surfaceOrangeTerracotta
	surfaceWhiteTerracotta
	surfaceYellowTerracotta
	surfaceBrownTerracotta
	surfaceRedTerracotta
	surfaceLightGrayTerracotta
	surfacePackedIce
	surfaceSnowBlock
	surfaceMud
	surfacePowderSnow
	surfaceIce
	surfaceWater
	surfaceCinnabar
	surfaceSulfur
	surfaceCopperOre
	surfaceRawCopperBlock
	surfaceGranite
	surfaceDeepslateIronOre
	surfaceRawIronBlock
	surfaceTuff
	surfaceBlockCount
)

var surfaceBlockNames = [surfaceBlockCount]string{
	"minecraft:air", "minecraft:bedrock", "minecraft:deepslate", "minecraft:stone", "minecraft:dirt", "minecraft:grass_block", "minecraft:podzol", "minecraft:coarse_dirt", "minecraft:mycelium", "minecraft:calcite",
	"minecraft:gravel", "minecraft:sand", "minecraft:sandstone", "minecraft:red_sand", "minecraft:red_sandstone", "minecraft:terracotta", "minecraft:orange_terracotta", "minecraft:white_terracotta",
	"minecraft:yellow_terracotta", "minecraft:brown_terracotta", "minecraft:red_terracotta", "minecraft:light_gray_terracotta", "minecraft:packed_ice", "minecraft:snow_block",
	"minecraft:mud", "minecraft:powder_snow", "minecraft:ice", "minecraft:water", "minecraft:cinnabar", "minecraft:sulfur", "minecraft:copper_ore", "minecraft:raw_copper_block", "minecraft:granite",
	"minecraft:deepslate_iron_ore", "minecraft:raw_iron_block", "minecraft:tuff",
}

type surfaceBlocks [surfaceBlockCount]uint32

func resolveSurfaceBlocks(registry chunk.BlockRegistry) surfaceBlocks {
	var blocks surfaceBlocks
	for i, name := range surfaceBlockNames {
		blocks[i] = resolveSurfaceBlock(registry, name)
	}
	return blocks
}

func surfaceBlockIndex(name string) int {
	switch name {
	case "air":
		return surfaceAir
	case "bedrock":
		return surfaceBedrock
	case "deepslate":
		return surfaceDeepslate
	case "stone":
		return surfaceStone
	case "dirt":
		return surfaceDirt
	case "grass_block":
		return surfaceGrass
	case "podzol":
		return surfacePodzol
	case "coarse_dirt":
		return surfaceCoarseDirt
	case "mycelium":
		return surfaceMycelium
	case "calcite":
		return surfaceCalcite
	case "gravel":
		return surfaceGravel
	case "sand":
		return surfaceSand
	case "sandstone":
		return surfaceSandstone
	case "red_sand":
		return surfaceRedSand
	case "red_sandstone":
		return surfaceRedSandstone
	case "terracotta":
		return surfaceTerracotta
	case "orange_terracotta":
		return surfaceOrangeTerracotta
	case "white_terracotta":
		return surfaceWhiteTerracotta
	case "yellow_terracotta":
		return surfaceYellowTerracotta
	case "brown_terracotta":
		return surfaceBrownTerracotta
	case "red_terracotta":
		return surfaceRedTerracotta
	case "light_gray_terracotta":
		return surfaceLightGrayTerracotta
	case "packed_ice":
		return surfacePackedIce
	case "snow_block":
		return surfaceSnowBlock
	case "mud":
		return surfaceMud
	case "powder_snow":
		return surfacePowderSnow
	case "ice":
		return surfaceIce
	case "water":
		return surfaceWater
	case "cinnabar":
		return surfaceCinnabar
	case "sulfur":
		return surfaceSulfur
	case "copper_ore":
		return surfaceCopperOre
	case "raw_copper_block":
		return surfaceRawCopperBlock
	case "granite":
		return surfaceGranite
	case "deepslate_iron_ore":
		return surfaceDeepslateIronOre
	case "raw_iron_block":
		return surfaceRawIronBlock
	case "tuff":
		return surfaceTuff
	default:
		panic("unknown modern surface material " + name)
	}
}

func (b surfaceBlocks) id(name string) uint32 { return b[surfaceBlockIndex(name)] }

func resolveSurfaceBlockID(registry chunk.BlockRegistry, name string) uint32 {
	return resolveSurfaceBlock(registry, surfaceBlockNames[surfaceBlockIndex(name)])
}

func resolveSurfaceBlock(registry chunk.BlockRegistry, name string) uint32 {
	state, err := world.ResolveState(registry, world.BlockState{Name: name})
	if err != nil {
		panic(fmt.Sprintf("modern surface material %s: %v", name, err))
	}
	return state.Block
}
