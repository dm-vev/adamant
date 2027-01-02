package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// pushCell returns the 4x4 sub-cell containing pos.
func pushCell(pos mgl64.Vec3) world.ChunkPos {
	return world.ChunkPos{int32(math.Floor(pos[0])) >> 2, int32(math.Floor(pos[2])) >> 2}
}

func pushCellKey(c world.ChunkPos) uint64 {
	return (uint64(uint32(c[0])) << 32) | uint64(uint32(c[1]))
}

func (s *pushScratch) lookupCell(key uint64) (int32, bool) {
	mask := s.cellMask
	idx := int(((key*0x9e3779b97f4a7c15)>>32 ^ key) & mask)
	vals, keys := s.cellVals, s.cellKeys
	for {
		v := vals[idx]
		if v == 0 {
			return 0, false
		}
		if keys[idx] == key {
			return v - 1, true
		}
		idx = (idx + 1) & int(mask)
	}
}

func (s *pushScratch) insertCell(key uint64, cid int32) {
	if (len(s.cellSpans)+1)*2 > len(s.cellVals) {
		s.growCellTable()
	}
	mask := s.cellMask
	idx := int(((key*0x9e3779b97f4a7c15)>>32 ^ key) & mask)
	for s.cellVals[idx] != 0 {
		idx = (idx + 1) & int(mask)
	}
	s.cellKeys[idx] = key
	s.cellVals[idx] = cid + 1
}

func (s *pushScratch) growCellTable() {
	oldKeys, oldVals := s.cellKeys, s.cellVals
	newLen := len(oldVals) * 2
	if newLen < 256 {
		newLen = 256
	}
	s.cellKeys = make([]uint64, newLen)
	s.cellVals = make([]int32, newLen)
	newMask := uint64(newLen - 1)
	s.cellMask = newMask
	for i, v := range oldVals {
		if v == 0 {
			continue
		}
		key := oldKeys[i]
		idx := int(((key*0x9e3779b97f4a7c15)>>32 ^ key) & newMask)
		for s.cellVals[idx] != 0 {
			idx = (idx + 1) & int(newMask)
		}
		s.cellKeys[idx] = key
		s.cellVals[idx] = v
	}
}

func (s *pushScratch) packCells() {
	n := len(s.spatial)
	if cap(s.cellBoxes) < n {
		s.cellBoxes = make([]pushCellBox, n)
	} else {
		s.cellBoxes = s.cellBoxes[:n]
	}
	spans := s.cellSpans
	off := int32(0)
	for i := range spans {
		c := spans[i].count
		spans[i].head = off
		spans[i].tail = off
		off += c
	}
	boxes := s.cellBoxes
	for i := range s.spatial {
		sp := &s.spatial[i]
		span := &spans[sp.cellIdx]
		k := span.tail
		span.tail = k + 1
		bMin, bMax := sp.box.Min(), sp.box.Max()
		boxes[k] = pushCellBox{
			minX: bMin[0], maxX: bMax[0],
			minZ: bMin[2], maxZ: bMax[2],
			minY: bMin[1], maxY: bMax[1],
			idx: int32(i),
		}
	}
	s.packed = true
}

// appendOverlaps visits cells in X/Z order, then contacts in collection order.
// Both the packed and linked layouts use the same search bounds.
func (s *pushScratch) appendOverlaps(i int, dst []int32) []int32 {
	spatial := s.spatial
	sp := &spatial[i]
	boxMin, boxMax := sp.box.Min(), sp.box.Max()
	nearMinX, nearMinY, nearMinZ := boxMin[0]-2, boxMin[1]-2, boxMin[2]-2
	nearMaxX, nearMaxY, nearMaxZ := boxMax[0]+2, boxMax[1]+2, boxMax[2]+2
	low := world.ChunkPos{int32(math.Floor(nearMinX)) >> 2, int32(math.Floor(nearMinZ)) >> 2}
	high := world.ChunkPos{int32(math.Floor(nearMaxX)) >> 2, int32(math.Floor(nearMaxZ)) >> 2}
	if len(s.cellSpans) == 1 {
		// Skip empty neighbours without widening the search for offset boxes.
		if sp.cell[0] < low[0] || sp.cell[0] > high[0] || sp.cell[1] < low[1] || sp.cell[1] > high[1] {
			return dst
		}
		low, high = sp.cell, sp.cell
	}
	i32 := int32(i)
	const eps = 1e-5
	limMaxX, limMinX := boxMax[0]-eps, boxMin[0]+eps
	limMaxZ, limMinZ := boxMax[2]-eps, boxMin[2]+eps
	limMaxY, limMinY := boxMax[1]-eps, boxMin[1]+eps
	boxes := s.cellBoxes

	for x := low[0]; x <= high[0]; x++ {
		for z := low[1]; z <= high[1]; z++ {
			var cid int32
			if x == sp.cell[0] && z == sp.cell[1] {
				cid = sp.cellIdx
			} else {
				var ok bool
				cid, ok = s.lookupCell(pushCellKey(world.ChunkPos{x, z}))
				if !ok {
					continue
				}
			}
			span := s.cellSpans[cid]
			if s.packed {
				for k := span.head; k < span.tail; k++ {
					it := &boxes[k]
					if it.minX < limMaxX && it.maxX > limMinX &&
						it.minZ < limMaxZ && it.maxZ > limMinZ &&
						it.minY < limMaxY && it.maxY > limMinY &&
						it.idx != i32 {
						opos := spatial[it.idx].pos
						if opos[0] > nearMinX && opos[0] < nearMaxX &&
							opos[2] > nearMinZ && opos[2] < nearMaxZ &&
							opos[1] > nearMinY && opos[1] < nearMaxY {
							dst = append(dst, it.idx)
						}
					}
				}
				continue
			}
			for j := span.head; j >= 0; j = spatial[j].next {
				if j == i32 {
					continue
				}
				other := &spatial[j]
				oMin, oMax := other.box.Min(), other.box.Max()
				if oMin[0] < limMaxX && oMax[0] > limMinX &&
					oMin[2] < limMaxZ && oMax[2] > limMinZ &&
					oMin[1] < limMaxY && oMax[1] > limMinY {
					opos := other.pos
					if opos[0] > nearMinX && opos[0] < nearMaxX &&
						opos[2] > nearMinZ && opos[2] < nearMaxZ &&
						opos[1] > nearMinY && opos[1] < nearMaxY {
						dst = append(dst, j)
					}
				}
			}
		}
	}
	return dst
}

