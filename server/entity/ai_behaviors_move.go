package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// newMoveToTargetSink ports MoveToTargetSink: a mob walks to its walk
// target, finding a path again when the target moves more than two blocks,
// and gives up for a while when it gets stuck.
func newMoveToTargetSink(minTimeout, maxTimeout int, extra func(m *Mob) bool) *behavior {
	var (
		remainingCooldown int
		path              *mobPath
		lastTargetPos     *cube.Pos
		speed             float64
	)
	reached := func(m *Mob, wt walkTarget) bool {
		return manhattan(wt.target.currentBlockPos(m.tx), m.BlockPos()) <= wt.closeEnough
	}
	tryComputePath := func(m *Mob, wt walkTarget, time int64) bool {
		b := m.brain()
		target := wt.target.currentBlockPos(m.tx)
		path = m.AI.nav.CreatePath(m, target, 0)
		speed = wt.speed
		if reached(m, wt) {
			b.erase(memCantReachWalkTargetSince)
			return false
		}
		if path != nil && path.CanReach() {
			b.erase(memCantReachWalkTargetSince)
		} else if !b.has(memCantReachWalkTargetSince) {
			b.set(memCantReachWalkTargetSince, time)
		}
		if path != nil {
			return true
		}
		step, ok := defaultRandomPosTowards(m, 10, 7, target.Vec3Middle(), math.Pi/2)
		if !ok {
			return false
		}
		path = m.AI.nav.CreatePath(m, cube.PosFromVec3(step), 0)
		return path != nil
	}
	start := func(m *Mob, _ int64) {
		m.brain().set(memPath, path)
		m.AI.nav.MoveTo(m, path, speed)
	}
	return &behavior{
		entry:       []memoryCondition{{memCantReachWalkTargetSince, memRegistered}, {memPath, memAbsent}, {memWalkTarget, memPresent}},
		minDuration: minTimeout, maxDuration: maxTimeout,
		checkExtra: func(m *Mob) bool {
			if remainingCooldown > 0 {
				remainingCooldown--
				return false
			}
			if extra != nil && !extra(m) {
				return false
			}
			b := m.brain()
			v, _ := b.get(memWalkTarget)
			wt := v.(walkTarget)
			r := reached(m, wt)
			if !r && tryComputePath(m, wt, m.tx.CurrentTick()) {
				pos := wt.target.currentBlockPos(m.tx)
				lastTargetPos = &pos
				return true
			}
			b.erase(memWalkTarget)
			if r {
				b.erase(memCantReachWalkTargetSince)
			}
			return false
		},
		canStillUse: func(m *Mob, _ int64) bool {
			if path == nil || lastTargetPos == nil {
				return false
			}
			v, ok := m.brain().get(memWalkTarget)
			if !ok {
				return false
			}
			wt := v.(walkTarget)
			if t, ok := wt.target.(*entityTracker); ok {
				if e := t.entity(m.tx); e != nil && spectator(e) {
					return false
				}
			}
			return !m.AI.nav.IsDone() && !reached(m, wt)
		},
		stop: func(m *Mob, _ int64) {
			b := m.brain()
			if v, ok := b.get(memWalkTarget); ok && !reached(m, v.(walkTarget)) && m.AI.nav.IsStuck() {
				remainingCooldown = int(m.Random().NextInt(40))
			}
			m.AI.nav.Stop()
			b.erase(memWalkTarget)
			b.erase(memPath)
			path = nil
		},
		start: start,
		tick: func(m *Mob, time int64) {
			b := m.brain()
			if newPath := m.AI.nav.Path(); newPath != path {
				path = newPath
				b.set(memPath, newPath)
			}
			if path == nil || lastTargetPos == nil {
				return
			}
			v, ok := b.get(memWalkTarget)
			if !ok {
				return
			}
			wt := v.(walkTarget)
			if pos := wt.target.currentBlockPos(m.tx); distSqrPos(pos, *lastTargetPos) > 4 && tryComputePath(m, wt, time) {
				lastTargetPos = &pos
				start(m, time)
			}
		},
	}
}

