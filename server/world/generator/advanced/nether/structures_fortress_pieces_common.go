package nether

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
)

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func mirrorLeftRight(dir cube.Direction) cube.Direction {
	switch dir {
	case cube.North:
		return cube.South
	case cube.South:
		return cube.North
	default:
		return dir
	}
}

func (p *bridgePieceBase) rotatedFacing(dir cube.Direction) cube.Direction {
	switch p.facing {
	case cube.South:
		return mirrorLeftRight(dir)
	case cube.West:
		return mirrorLeftRight(dir).RotateRight()
	case cube.East:
		return dir.RotateRight()
	default:
		return dir
	}
}

func (p *bridgePieceBase) isInside(sbb structureBB, x, y, z int) bool {
	wx := p.getXWithOffset(x, z)
	wy := p.getYWithOffset(y)
	wz := p.getZWithOffset(x, z)
	return sbb.isVecInside(wx, wy, wz)
}

func (p *bridgePieceBase) setStairs(c fortressRegion, chunkX, chunkZ int, sbb structureBB, x, y, z int, facing cube.Direction, g *Nether) {
	dir := p.rotatedFacing(facing)
	p.setBlock(c, chunkX, chunkZ, sbb, x, y, z, g.netherBrickStairsRID[dir])
}

func (p *bridgePieceBase) generateChest(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, x, y, z int, g *Nether) bool {
	if g.chestRID == 0 {
		return false
	}
	wx := p.getXWithOffset(x, z)
	wy := p.getYWithOffset(y)
	wz := p.getZWithOffset(x, z)
	if !sbb.isVecInside(wx, wy, wz) {
		return false
	}
	if wx>>4 != chunkX || wz>>4 != chunkZ {
		return false
	}
	minY := int(c.Range().Min())
	maxY := int(c.Range().Max())
	if wy < minY || wy > maxY {
		return false
	}
	if c.Block(uint8(wx&15), int16(wy), uint8(wz&15), 0) == g.chestRID {
		return false
	}
	p.setBlock(c, chunkX, chunkZ, sbb, x, y, z, g.chestRID)
	lootSeed := r.NextLong()
	pos := cube.Pos{wx, wy, wz}
	p.recordBlockEntity(pos, map[string]any{
		"id": "minecraft:chest", "x": int32(wx), "y": int32(wy), "z": int32(wz),
		"LootTable": "minecraft:chests/nether_bridge", "LootTableSeed": lootSeed,
	})
	return true
}

func (p *bridgePieceBase) recordBlockEntity(pos cube.Pos, data map[string]any) {
	if p.placement == nil {
		panic("nether: fortress block entity has no placement sink")
	}
	for i := len(p.placement.Blocks) - 1; i >= 0; i-- {
		block := &p.placement.Blocks[i]
		if block.Pos == [3]int32{int32(pos[0]), int32(pos[1]), int32(pos[2])} {
			block.NBT = data
			return
		}
	}
	panic("nether: fortress block entity has no matching block write")
}

func randomHorizontalFacing(r *vanilla.Random) cube.Direction {
	switch r.NextInt(4) {
	case 0:
		return cube.North
	case 1:
		return cube.East
	case 2:
		return cube.South
	default:
		return cube.West
	}
}

func createBridgePiece(kind bridgePieceKind, pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	switch kind {
	case bridgeStraight:
		return createBridgeStraight(pieces, r, x, y, z, facing, depth)
	case bridgeCrossing3:
		return createBridgeCrossing3(pieces, r, x, y, z, facing, depth)
	case bridgeCrossing:
		return createBridgeCrossing(pieces, r, x, y, z, facing, depth)
	case bridgeStairs:
		return createBridgeStairs(pieces, r, x, y, z, depth, facing)
	case bridgeThrone:
		return createBridgeThrone(pieces, r, x, y, z, depth, facing)
	case bridgeEntrance:
		return createBridgeEntrance(pieces, r, x, y, z, facing, depth)
	case bridgeCorridor5:
		return createBridgeCorridor5(pieces, r, x, y, z, facing, depth)
	case bridgeCrossing2:
		return createBridgeCrossing2(pieces, r, x, y, z, facing, depth)
	case bridgeCorridor2:
		return createBridgeCorridor2(pieces, r, x, y, z, facing, depth)
	case bridgeCorridor:
		return createBridgeCorridor(pieces, r, x, y, z, facing, depth)
	case bridgeCorridor3:
		return createBridgeCorridor3(pieces, r, x, y, z, facing, depth)
	case bridgeCorridor4:
		return createBridgeCorridor4(pieces, r, x, y, z, facing, depth)
	case bridgeNetherStalkRoom:
		return createBridgeNetherStalkRoom(pieces, r, x, y, z, facing, depth)
	case bridgeEnd:
		return createBridgeEnd(pieces, r, x, y, z, facing, depth)
	default:
		return nil
	}
}
