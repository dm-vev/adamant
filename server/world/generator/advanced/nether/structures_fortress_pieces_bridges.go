package nether

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
)

type netherBridgeCrossing struct {
	bridgePieceBase
}

func newBridgeCrossing(componentType int, bb structureBB, facing cube.Direction) *netherBridgeCrossing {
	return &netherBridgeCrossing{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeCrossing(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -2, 0, 0, 7, 9, 7, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCrossing(depth, bb, facing)
}

func (p *netherBridgeCrossing) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 2, 0, false)
	p.getNextComponentX(start, pieces, r, 0, 2, false)
	p.getNextComponentZ(start, pieces, r, 0, 2, false)
}

func (p *netherBridgeCrossing) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	weFence, nsFence := p.netherBrickFenceRID(g, 4|8), p.netherBrickFenceRID(g, 1|2)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 6, 1, 6, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 6, 7, 6, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 1, 6, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 6, 1, 6, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 2, 0, 6, 6, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 2, 6, 6, 6, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 0, 6, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 5, 0, 6, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 2, 0, 6, 6, 1, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 2, 5, 6, 6, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 6, 0, 4, 6, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 0, 4, 5, 0, weFence, weFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 6, 6, 4, 6, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 6, 4, 5, 6, weFence, weFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 2, 0, 6, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 2, 0, 5, 4, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 6, 2, 6, 6, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 5, 2, 6, 5, 4, nsFence, nsFence, false, air)

	for i := 0; i <= 6; i++ {
		for j := 0; j <= 6; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}

type netherBridgeCrossing2 struct {
	bridgePieceBase
}

func newBridgeCrossing2(componentType int, bb structureBB, facing cube.Direction) *netherBridgeCrossing2 {
	return &netherBridgeCrossing2{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeCrossing2(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, 0, 0, 5, 7, 5, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCrossing2(depth, bb, facing)
}

func (p *netherBridgeCrossing2) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 1, 0, true)
	p.getNextComponentX(start, pieces, r, 0, 1, true)
	p.getNextComponentZ(start, pieces, r, 0, 1, true)
}

func (p *netherBridgeCrossing2) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 4, 1, 4, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 4, 5, 4, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 0, 5, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 0, 4, 5, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 4, 0, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 4, 4, 5, 4, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 6, 0, 4, 6, 4, brick, brick, false, air)

	for i := 0; i <= 4; i++ {
		for j := 0; j <= 4; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}

type netherBridgeCrossing3 struct {
	bridgePieceBase
}

func newBridgeCrossing3(componentType int, bb structureBB, facing cube.Direction) *netherBridgeCrossing3 {
	return &netherBridgeCrossing3{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func newBridgeCrossing3Start(r *vanilla.Random, x, z int, _ *Nether) *netherBridgeCrossing3 {
	facing := randomHorizontalFacing(r)
	bb := structureBB{
		minX: x,
		minY: 64,
		minZ: z,
		maxX: x + 19 - 1,
		maxY: 73,
		maxZ: z + 19 - 1,
	}
	return newBridgeCrossing3(0, bb, facing)
}

func createBridgeCrossing3(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -8, -3, 0, 19, 10, 19, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeCrossing3(depth, bb, facing)
}

func (p *netherBridgeCrossing3) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 8, 3, false)
	p.getNextComponentX(start, pieces, r, 3, 8, false)
	p.getNextComponentZ(start, pieces, r, 3, 8, false)
}

func (p *netherBridgeCrossing3) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 3, 0, 11, 4, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 7, 18, 4, 11, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 8, 5, 0, 10, 7, 18, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 5, 8, 18, 7, 10, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 5, 0, 7, 5, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 5, 11, 7, 5, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 5, 0, 11, 5, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 5, 11, 11, 5, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 7, 7, 5, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 5, 7, 18, 5, 7, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 11, 7, 5, 11, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 11, 5, 11, 18, 5, 11, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 2, 0, 11, 2, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 2, 13, 11, 2, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 0, 0, 11, 1, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 7, 0, 15, 11, 1, 18, brick, brick, false, air)

	for i := 7; i <= 11; i++ {
		for j := 0; j <= 2; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, 18-j, brick, g)
		}
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 7, 5, 2, 11, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 13, 2, 7, 18, 2, 11, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 7, 3, 1, 11, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 15, 0, 7, 18, 1, 11, brick, brick, false, air)

	for k := 0; k <= 2; k++ {
		for l := 7; l <= 11; l++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, k, -1, l, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, 18-k, -1, l, brick, g)
		}
	}

	return true
}

type netherBridgeEnd struct {
	bridgePieceBase
	fillSeed int32
}

func newBridgeEnd(componentType int, r *vanilla.Random, bb structureBB, facing cube.Direction) *netherBridgeEnd {
	return &netherBridgeEnd{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
		fillSeed:        r.NextInt32(),
	}
}

func createBridgeEnd(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, -3, 0, 5, 10, 8, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeEnd(depth, r, bb, facing)
}

func (p *netherBridgeEnd) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
}