// manhattan returns the Manhattan distance between two block positions.
func manhattan(a, b cube.Pos) int {
	return absInt(a[0]-b[0]) + absInt(a[1]-b[1]) + absInt(a[2]-b[2])
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// distSqrPos returns the squared distance between two block positions.
func distSqrPos(a, b cube.Pos) float64 {
	dx, dy, dz := float64(a[0]-b[0]), float64(a[1]-b[1]), float64(a[2]-b[2])
	return dx*dx + dy*dy + dz*dz
}

// newLookAtTargetSink ports LookAtTargetSink: a mob looks at its look target
// while it can see it.
func newLookAtTargetSink(minDuration, maxDuration int) *behavior {
	return &behavior{
		entry:       []memoryCondition{{memLookTarget, memPresent}},
		minDuration: minDuration, maxDuration: maxDuration,
		canStillUse: func(m *Mob, _ int64) bool {
			v, ok := m.brain().get(memLookTarget)
			return ok && v.(positionTracker).visibleBy(m)
		},
		stop: func(m *Mob, _ int64) { m.brain().erase(memLookTarget) },
		tick: func(m *Mob, _ int64) {
			if v, ok := m.brain().get(memLookTarget); ok {
				p := v.(positionTracker).currentPosition(m.tx)
				m.AI.look.SetLookAt(m, p[0], p[1], p[2])
			}
		},
	}
}

// newSwim ports Swim: a mob in water deeper than its jump threshold, or in
// lava, jumps with a chance to stay afloat.
func newSwim(chance float64) *behavior {
	floating := func(m *Mob) bool {
		return m.AI.waterHeight > m.FluidJumpThreshold() || m.InLava()
	}
	return &behavior{
		checkExtra:  floating,
		canStillUse: func(m *Mob, _ int64) bool { return floating(m) },
		tick: func(m *Mob, _ int64) {
			if float64(m.Random().NextFloat()) < chance {
				m.AI.jump.Jump()
			}
		},
	}
}

// newAnimalPanic ports AnimalPanic: a mob hurt by what causes panics flees
// to random spots nearby for five to six seconds, or to water while it
// burns. position picks the spots, LandRandomPos if nil.
func newAnimalPanic(speed float64, causes func(world.DamageSource) bool, position func(m *Mob) (mgl64.Vec3, bool), onStart func(m *Mob)) *behavior {
	if causes == nil {
		causes = panicCause
	}
	if position == nil {
		position = func(m *Mob) (mgl64.Vec3, bool) { return landRandomPos(m, 5, 4) }
	}
	return &behavior{
		entry:       []memoryCondition{{memIsPanicking, memRegistered}, {memHurtBy, memRegistered}},
		minDuration: 100, maxDuration: 120,
		checkExtra: func(m *Mob) bool {
			b := m.brain()
			if v, ok := b.get(memHurtBy); ok && causes(v.(world.DamageSource)) {
				return true
			}
			return b.has(memIsPanicking)
		},
		canStillUse: func(*Mob, int64) bool { return true },
		start: func(m *Mob, _ int64) {
			if onStart != nil {
				onStart(m)
			}
			b := m.brain()
			b.set(memIsPanicking, true)
			b.erase(memWalkTarget)
			m.AI.nav.Stop()
		},
		stop: func(m *Mob, _ int64) { m.brain().erase(memIsPanicking) },
		tick: func(m *Mob, _ int64) {
			if !m.AI.nav.IsDone() {
				return
			}
			var to mgl64.Vec3
			ok := false
			if m.OnFireDuration() > 0 {
				var water cube.Pos
				if water, ok = panicWater(m.tx, m.BlockPos(), 5); ok {
					to = water.Vec3Middle()
				}
			}
			if !ok {
				to, ok = position(m)
			}
			if ok {
				m.brain().set(memWalkTarget, walkTarget{target: newBlockPosTracker(cube.PosFromVec3(to)), speed: speed})
			}
		},
	}
}

// lookTicker ports SetEntityLookTargetSometimes.Ticker: it lets a behaviour
// start only every interval ticks.
type lookTicker struct {
	interval  uniformInt
	untilNext int
}

func (t *lookTicker) tickDownAndCheck(m *Mob) bool {
	if t.untilNext == 0 {
		t.untilNext = t.interval.sample(m) - 1
		return false
	}
	t.untilNext--
	return t.untilNext == 0
}

// newSetEntityLookTargetSometimes ports SetEntityLookTargetSometimes: now
// and then a mob looks at the nearest entity it sees within maxDist for
// which filter returns true.
func newSetEntityLookTargetSometimes(filter func(world.Entity) bool, maxDist float64, interval uniformInt) *oneShot {
	ticker := &lookTicker{interval: interval}
	return newOneShot([]memoryCondition{{memLookTarget, memAbsent}, {memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		target := visibleLiving(m).findClosest(m, func(e world.Entity) bool {
			return (filter == nil || filter(e)) && m.DistanceToSqr(e) <= maxDist*maxDist
		})
		if target == nil || !ticker.tickDownAndCheck(m) {
			return false
		}
		b.set(memLookTarget, newEntityTracker(target, true))
		return true
	})
}

// newSetEntityLookTarget ports SetEntityLookTarget: a mob looks at the
// nearest entity it sees within maxDist for which filter returns true.
func newSetEntityLookTarget(filter func(world.Entity) bool, maxDist float64) *oneShot {
	return newOneShot([]memoryCondition{{memLookTarget, memAbsent}, {memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		target := visibleLiving(m).findClosest(m, func(e world.Entity) bool {
			return (filter == nil || filter(e)) && m.DistanceToSqr(e) <= maxDist*maxDist
		})
		if target == nil {
			return false
		}
		b.set(memLookTarget, newEntityTracker(target, true))
		return true
	})
}

// newRandomLookAroundBehavior ports the RandomLookAround behaviour: a mob
// with nothing to look at looks somewhere random now and then.
func newRandomLookAroundBehavior(interval uniformInt, maxYaw, minPitch, maxPitch float64) *behavior {
	return &behavior{
		entry: []memoryCondition{{memLookTarget, memAbsent}, {memGazeCooldownTicks, memAbsent}},
		start: func(m *Mob, _ int64) {
			r := m.Random()
			pitch := math.Max(-90, math.Min(90, float64(r.NextFloat())*(maxPitch-minPitch)+minPitch))
			yaw := wrapDegrees(m.Yaw() + 2*float64(r.NextFloat())*maxYaw - maxYaw)
			dir := cube.Rotation{yaw, pitch}.Vec3()
			eye := mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}
			b := m.brain()
			b.set(memLookTarget, newVecTracker(eye.Add(dir)))
			b.set(memGazeCooldownTicks, interval.sample(m))
		},
	}
}

// newRandomStroll ports RandomStroll.stroll: a mob without a walk target
// walks to a random spot on land within ten blocks, unless it is in water
// and may not stroll from it.
func newRandomStroll(speed float64, mayStrollFromWater bool) *oneShot {
	return newStrollFlyOrSwim(speed, func(m *Mob) (mgl64.Vec3, bool) { return landRandomPos(m, 10, 7) }, func(m *Mob) bool {
		return mayStrollFromWater || !m.InWater()
	})
}

// newRandomStrollWithin ports RandomStroll.stroll with distances.
func newRandomStrollWithin(speed float64, horizontal, vertical int) *oneShot {
	return newStrollFlyOrSwim(speed, func(m *Mob) (mgl64.Vec3, bool) { return landRandomPos(m, horizontal, vertical) }, nil)
}

// newRandomFly ports RandomStroll.fly.
func newRandomFly(speed float64) *oneShot {
	return newStrollFlyOrSwim(speed, func(m *Mob) (mgl64.Vec3, bool) {
		dir := m.data.Rot.Vec3()
		return airAndWaterRandomPos(m, 10, 7, -2, dir[0], dir[2], math.Pi/2)
	}, nil)
}

// newRandomSwim ports RandomStroll.swim: a mob in water swims to a spot in
// water as far as it reaches, tier by tier.
func newRandomSwim(speed float64) *oneShot {
	return newStrollFlyOrSwim(speed, randomStrollSwimPos, func(m *Mob) bool { return m.InWater() })
}

var swimDistanceTiers = [][2]int{{1, 1}, {3, 3}, {5, 5}, {6, 5}, {7, 7}, {10, 7}}

// randomStrollSwimPos ports RandomStroll.getTargetSwimPos.
func randomStrollSwimPos(m *Mob) (mgl64.Vec3, bool) {
	var fallback, target mgl64.Vec3
	hasFallback := false
	for _, d := range swimDistanceTiers {
		ok := true
		if !hasFallback {
			target, ok = randomSwimmablePosWithin(m, d[0], d[1])
		} else {
			dir := fallback.Sub(m.data.Pos)
			if dir.LenSqr() > 0 {
				dir = dir.Normalize()
			}
			target = m.data.Pos.Add(mgl64.Vec3{dir[0] * float64(d[0]), dir[1] * float64(d[1]), dir[2] * float64(d[0])})
		}
		if _, liquid := m.tx.Liquid(cube.PosFromVec3(target)); !ok || !liquid || !m.WithinHome(cube.PosFromVec3(target)) {
			return fallback, hasFallback
		}
		fallback, hasFallback = target, true
	}
	return target, true
}

func newStrollFlyOrSwim(speed float64, pos func(m *Mob) (mgl64.Vec3, bool), canRun func(m *Mob) bool) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}}, func(m *Mob, b *brain, _ int64) bool {
		if canRun != nil && !canRun(m) {
			return false
		}
		if p, ok := pos(m); ok {
			b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(cube.PosFromVec3(p)), speed: speed})
		} else {
			b.erase(memWalkTarget)
		}
		return true
	})
}

