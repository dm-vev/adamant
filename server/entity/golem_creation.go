package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func trySpawnConstructedGolem(tx *world.Tx, pos cube.Pos) bool {
	return trySpawnGolemPattern(tx, pos) || trySpawnCopperGolemPattern(tx, pos)
}

// trySpawnGolemPattern checks the Java snow and iron golem patterns with pos as
// the newly placed carved pumpkin. It clears the pattern before adding the mob.
func trySpawnGolemPattern(tx *world.Tx, pos cube.Pos) bool {
	switch head := tx.Block(pos).(type) {
	case block.Pumpkin:
		if !head.Carved {
			return false
		}
	case block.LitPumpkin:
	default:
		return false
	}
	return forEachGolemPatternOrientation(func(right, up, _ cube.Pos) bool {
		base := pos.Sub(scalePos(up, 2))
		if ironGolemPattern(tx, pos, right, up) {
			clearIronGolemPattern(tx, pos, right, up)
			tx.AddEntity(world.EntitySpawnOpts{Position: base.Vec3Middle().Add(mgl64.Vec3{0, .05, 0})}.New(entityIronGolemType, ironGolemConfig{playerCreated: true}))
			return true
		}
		snowTop := pos.Sub(up)
		bottom := pos.Sub(scalePos(up, 2))
		if _, ok := tx.Block(snowTop).(block.Snow); !ok {
			return false
		}
		if _, ok := tx.Block(bottom).(block.Snow); !ok {
			return false
		}
		tx.SetBlock(pos, block.Air{}, nil)
		tx.SetBlock(snowTop, block.Air{}, nil)
		tx.SetBlock(bottom, block.Air{}, nil)
		tx.AddEntity(NewSnowGolem(world.EntitySpawnOpts{Position: bottom.Vec3Middle().Add(mgl64.Vec3{0, .05, 0})}))
		return true
	})
}

func forEachGolemPatternOrientation(visit func(right, up, forward cube.Pos) bool) bool {
	return forEachPatternOrientation(visit)
}

func ironGolemPattern(tx *world.Tx, head, right, up cube.Pos) bool {
	upper := head.Sub(up)
	base := head.Sub(scalePos(up, 2))
	_, center := tx.Block(upper).(block.Iron)
	_, bottom := tx.Block(base).(block.Iron)
	_, left := tx.Block(upper.Sub(right)).(block.Iron)
	_, rightIron := tx.Block(upper.Add(right)).(block.Iron)
	_, headLeftAir := tx.Block(head.Sub(right)).(block.Air)
	_, headRightAir := tx.Block(head.Add(right)).(block.Air)
	_, baseLeftAir := tx.Block(base.Sub(right)).(block.Air)
	_, baseRightAir := tx.Block(base.Add(right)).(block.Air)
	return center && bottom && left && rightIron && headLeftAir && headRightAir && baseLeftAir && baseRightAir
}

func clearIronGolemPattern(tx *world.Tx, head, right, up cube.Pos) {
	upper := head.Sub(up)
	base := head.Sub(scalePos(up, 2))
	for _, p := range [...]cube.Pos{head, upper, base, upper.Sub(right), upper.Add(right)} {
		tx.SetBlock(p, block.Air{}, nil)
	}
}
