package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// pathBlockAt treats missing and out-of-bounds blocks as air for both
// line-of-sight checks and pathfinding.
func pathBlockAt(tx interface {
	Range() cube.Range
	BlockLoaded(cube.Pos) (world.Block, bool)
}, pos cube.Pos) world.Block {
	if pos.OutOfBounds(tx.Range()) {
		return block.Air{}
	}
	b, ok := tx.BlockLoaded(pos)
	if !ok {
		return block.Air{}
	}
	return b
}

// lineOfSight reports if no block collides with the line between two eyes
// within 128 blocks, as LivingEntity.hasLineOfSight.
func lineOfSight(tx *world.Tx, from, to mgl64.Vec3) bool {
	if to.Sub(from).Len() > 128 {
		return false
	}
	return clipMiss(tx, from, to)
}

// clipMiss reports if a line misses the collision shapes of all blocks, as a
// clip with ClipContext.Block.COLLIDER and no fluid misses.
func clipMiss(tx *world.Tx, from, to mgl64.Vec3) bool {
	miss := true
	trace.TraverseBlocks(from, to, func(pos cube.Pos) bool {
		b := pathBlockAt(tx, pos)
		if _, hit := trace.BlockIntercept(pos, tx, b, from, to, trace.CollisionShape); hit {
			miss = false
			return false
		}
		return true
	})
	return miss
}

// clipMissFluids reports if a line from one position to another passes no
// collision box of a block and no liquid, as a Level.clip with
// ClipContext.Fluid.ANY misses.
func clipMissFluids(tx *world.Tx, from, to mgl64.Vec3) bool {
	miss := true
	trace.TraverseBlocks(from, to, func(pos cube.Pos) bool {
		b := pathBlockAt(tx, pos)
		if _, hit := trace.BlockIntercept(pos, tx, b, from, to, trace.CollisionShape); hit {
			miss = false
			return false
		}
		if _, ok := tx.LiquidRID(pos); ok {
			if l, ok := tx.Liquid(pos); ok {
				box := cube.Box(0, 0, 0, 1, liquidHeight(tx, pos, l), 1).Translate(pos.Vec3())
				if _, hit := trace.BBoxIntercept(box, from, to); hit {
					miss = false
					return false
				}
			}
		}
		return true
	})
	return miss
}