// newSetWalkTargetFromLookTarget ports SetWalkTargetFromLookTarget: a mob
// walks to what it looks at.
func newSetWalkTargetFromLookTarget(can func(m *Mob) bool, speed func(m *Mob) float64, closeEnough int) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}, {memLookTarget, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		if can != nil && !can(m) {
			return false
		}
		v, _ := b.get(memLookTarget)
		b.set(memWalkTarget, walkTarget{target: v.(positionTracker), speed: speed(m), closeEnough: closeEnough})
		return true
	})
}

// constSpeed returns a speed function that always returns v.
func constSpeed(v float64) func(*Mob) float64 { return func(*Mob) float64 { return v } }

// newStayCloseToTarget ports StayCloseToTarget: a mob further than tooFar
// from its target walks back to within closeEnough of it.
func newStayCloseToTarget(target func(m *Mob) (positionTracker, bool), shouldRun func(m *Mob) bool, closeEnough, tooFar int, speed float64) *oneShot {
	return newOneShot([]memoryCondition{{memLookTarget, memRegistered}, {memWalkTarget, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		t, ok := target(m)
		if !ok || !shouldRun(m) {
			return false
		}
		if t.currentPosition(m.tx).Sub(m.data.Pos).LenSqr() < float64(tooFar*tooFar) {
			return false
		}
		b.set(memLookTarget, t)
		b.set(memWalkTarget, walkTarget{target: t, speed: speed, closeEnough: closeEnough})
		return true
	})
}

// newSetWalkTargetAwayFrom ports SetWalkTargetAwayFrom: a mob within dist of
// what a memory holds walks to a random spot away from it, breaking off what
// it walks to only if interrupt. toPos returns where the memory value is.
func newSetWalkTargetAwayFrom(mem memoryType, speed float64, dist int, interrupt bool, toPos func(m *Mob, v any) mgl64.Vec3) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memRegistered}, {mem, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		wv, walking := b.get(memWalkTarget)
		if walking && !interrupt {
			return false
		}
		v, _ := b.get(mem)
		avoid := toPos(m, v)
		if m.data.Pos.Sub(avoid).LenSqr() >= float64(dist*dist) {
			return false
		}
		if walking {
			if w := wv.(walkTarget); w.speed == speed {
				current := w.target.currentPosition(m.tx).Sub(m.data.Pos)
				if current.Dot(avoid.Sub(m.data.Pos)) < 0 {
					return false
				}
			}
		}
		for range 10 {
			if to, ok := landRandomPosAway(m, 16, 7, avoid); ok {
				b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(cube.PosFromVec3(to)), speed: speed})
				break
			}
		}
		return true
	})
}

