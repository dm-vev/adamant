package nether

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
)

type netherBridgeEntrance struct {
	bridgePieceBase
}

func newBridgeEntrance(componentType int, bb structureBB, facing cube.Direction) *netherBridgeEntrance {
	return &netherBridgeEntrance{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeEntrance(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -5, -3, 0, 13, 14, 13, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeEntrance(depth, bb, facing)
}

func (p *netherBridgeEntrance) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 5, 3, true)
}

func (p *netherBridgeEntrance) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	defaultFence := p.netherBrickFenceRID(g, 0)
	weFence, nsFence := p.netherBrickFenceRID(g, 4|8), p.netherBrickFenceRID(g, 1|2)
	northEastFence, southEastFence := p.netherBrickFenceRID(g, 1|8), p.netherBrickFenceRID(g, 2|8)
	southWestFence, northWestFence := p.netherBrickFenceRID(g, 2|4), p.netherBrickFenceRID(g, 1|4)
	northSouthWest, northSouthEast := p.netherBrickFenceRID(g, 1|2|4), p.netherBrickFenceRID(g, 1|2|8)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 0, 12, 4, 12, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 5, 0, 12, 13, 12, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 0, 1, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 5, 0, 12, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 11, 4, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 5, 11, 10, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 9, 11, 7, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 0, 4, 12, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 5, 0, 10, 12, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 9, 0, 7, 12, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 11, 2, 10, 12, 10, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 8, 0, 7, 8, 0, defaultFence, defaultFence, false, air)

	for i := 1; i <= 11; i += 2 {
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, i, 10, 0, i, 11, 0, weFence, weFence, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, i, 10, 12, i, 11, 12, weFence, weFence, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 10, i, 0, 11, i, nsFence, nsFence, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 12, 10, i, 12, 11, i, nsFence, nsFence, false, air)
		p.setBlock(c, chunkX, chunkZ, sbb, i, 13, 0, brick)
		p.setBlock(c, chunkX, chunkZ, sbb, i, 13, 12, brick)
		p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, i, brick)
		p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, i, brick)
		if i != 11 {
			p.setBlock(c, chunkX, chunkZ, sbb, i+1, 13, 0, weFence)
			p.setBlock(c, chunkX, chunkZ, sbb, i+1, 13, 12, weFence)
			p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, i+1, nsFence)
			p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, i+1, nsFence)
		}
	}

	p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, 0, northEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, 12, southEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, 12, southWestFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, 0, northWestFence)

	for k := 3; k <= 9; k += 2 {
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 7, k, 1, 8, k, northSouthWest, northSouthWest, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 7, k, 11, 8, k, northSouthEast, northSouthEast, false, air)
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 0, 8, 2, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 4, 12, 2, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 0, 0, 8, 1, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 0, 9, 8, 1, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 4, 3, 1, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 9, 0, 4, 12, 1, 8, brick, brick, false, air)

	for l := 4; l <= 8; l++ {
		for j := 0; j <= 2; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, l, -1, j, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, l, -1, 12-j, brick, g)
		}
	}

	for i1 := 0; i1 <= 2; i1++ {
		for j1 := 4; j1 <= 8; j1++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i1, -1, j1, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, 12-i1, -1, j1, brick, g)
		}
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 5, 5, 7, 5, 7, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 6, 1, 6, 6, 4, 6, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 6, 0, 6, brick)
	p.setBlock(c, chunkX, chunkZ, sbb, 6, 5, 6, g.lavaFlowRID)

	return true
}

type netherBridgeNetherStalkRoom struct {
	bridgePieceBase
}

func newBridgeNetherStalkRoom(componentType int, bb structureBB, facing cube.Direction) *netherBridgeNetherStalkRoom {
	return &netherBridgeNetherStalkRoom{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeNetherStalkRoom(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -5, -3, 0, 13, 14, 13, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeNetherStalkRoom(depth, bb, facing)
}

func (p *netherBridgeNetherStalkRoom) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 5, 3, true)
	p.getNextComponentNormal(start, pieces, r, 5, 11, true)
}

