package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// manhattanOrdered ports BlockPos.manhattanOrdered: the blocks within reach of
// origin on each axis, by Manhattan distance up to maxDepth, until visit
// returns false.
func manhattanOrdered(origin cube.Pos, reachX, reachY, reachZ, maxDepth int, visit func(cube.Pos) bool) {
	for depth := 0; depth <= maxDepth; depth++ {
		maxX := min(reachX, depth)
		for x := -maxX; x <= maxX; x++ {
			maxY := min(reachY, depth-absInt(x))
			for y := -maxY; y <= maxY; y++ {
				z := depth - absInt(x) - absInt(y)
				if z > reachZ {
					continue
				}
				if !visit(origin.Add(cube.Pos{x, y, z})) {
					return
				}
				if z != 0 && !visit(origin.Add(cube.Pos{x, y, -z})) {
					return
				}
			}
		}
	}
}

// findManhattan ports Level.findBlocksInBoxByManhattanDistance with a
// filter: the first position within r of origin, nearest first, for which
// match returns true.
func findManhattan(origin cube.Pos, r int, match func(cube.Pos) bool) (cube.Pos, bool) {
	var found cube.Pos
	ok := false
	manhattanOrdered(origin, r, r, r, 3*r, func(p cube.Pos) bool {
		if match(p) {
			found, ok = p, true
			return false
		}
		return true
	})
	return found, ok
}

// findManhattanBox ports Level.findBlocksInBoxByManhattanDistance with a
// filter: the first position within h blocks sideways and v up or down of
// origin, nearest first, for which match returns true.
func findManhattanBox(origin cube.Pos, h, v int, match func(cube.Pos) bool) (cube.Pos, bool) {
	var found cube.Pos
	ok := false
	manhattanOrdered(origin, h, v, h, h+v+h, func(p cube.Pos) bool {
		if match(p) {
			found, ok = p, true
			return false
		}
		return true
	})
	return found, ok
}

// sheepGrass reports whether pos holds a grass block.
func sheepGrass(tx *world.Tx, pos cube.Pos) bool {
	_, ok := tx.Block(pos).(block.Grass)
	return ok
}

// collisionEmpty reports if the block at pos has no collision shape.
func collisionEmpty(tx *world.Tx, pos cube.Pos) bool {
	return len(tx.Block(pos).Model().BBox(pos, tx)) == 0
}

// newTryFindLand ports TryFindLand: a mob in water walks, every three
// seconds, to the nearest spot within range out of water above a sturdy
// block.
func newTryFindLand(r int, speed float64) *oneShot {
	var nextOK int64
	return newOneShot([]memoryCondition{{memAttackTarget, memAbsent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered}}, func(m *Mob, b *brain, time int64) bool {
		at := m.BlockPos()
		if !pathWater(m.tx, at) {
			return false
		}
		if time < nextOK {
			nextOK = time + 60
			return true
		}
		if p, ok := findManhattan(at, r, func(p cube.Pos) bool {
			if p[0] == at[0] && p[2] == at[2] {
				return false
			}
			if _, liquid := m.tx.Liquid(p); liquid {
				return false
			}
			below := p.Side(cube.FaceDown)
			return collisionEmpty(m.tx, p) && m.tx.Block(below).Model().FaceSolid(below, cube.FaceUp, m.tx)
		}); ok {
			b.set(memLookTarget, newBlockPosTracker(p))
			b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(p), speed: speed, closeEnough: 1})
		}
		nextOK = time + 60
		return true
	})
}

// newTryFindLandNearLiquid ports TryFindLandNearLiquid: a mob out of water
// walks, every two seconds, to the nearest spot within range on a block
// beside air over water.
func newTryFindLandNearLiquid(r int, speed float64) *oneShot {
	var nextOK int64
	return newOneShot([]memoryCondition{{memAttackTarget, memAbsent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered}}, func(m *Mob, b *brain, time int64) bool {
		at := m.BlockPos()
		if pathWater(m.tx, at) {
			return false
		}
		if time < nextOK {
			nextOK = time + 40
			return true
		}
		if p, ok := findManhattan(at, r, func(p cube.Pos) bool {
			if p[0] == at[0] && p[2] == at[2] || !collisionEmpty(m.tx, p) || collisionEmpty(m.tx, p.Side(cube.FaceDown)) {
				return false
			}
			for _, f := range cube.HorizontalFaces() {
				side := p.Side(f)
				if isAir(m.tx.Block(side)) && pathWater(m.tx, side.Side(cube.FaceDown)) {
					return true
				}
			}
			return false
		}); ok {
			b.set(memLookTarget, newBlockPosTracker(p))
			b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(p), speed: speed})
		}
		nextOK = time + 40
		return true
	})
}