func (s *pushScratch) stillPushable(m *pushMeta) bool {
	if s.mutGen == 1 {
		return true
	}
	if m.l.Dead() {
		return false
	}
	if m.gm != nil && m.gm.GameMode() == world.GameModeSpectator {
		return false
	}
	return true
}

func (s *pushScratch) filterPushable(others []int32) []int32 {
	n := 0
	for _, j := range others {
		if s.stillPushable(&s.meta[j]) {
			others[n] = j
			n++
		}
	}
	return others[:n]
}

// applyPushImpulses visits contacts in scan order. After cramming damage,
// positions and vehicle links may have changed during the pass.
func (s *pushScratch) applyPushImpulses(tx *world.Tx, i int32, others []int32) {
	a := &s.meta[i]
	s.ensureVehicleInfo(tx, a)
	aRoot := a.root
	aCanPush := a.flags&(pushFlagIsVehicle|pushFlagPlayer|pushFlagIsPassenger) == 0
	var pa mgl64.Vec3
	if s.mutGen == 1 {
		pa = s.spatial[i].pos
	} else {
		pa = a.e.Position()
	}
	var (
		aVel      mgl64.Vec3
		aVelDirty bool
	)
	for _, j := range others {
		b := &s.meta[j]
		s.ensureVehicleInfo(tx, b)
		if aRoot == b.root {
			continue
		}
		var pb mgl64.Vec3
		if s.mutGen == 1 {
			pb = s.spatial[j].pos
		} else {
			pb = b.e.Position()
		}
		xa, za := pb[0]-pa[0], pb[2]-pa[2]
		dd := math.Max(math.Abs(xa), math.Abs(za))
		if dd < 0.01 {
			continue
		}
		dd = math.Sqrt(dd)
		xa, za = xa/dd, za/dd
		pow := min(1/dd, 1)
		xa, za = xa*pow*0.05, za*pow*0.05
		if aCanPush {
			if !aVelDirty {
				aVel = a.l.Velocity()
				aVelDirty = true
			}
			aVel = aVel.Add(mgl64.Vec3{-xa, 0, -za})
		}
		if b.flags&(pushFlagIsVehicle|pushFlagPlayer|pushFlagIsPassenger) == 0 {
			b.l.SetVelocity(b.l.Velocity().Add(mgl64.Vec3{xa, 0, za}))
		}
	}
	if aVelDirty {
		a.l.SetVelocity(aVel)
	}
}

func (s *pushScratch) ensureVehicleInfo(tx *world.Tx, m *pushMeta) {
	if m.vehicleGen == s.mutGen {
		return
	}
	m.vehicleGen = s.mutGen
	m.flags &^= pushFlagIsVehicle | pushFlagIsPassenger
	if isPassenger(m.e) {
		m.flags |= pushFlagIsPassenger
		m.root = rootVehicle(tx, m.e)
	} else {
		m.root = m.e.H()
	}
	if isVehicle(m.e) {
		m.flags |= pushFlagIsVehicle
	}
}

// pushable ports Entity.isPushable: living entities that are alive, not
// spectating and not climbing, plus boats and minecarts.
func pushable(e world.Entity) bool {
	if isPushableVehicleID(e.H().Type().EncodeEntity()) {
		return true
	}
	if _, ent := e.(*Ent); ent {
		return false
	}
	l, ok := e.(Living)
	if !ok {
		return isPushableVehicleID(e.H().Type().EncodeEntity())
	}
	if l.Dead() {
		return false
	}
	if m, ok := e.(interface{ GameMode() world.GameMode }); ok && m.GameMode() == world.GameModeSpectator {
		return false
	}
	return e.H().Type().EncodeEntity() != "minecraft:armor_stand"
}

func isPushableVehicleID(id string) bool {
	switch id {
	case "minecraft:boat", "minecraft:chest_boat", "minecraft:minecart", "minecraft:chest_minecart",
		"minecraft:hopper_minecart", "minecraft:tnt_minecart", "minecraft:command_block_minecart":
		return true
	}
	return false
}

func isPassenger(e world.Entity) bool {
	r, ok := e.(Rider)
	return ok && r.Riding() != nil
}

func rootVehicle(tx *world.Tx, e world.Entity) *world.EntityHandle {
	h := e.H()
	for range 16 {
		r, ok := e.(Rider)
		if !ok || r.Riding() == nil {
			return h
		}
		next, ok := r.Riding().Entity(tx)
		if !ok {
			return r.Riding()
		}
		h, e = next.H(), next
	}
	return h
}

// isVehicle reports whether another entity is riding e.
func isVehicle(e world.Entity) bool {
	l, ok := e.(Linker)
	if !ok {
		return false
	}
	// A direct call lets the compiler keep the mounted pig's one-link
	// slice on the stack. Check the same ridden handle for every linker.
	var links []Link
	if pig, ok := l.(*Pig); ok {
		links = pig.Links()
	} else {
		links = l.Links()
	}
	for _, link := range links {
		if link.Ridden == e.H() {
			return true
		}
	}
	return false
}