func (p *netherBridgeEnd) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	rand := vanilla.NewLegacyRandom(int64(p.fillSeed))

	for i := 0; i <= 4; i++ {
		for j := 3; j <= 4; j++ {
			k := int(rand.NextInt(8))
			p.fillWithBlocks(c, chunkX, chunkZ, sbb, i, j, 0, i, j, k, brick, brick, false, g.airRID)
		}
	}

	l := int(rand.NextInt(8))
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 0, 0, 5, l, brick, brick, false, g.airRID)
	l = int(rand.NextInt(8))
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 5, 0, 4, 5, l, brick, brick, false, g.airRID)

	for i1 := 0; i1 <= 4; i1++ {
		k1 := int(rand.NextInt(5))
		p.fillWithBlocks(c, chunkX, chunkZ, sbb, i1, 2, 0, i1, 2, k1, brick, brick, false, g.airRID)
	}

	for j1 := 0; j1 <= 4; j1++ {
		for l1 := 0; l1 <= 1; l1++ {
			i2 := int(rand.NextInt(3))
			p.fillWithBlocks(c, chunkX, chunkZ, sbb, j1, l1, 0, j1, l1, i2, brick, brick, false, g.airRID)
		}
	}

	return true
}

type netherBridgeStairs struct {
	bridgePieceBase
}

func newBridgeStairs(componentType int, bb structureBB, facing cube.Direction) *netherBridgeStairs {
	return &netherBridgeStairs{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeStairs(pieces []bridgePiece, r *vanilla.Random, x, y, z int, depth int, facing cube.Direction) bridgePiece {
	bb := componentBB(x, y, z, -2, 0, 0, 7, 11, 7, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeStairs(depth, bb, facing)
}

func (p *netherBridgeStairs) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentZ(start, pieces, r, 6, 2, false)
}

func (p *netherBridgeStairs) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	weFence, nsFence := p.netherBrickFenceRID(g, 4|8), p.netherBrickFenceRID(g, 1|2)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 6, 1, 6, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 0, 2, 0, 6, 10, 6, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 1, 8, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 5, 2, 0, 6, 8, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 1, 0, 8, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 2, 1, 6, 8, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 2, 6, 5, 8, 6, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 2, 0, 5, 4, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 3, 2, 6, 5, 2, nsFence, nsFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 6, 3, 4, 6, 5, 4, nsFence, nsFence, false, air)
	p.setBlock(c, chunkX, chunkZ, sbb, 5, 2, 5, brick)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 2, 5, 4, 3, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 3, 2, 5, 3, 4, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 2, 5, 2, 5, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 2, 5, 1, 6, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 1, 7, 1, 5, 7, 4, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 6, 8, 2, 6, 8, 4, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 6, 0, 4, 8, 0, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 2, 5, 0, 4, 5, 0, weFence, weFence, false, air)

	for i := 0; i <= 6; i++ {
		for j := 0; j <= 6; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
		}
	}

	return true
}

type netherBridgeStraight struct {
	bridgePieceBase
}

func newBridgeStraight(componentType int, bb structureBB, facing cube.Direction) *netherBridgeStraight {
	return &netherBridgeStraight{
		bridgePieceBase: bridgePieceBase{bb: bb, facing: facing, componentType: componentType},
	}
}

func createBridgeStraight(pieces []bridgePiece, r *vanilla.Random, x, y, z int, facing cube.Direction, depth int) bridgePiece {
	bb := componentBB(x, y, z, -1, -3, 0, 5, 10, 19, facing)
	if !isAboveGround(bb) || findIntersecting(pieces, bb) != nil {
		return nil
	}
	return newBridgeStraight(depth, bb, facing)
}

func (p *netherBridgeStraight) buildComponent(start *netherBridgeStart, pieces []bridgePiece, r *vanilla.Random) {
	p.getNextComponentNormal(start, pieces, r, 1, 3, false)
}

func (p *netherBridgeStraight) addComponentParts(c fortressRegion, chunkX, chunkZ int, sbb structureBB, r *vanilla.Random, g *Nether) bool {
	brick := g.netherBricksRID
	nseFence, nswFence := p.netherBrickFenceRID(g, 1|2|8), p.netherBrickFenceRID(g, 1|2|4)
	air := g.airRID

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 0, 4, 4, 18, brick, brick, false, air)
	p.fillWithAir(c, chunkX, chunkZ, sbb, 1, 5, 0, 3, 7, 18, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 5, 0, 0, 5, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 5, 0, 4, 5, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 0, 4, 2, 5, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 2, 13, 4, 2, 18, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 0, 4, 1, 3, brick, brick, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 0, 15, 4, 1, 18, brick, brick, false, air)

	for i := 0; i <= 4; i++ {
		for j := 0; j <= 2; j++ {
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, j, brick, g)
			p.replaceAirAndLiquidDownwards(c, chunkX, chunkZ, sbb, i, -1, 18-j, brick, g)
		}
	}

	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 1, 1, 0, 4, 1, nseFence, nseFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 4, 0, 4, 4, nseFence, nseFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 3, 14, 0, 4, 14, nseFence, nseFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 0, 1, 17, 0, 4, 17, nseFence, nseFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 1, 1, 4, 4, 1, nswFence, nswFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 3, 4, 4, 4, 4, nswFence, nswFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 3, 14, 4, 4, 14, nswFence, nswFence, false, air)
	p.fillWithBlocks(c, chunkX, chunkZ, sbb, 4, 1, 17, 4, 4, 17, nswFence, nswFence, false, air)

	return true
}