// newTryFindLiquid ports TryFindLiquid for water: a mob out of water walks,
// every two seconds, to the nearest water within range, open to the sky if
// it finds any.
func newTryFindLiquid(r int, speed float64) *oneShot {
	var nextOK int64
	return newOneShot([]memoryCondition{{memAttackTarget, memAbsent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered}}, func(m *Mob, b *brain, time int64) bool {
		at := m.BlockPos()
		if pathWater(m.tx, at) {
			return false
		}
		if time < nextOK {
			nextOK = time + 22
			return true
		}
		var found *cube.Pos
		manhattanOrdered(at, r, r, r, 3*r, func(p cube.Pos) bool {
			if p[0] == at[0] && p[2] == at[2] {
				return true
			}
			if _, ok := m.tx.Block(p).(block.Water); !ok {
				return true
			}
			if isAir(m.tx.Block(p.Side(cube.FaceUp))) {
				found = &p
				return false
			}
			if found == nil && p.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 1.5*1.5 {
				found = &p
			}
			return true
		})
		if found != nil {
			b.set(memLookTarget, newBlockPosTracker(*found))
			b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(*found), speed: speed})
		}
		nextOK = time + 40
		return true
	})
}

// newInteractWithDoor ports InteractWithDoor: a mob opens the wooden doors
// along its path and closes those it opened or passed once it is through,
// unless one of its kind is coming through behind it.
func newInteractWithDoor() *oneShot {
	var (
		lastNode  *pathNodeData
		cooldown  int
		openDoor  = func(m *Mob, pos cube.Pos) { setDoorOpen(m.tx, pos, true) }
		rememberD = func(b *brain, pos cube.Pos) map[cube.Pos]struct{} {
			v, _ := b.get(memDoorsToClose)
			doors, _ := v.(map[cube.Pos]struct{})
			if doors == nil {
				doors = map[cube.Pos]struct{}{}
				b.set(memDoorsToClose, doors)
			}
			doors[pos] = struct{}{}
			return doors
		}
	)
	return newOneShot([]memoryCondition{{memPath, memPresent}, {memDoorsToClose, memRegistered}, {memNearestLivingEntities, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		v, _ := b.get(memPath)
		path, _ := v.(*mobPath)
		if path == nil || path.next <= 0 || path.Done() {
			return false
		}
		next := path.nodes[path.next]
		if lastNode == next {
			cooldown = 20
		} else if cooldown--; cooldown > 0 {
			return false
		}
		lastNode = next
		from, to := path.nodes[path.next-1].Pos(), next.Pos()
		dv, _ := b.get(memDoorsToClose)
		doors, _ := dv.(map[cube.Pos]struct{})
		if woodenDoor(m.tx, from) {
			if open, _ := doorOpen(m.tx, from); !open {
				openDoor(m, from)
			}
			doors = rememberD(b, from)
		}
		if woodenDoor(m.tx, to) {
			if open, _ := doorOpen(m.tx, to); !open {
				openDoor(m, to)
				doors = rememberD(b, to)
			}
		}
		if doors != nil {
			closeDoorsPassedThrough(m, from, to, doors)
		}
		return true
	})
}

// closeDoorsPassedThrough ports
// InteractWithDoor.closeDoorsThatIHaveOpenedOrPassedThrough.
func closeDoorsPassedThrough(m *Mob, from, to cube.Pos, doors map[cube.Pos]struct{}) {
	for door := range doors {
		if door == from || door == to {
			continue
		}
		delete(doors, door)
		if door.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 9 || !woodenDoor(m.tx, door) {
			continue
		}
		if open, _ := doorOpen(m.tx, door); !open || otherMobComingThroughDoor(m, door) {
			continue
		}
		setDoorOpen(m.tx, door, false)
	}
}

// otherMobComingThroughDoor ports InteractWithDoor.areOtherMobsComingThroughDoor.
func otherMobComingThroughDoor(m *Mob, door cube.Pos) bool {
	for _, e := range nearestLiving(m) {
		if e.H().Type() != m.H().Type() || door.Vec3Centre().Sub(e.Position()).LenSqr() >= 4 {
			continue
		}
		om, ok := brainMobOf(e)
		if !ok {
			continue
		}
		v, ok := om.brain().get(memPath)
		path, _ := v.(*mobPath)
		if !ok || path == nil || path.Done() || path.next <= 0 {
			continue
		}
		if path.nodes[path.next-1].Pos() == door || path.nodes[path.next].Pos() == door {
			return true
		}
	}
	return false
}