func (p *netherBridgeNetherStalkRoom) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	weFence, nsFence := p.netherBrickFenceRID(g, 4|8), p.netherBrickFenceRID(g, 1|2)
	northEastFence, southEastFence := p.netherBrickFenceRID(g, 1|8), p.netherBrickFenceRID(g, 2|8)
	southWestFence, northWestFence := p.netherBrickFenceRID(g, 2|4), p.netherBrickFenceRID(g, 1|4)
	northSouthWest, northSouthEast := p.netherBrickFenceRID(g, 1|2|4), p.netherBrickFenceRID(g, 1|2|8)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 0, 12, 4, 12, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 5, 0, 12, 13, 12, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 0, 1, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 5, 0, 12, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 11, 4, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 5, 11, 10, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 9, 11, 7, 12, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 0, 4, 12, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 5, 0, 10, 12, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 9, 0, 7, 12, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 11, 2, 10, 12, 10, brick, brick, false, air)

	for i := 1; i <= 11; i += 2 {
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, i, 10, 0, i, 11, 0, weFence, weFence, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, i, 10, 12, i, 11, 12, weFence, weFence, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 10, i, 0, 11, i, nsFence, nsFence, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 12, 10, i, 12, 11, i, nsFence, nsFence, false, air)
		p.setBlock(c, chunkX, chunkZ, sbb, i, 13, 0, brick)
		p.setBlock(c, chunkX, chunkZ, sbb, i, 13, 12, brick)
		p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, i, brick)
		p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, i, brick)
		if i != 11 {
			p.setBlock(c, chunkX, chunkZ, sbb, i+1, 13, 0, weFence)
			p.setBlock(c, chunkX, chunkZ, sbb, i+1, 13, 12, weFence)
			p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, i+1, nsFence)
			p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, i+1, nsFence)
		}
	}

	p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, 0, northEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 0, 13, 12, southEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, 12, southWestFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 12, 13, 0, northWestFence)

	for j1 := 3; j1 <= 9; j1 += 2 {
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 7, j1, 1, 8, j1, northSouthWest, northSouthWest, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 7, j1, 11, 8, j1, northSouthEast, northSouthEast, false, air)
	}

	for j := 0; j <= 6; j++ {
		k := j + 4

		for l := 5; l <= 7; l++ {
			p.setStairs(c, chunkX, chunkZ, sbb, l, 5+j, k, cube.North, g)
		}

		if k >= 5 && k <= 8 {
			p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 5, k, 7, j+4, k, brick, brick, false, air)
		} else if k >= 9 && k <= 10 {
			p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 8, k, 7, j+4, k, brick, brick, false, air)
		}

		if j >= 1 {
			p.fillWithAir(c, chunkX, chunkZ, sbb, 5, 6+j, k, 7, 9+j, k, air)
		}
	}

	for k1 := 5; k1 <= 7; k1++ {
		p.setStairs(c, chunkX, chunkZ, sbb, k1, 12, 11, cube.North, g)
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 6, 7, 5, 7, 7, northSouthEast, northSouthEast, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 6, 7, 7, 7, 7, northSouthWest, northSouthWest, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 5, 13, 12, 7, 13, 12, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 2, 3, 5, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 9, 3, 5, 10, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 4, 2, 5, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 9, 5, 2, 10, 5, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 9, 5, 9, 10, 5, 10, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 10, 5, 4, 10, 5, 8, brick, brick, false, air)
	p.setStairs(c, chunkX, chunkZ, sbb, 4, 5, 2, cube.West, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 4, 5, 3, cube.West, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 4, 5, 9, cube.West, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 4, 5, 10, cube.West, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 8, 5, 2, cube.East, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 8, 5, 3, cube.East, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 8, 5, 9, cube.East, g)
	p.setStairs(c, chunkX, chunkZ, sbb, 8, 5, 10, cube.East, g)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 3, 4, 4, 4, 4, 8, g.soulSandRID, g.soulSandRID, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 4, 4, 9, 4, 8, g.soulSandRID, g.soulSandRID, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 3, 5, 4, 4, 5, 8, g.netherWartRID, g.netherWartRID, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 5, 4, 9, 5, 8, g.netherWartRID, g.netherWartRID, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 0, 8, 2, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 4, 12, 2, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 0, 0, 8, 1, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 0, 9, 8, 1, 12, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 4, 3, 1, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 9, 0, 4, 12, 1, 8, brick, brick, false, air)

	for l1 := 4; l1 <= 8; l1++ {
		for i1 := 0; i1 <= 2; i1++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, l1, -1, i1, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, l1, -1, 12-i1, brick, g)
		}
	}

	for i2 := 0; i2 <= 2; i2++ {
		for j2 := 4; j2 <= 8; j2++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i2, -1, j2, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, 12-i2, -1, j2, brick, g)
		}
	}

	return true
}

