package nether

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
)

type netherBridgeCorridor struct {
	bridgePieceBase
	chest bool
}

func newBridgeCorridor(componentType int, r *vanilla.Random, bb structureBB, facing cube.Direction) *netherBridgeCorridor {
	return &netherBridgeCorridor{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
		chest:           r.NextInt(3) == 0,
	}
}

func createBridgeCorridor(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, 0, 0, 5, 7, 5, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCorridor(depth, r, bb, facing)
}

func (p *netherBridgeCorridor) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentX(start, pieces, r, 0, 1, true)
}

func (p *netherBridgeCorridor) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	nsFence, weFence := p.netherBrickFenceRID(g, 1|2), p.netherBrickFenceRID(g, 4|8)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 4, 1, 4, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 4, 5, 4, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 0, 4, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 3, 1, 4, 4, 1, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 3, 3, 4, 4, 3, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 0, 5, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 4, 3, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 3, 4, 1, 4, 4, weFence, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 3, 3, 4, 3, 4, 4, weFence, brick, false, air)

	if p.chest && p.isInside(sbb, 3, 2, 3) {
		p.chest = false
		if p.state != nil {
			p.state.ChestPlaced = true
		}
		p.generateChest(c, chunkX, chunkZ, sbb, r, 3, 2, 3, g)
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 0, 4, 6, 4, brick, brick, false, air)

	for i := 0; i <= 4; i++ {
		for j := 0; j <= 4; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}

type netherBridgeCorridor2 struct {
	bridgePieceBase
	chest bool
}

func newBridgeCorridor2(componentType int, r *vanilla.Random, bb structureBB, facing cube.Direction) *netherBridgeCorridor2 {
	return &netherBridgeCorridor2{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
		chest:           r.NextInt(3) == 0,
	}
}

func createBridgeCorridor2(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, 0, 0, 5, 7, 5, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCorridor2(depth, r, bb, facing)
}

func (p *netherBridgeCorridor2) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentZ(start, pieces, r, 0, 1, true)
}

func (p *netherBridgeCorridor2) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	nsFence, weFence := p.netherBrickFenceRID(g, 1|2), p.netherBrickFenceRID(g, 4|8)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 4, 1, 4, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 4, 5, 4, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 0, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 1, 0, 4, 1, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 3, 0, 4, 3, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 0, 4, 5, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 2, 4, 4, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 3, 4, 1, 4, 4, weFence, weFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 3, 3, 4, 3, 4, 4, weFence, weFence, false, air)

	if p.chest && p.isInside(sbb, 1, 2, 3) {
		p.chest = false
		if p.state != nil {
			p.state.ChestPlaced = true
		}
		p.generateChest(c, chunkX, chunkZ, sbb, r, 1, 2, 3, g)
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 0, 4, 6, 4, brick, brick, false, air)

	for i := 0; i <= 4; i++ {
		for j := 0; j <= 4; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}

type netherBridgeCorridor3 struct {
	bridgePieceBase
}

func newBridgeCorridor3(componentType int, bb structureBB, facing cube.Direction) *netherBridgeCorridor3 {
	return &netherBridgeCorridor3{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeCorridor3(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, -7, 0, 5, 14, 10, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCorridor3(depth, bb, facing)
}

func (p *netherBridgeCorridor3) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 1, 0, true)
}

func (p *netherBridgeCorridor3) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	fence := p.netherBrickFenceRID(g, 1|2)
	air := g.airRID

	for i := 0; i <= 9; i++ {
		j := maxInt(1, 7-i)
		k := minInt(maxInt(j+5, 14-i), 13)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, i, 4, j, i, brick, brick, false, air)
		p.fillWithAir(c, chunkX, chunkZ, sbb, 1, j+1, i, 3, k-1, i, air)

		if i <= 6 {
			p.setStairs(c, chunkX, chunkZ, sbb, 1, j+1, i, cube.South, g)
			p.setStairs(c, chunkX, chunkZ, sbb, 2, j+1, i, cube.South, g)
			p.setStairs(c, chunkX, chunkZ, sbb, 3, j+1, i, cube.South, g)
		}

		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, k, i, 4, k, i, brick, brick, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, j+1, i, 0, k-1, i, brick, brick, false, air)
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, j+1, i, 4, k-1, i, brick, brick, false, air)

		if i&1 == 0 {
			p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, j+2, i, 0, j+3, i, fence, fence, false, air)
			p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, j+2, i, 4, j+3, i, fence, fence, false, air)
		}

		for i1 := 0; i1 <= 4; i1++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i1, -1, i, brick, g)
		}
	}

	return true
}

type netherBridgeCorridor4 struct {
	bridgePieceBase
}

func newBridgeCorridor4(componentType int, bb structureBB, facing cube.Direction) *netherBridgeCorridor4 {
	return &netherBridgeCorridor4{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeCorridor4(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -3, 0, 0, 9, 7, 9, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCorridor4(depth, bb, facing)
}

func (p *netherBridgeCorridor4) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	i := 1
	if p.facing == cube.West || p.facing == cube.North {
		i = 5
	}
	p.getNextComponentX(start, pieces, r, 0, i, r.NextInt(8) > 0)
	p.getNextComponentZ(start, pieces, r, 0, i, r.NextInt(8) > 0)
}

func (p *netherBridgeCorridor4) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	weFence, nsFence := p.netherBrickFenceRID(g, 4|8), p.netherBrickFenceRID(g, 1|2)
	southEastFence, southWestFence := p.netherBrickFenceRID(g, 2|8), p.netherBrickFenceRID(g, 2|4)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 8, 1, 8, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 8, 5, 8, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 0, 8, 6, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 2, 5, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 2, 0, 8, 5, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 3, 0, 1, 4, 0, weFence, weFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 3, 0, 7, 4, 0, weFence, weFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 4, 8, 2, 8, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 1, 1, 4, 2, 2, 4, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 6, 1, 4, 7, 2, 4, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 3, 8, 7, 3, 8, weFence, weFence, false, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 0, 3, 8, southEastFence)
	p.setBlock(c, chunkX, chunkZ, sbb, 8, 3, 8, southWestFence)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 6, 0, 3, 7, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 3, 6, 8, 3, 7, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 4, 0, 5, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 8, 3, 4, 8, 5, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 3, 5, 2, 5, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 3, 5, 7, 5, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 4, 5, 1, 5, 5, weFence, weFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 4, 5, 7, 5, 5, weFence, weFence, false, air)

	for i := 0; i <= 5; i++ {
		for j := 0; j <= 8; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, j, -1, i, brick, g)
		}
	}

	return true
}

type netherBridgeCorridor5 struct {
	bridgePieceBase
}

func newBridgeCorridor5(componentType int, bb structureBB, facing cube.Direction) *netherBridgeCorridor5 {
	return &netherBridgeCorridor5{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeCorridor5(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, 0, 0, 5, 7, 5, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCorridor5(depth, bb, facing)
}

func (p *netherBridgeCorridor5) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 1, 0, true)
}

func (p *netherBridgeCorridor5) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	fence := p.netherBrickFenceRID(g, 1|2)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 4, 1, 4, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 4, 5, 4, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 0, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 0, 4, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 1, 0, 4, 1, fence, fence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 3, 0, 4, 3, fence, fence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 3, 1, 4, 4, 1, fence, fence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 3, 3, 4, 4, 3, fence, fence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 0, 4, 6, 4, brick, brick, false, air)

	for i := 0; i <= 4; i++ {
		for j := 0; j <= 4; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}