// newGoToTargetLocation ports GoToTargetLocation: a mob walks to a spot
// around the position a memory holds until within closeEnough of it.
func newGoToTargetLocation(mem memoryType, closeEnough int, speed float64) *oneShot {
	return newOneShot([]memoryCondition{{mem, memPresent}, {memAttackTarget, memAbsent}, {memWalkTarget, memAbsent}, {memLookTarget, memRegistered}}, func(m *Mob, b *brain, _ int64) bool {
		v, _ := b.get(mem)
		pos := v.(cube.Pos)
		if distSqrPos(pos, m.BlockPos()) >= float64(closeEnough*closeEnough) {
			r := m.Random()
			near := pos.Add(cube.Pos{int(r.NextInt(3)) - 1, 0, int(r.NextInt(3)) - 1})
			setWalkAndLookTarget(m, newBlockPosTracker(near), speed, closeEnough)
		}
		return true
	})
}

// newRandomStrollWithinRange ports RandomStroll.stroll with distances: a mob
// strolls to a random spot on land within the distances passed.
func newRandomStrollWithinRange(speed float64, horizontal, vertical int) *oneShot {
	return newStrollFlyOrSwim(speed, func(m *Mob) (mgl64.Vec3, bool) { return landRandomPos(m, horizontal, vertical) }, nil)
}