type netherBridgeThrone struct {
	bridgePieceBase
	hasSpawner bool
}

func newBridgeThrone(componentType int, bb structureBB, facing cube.Direction) *netherBridgeThrone {
	return &netherBridgeThrone{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeThrone(pieces []bridgePiece, r *vanilla.Random, x, y, z int, depth int, facing cube.Direction) bridgePiece {
	bb := componentBB(x, y, z, -2, 0, 0, 7, 8, 9, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeThrone(depth, bb, facing)
}

func (p *netherBridgeThrone) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
}

func (p *netherBridgeThrone) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	westFence, eastFence := p.netherBrickFenceRID(g, 4), p.netherBrickFenceRID(g, 8)
	northEastFence, northWestFence := p.netherBrickFenceRID(g, 1|8), p.netherBrickFenceRID(g, 1|4)
	southEastFence, southWestFence := p.netherBrickFenceRID(g, 2|8), p.netherBrickFenceRID(g, 2|4)
	weFence, nsFence := p.netherBrickFenceRID(g, 4|8), p.netherBrickFenceRID(g, 1|2)
	air := g.airRID

	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 6, 7, 7, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 0, 0, 5, 1, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 2, 1, 5, 2, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 3, 2, 5, 3, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 4, 3, 5, 4, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 2, 0, 1, 4, 2, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 2, 0, 5, 4, 2, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 5, 2, 1, 5, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 5, 2, 5, 5, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 3, 0, 5, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 5, 3, 6, 5, 8, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 5, 8, 5, 5, 8, brick, brick, false, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 1, 6, 3, westFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 5, 6, 3, eastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 0, 6, 3, northEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 6, 6, 3, northWestFence)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 4, 0, 6, 7, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 6, 4, 6, 6, 7, nsFence, nsFence, false, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 0, 6, 8, southEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 6, 6, 8, southWestFence)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 6, 8, 5, 6, 8, weFence, weFence, false, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 1, 7, 8, eastFence)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 7, 8, 4, 7, 8, weFence, weFence, false, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 5, 7, 8, westFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 2, 8, 8, eastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 3, 8, 8, weFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 4, 8, 8, westFence)

	if !p.hasSpawner && p.isInside(sbb, 3, 5, 5) {
		p.hasSpawner = true
		if p.state != nil {
			p.state.SpawnerPlaced = true
		}
		if g.spawnerRID != 0 {
			wx, wy, wz := p.getXWithOffset(3, 5), p.getYWithOffset(5), p.getZWithOffset(3, 5)
			p.setBlock(c, chunkX, chunkZ, sbb, 3, 5, 5, g.spawnerRID)
			pos := cube.Pos{wx, wy, wz}
			p.recordBlockEntity(pos, map[string]any{
				"id": "minecraft:mob_spawner", "x": int32(wx), "y": int32(wy), "z": int32(wz),
				"SpawnData": map[string]any{"entity": map[string]any{"id": "minecraft:blaze"}},
				"Delay":     int16(20), "MinSpawnDelay": int16(200), "MaxSpawnDelay": int16(800),
				"SpawnCount": int16(4), "MaxNearbyEntities": int16(6), "RequiredPlayerRange": int16(16), "SpawnRange": int16(4),
			})
		}
	}

	for i := 0; i <= 6; i++ {
		for j := 0; j <= 6; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}
