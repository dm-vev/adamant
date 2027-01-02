package entity

import "github.com/dm-vev/adamant/server/block/cube"

// anyBlockPosition checks the block positions covered by a box, including
// the blocks containing its minimum and maximum corners.
func anyBlockPosition(box cube.BBox, match func(cube.Pos) bool) bool {
	lo, hi := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				if match(cube.Pos{x, y, z}) {
					return true
				}
			}
		}
	}
	return false
}

// blockVisit tracks goals that stand on top of a block. The search delay
// counts goal evaluations, while travel and stay times count ticks.
type blockVisit struct {
	pos                            cube.Pos
	nextStartTick, travel, maxStay int
	reached                        bool
}

// search visits horizontal rings in MoveToBlockGoal order. A goal may
// consume the first match, so even the order within a ring matters.
func (v *blockVisit) search(m *Mob, radius, firstY, lastY, delay int, valid func(*Mob, cube.Pos) bool) bool {
	if v.nextStartTick > 0 {
		v.nextStartTick--
		return false
	}
	if delay == 0 {
		delay = reducedTickDelay(200 + int(m.Random().NextInt(200)))
	}
	v.nextStartTick = delay
	origin := m.BlockPos().Side(cube.FaceDown)
	for y := firstY; y <= lastY; y = nextRingOffset(y) {
		for r := range radius {
			for x := 0; x <= r; x = nextRingOffset(x) {
				// Only the two outer columns span the full width of a ring.
				z := r
				if x == r || x == -r {
					z = 0
				}
				for ; z <= r; z = nextRingOffset(z) {
					pos := origin.Add(cube.Pos{x, y, z})
					if m.WithinHome(pos) && valid(m, pos) {
						v.pos = pos
						return true
					}
				}
			}
		}
	}
	return false
}

// nextRingOffset alternates around zero in the order 0, 1, -1, 2, -2, ...
func nextRingOffset(i int) int {
	if i > 0 {
		return -i
	}
	return 1 - i
}

func (v *blockVisit) canStay(m *Mob, valid func(*Mob, cube.Pos) bool) bool {
	return v.travel >= -v.maxStay && v.travel <= 1200 && valid(m, v.pos)
}

func (v *blockVisit) move(m *Mob, speed float64) {
	p := v.pos.Side(cube.FaceUp).Vec3Middle()
	m.Navigation().MoveToPos(m, p[0], p[1], p[2], speed)
}

func (v *blockVisit) start(m *Mob, speed float64) {
	v.move(m, speed)
	v.travel = 0
	r := m.Random()
	v.maxStay = int(r.NextInt(r.NextInt(1200)+1200)) + 1200
}

func (v *blockVisit) tick(m *Mob, speed, distance float64, repath int) {
	target := v.pos.Side(cube.FaceUp).Vec3Centre()
	if target.Sub(m.Position()).LenSqr() >= distance*distance {
		v.reached = false
		v.travel++
		if v.travel%repath == 0 {
			v.move(m, speed)
		}
		return
	}
	v.reached = true
	v.travel--
}