// newStrollToPoi ports StrollToPoi: a mob within maxDist of the place a
// memory holds walks back to it every four seconds.
func newStrollToPoi(mem memoryType, speed float64, closeEnough, maxDist int) *oneShot {
	var nextOK int64
	return newOneShot([]memoryCondition{{memWalkTarget, memRegistered}, {mem, memPresent}}, func(m *Mob, b *brain, time int64) bool {
		v, _ := b.get(mem)
		p := v.(globalPos)
		if p.dim != m.tx.World().Dimension() || p.pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= float64(maxDist*maxDist) {
			return false
		}
		if time <= nextOK {
			return true
		}
		b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(p.pos), speed: speed, closeEnough: closeEnough})
		nextOK = time + 80
		return true
	})
}

// newStrollAroundPoi ports StrollAroundPoi: a mob within maxDist of the place
// a memory holds strolls about every nine seconds.
func newStrollAroundPoi(mem memoryType, speed float64, maxDist int) *oneShot {
	var nextOK int64
	return newOneShot([]memoryCondition{{memWalkTarget, memRegistered}, {mem, memPresent}}, func(m *Mob, b *brain, time int64) bool {
		v, _ := b.get(mem)
		p := v.(globalPos)
		if p.dim != m.tx.World().Dimension() || p.pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= float64(maxDist*maxDist) {
			return false
		}
		if time <= nextOK {
			return true
		}
		if to, ok := landRandomPos(m, 8, 6); ok {
			b.set(memWalkTarget, walkTarget{target: newBlockPosTracker(cube.PosFromVec3(to)), speed: speed, closeEnough: 1})
		} else {
			b.erase(memWalkTarget)
		}
		nextOK = time + 180
		return true
	})
}

// globalPos ports GlobalPos: a position in a dimension.
type globalPos struct {
	dim world.Dimension
	pos cube.Pos
}

// newBackUpIfTooClose ports BackUpIfTooClose: a mob with a target too close
// that it sees strafes back from it.
func newBackUpIfTooClose(tooClose int, speed float64) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}, {memLookTarget, memRegistered}, {memAttackTarget, memPresent}, {memNearestVisibleLivingEntities, memPresent}}, func(m *Mob, b *brain, _ int64) bool {
		target := b.entity(m, memAttackTarget)
		if target == nil || m.DistanceToSqr(target) >= float64(tooClose*tooClose) || !visibleLiving(m).contains(m, target) {
			return false
		}
		b.set(memLookTarget, newEntityTracker(target, true))
		m.AI.move.Strafe(-speed, 0)
		m.SetYaw(rotateIfNecessary(m.Yaw(), m.AI.headYaw, 0))
		return true
	})
}
