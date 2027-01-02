package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// villagerHostileDistances ports VillagerHostilesSensor: the mobs villagers
// are scared of and how close they have to be.
var villagerHostileDistances = map[string]float64{
	"minecraft:drowned": 8, "minecraft:evoker": 12, "minecraft:husk": 8, "minecraft:illusioner": 12,
	"minecraft:pillager": 15, "minecraft:ravager": 12, "minecraft:vex": 8, "minecraft:vindicator": 10,
	"minecraft:zoglin": 10, "minecraft:zombie": 8, "minecraft:zombie_villager": 8,
}

// Panicking reports whether the villager panics.
func (v *Villager) Panicking() bool { return v.behaviour().br.isActive(activityPanic) }

// villagerHostilesSensor ports VillagerHostilesSensor.
type villagerHostilesSensor struct{}

func (villagerHostilesSensor) scanRate() int          { return 0 }
func (villagerHostilesSensor) requires() []memoryType { return []memoryType{memNearestHostile} }
func (villagerHostilesSensor) doTick(m *Mob, b *brain) {
	v := visibleLiving(m)
	if v == nil {
		b.erase(memNearestHostile)
		return
	}
	b.setEntity(memNearestHostile, v.findClosest(m, func(e world.Entity) bool {
		d, ok := villagerHostileDistances[e.H().Type().EncodeEntity()]
		return ok && m.DistanceToSqr(e) <= d*d
	}))
}

// villagerPanicPackage ports VillagerGoalPackages.getPanicPackage.
func villagerPanicPackage(b *villagerBehaviour, speed float64) []prioritizedBehavior {
	runaway := float64(float32(speed) * 1.5)
	away := func(m *Mob, v any) mgl64.Vec3 {
		if e, ok := v.(*world.EntityHandle).Entity(m.tx); ok {
			return e.Position()
		}
		return m.data.Pos
	}
	return []prioritizedBehavior{
		{0, newVillagerCalmDown(b)},
		{1, newSetWalkTargetAwayFrom(memNearestHostile, runaway, 6, false, away)},
		{1, newSetWalkTargetAwayFrom(memHurtByEntity, runaway, 6, false, away)},
		{3, newVillageBoundRandomStroll(runaway, 2, 2)},
		villagerMinimalLook(),
	}
}

// villagerPreRaidPackage ports VillagerGoalPackages.getPreRaidPackage.
func villagerPreRaidPackage(speed float64) []prioritizedBehavior {
	fast := float64(float32(speed) * 1.5)
	return []prioritizedBehavior{
		{0, newRingBell()},
		{0, newRunOne(nil,
			weightedBehavior{newSetWalkTargetFromBlockMemoryAny(memMeetingPoint, fast, 2, 150, 200), 6},
			weightedBehavior{newVillageBoundRandomStroll(fast, 10, 7), 2},
		)},
		villagerMinimalLook(),
		{99, newResetRaidStatus()},
	}
}

// villagerRaidPackage ports VillagerGoalPackages.getRaidPackage.
func villagerRaidPackage(b *villagerBehaviour, speed float64) []prioritizedBehavior {
	return []prioritizedBehavior{
		{0, newTriggerIf(func(m *Mob) bool {
			r := m.tx.Raids().At(m.BlockPos())
			return r != nil && r.Victory()
		}, newOneShotGate(
			weightedBehavior{newMoveToSkySeeingSpot(speed), 5},
			weightedBehavior{newVillageBoundRandomStroll(float64(float32(speed)*1.1), 10, 7), 2},
		))},
		{0, newCelebrateVillagersSurvivedRaid(b, 600, 600)},
		{2, newTriggerIf(func(m *Mob) bool {
			r := m.tx.Raids().At(m.BlockPos())
			return r != nil && r.Active() && !r.Victory() && !r.Loss()
		}, newLocateHidingPlace(24, float64(float32(speed)*1.4), 1))},
		villagerMinimalLook(),
		{99, newResetRaidStatus()},
	}
}

// villagerHidePackage ports VillagerGoalPackages.getHidePackage.
func villagerHidePackage(speed float64) []prioritizedBehavior {
	return []prioritizedBehavior{
		{0, newSetHiddenState(15, 3)},
		{1, newLocateHidingPlace(32, float64(float32(speed)*1.25), 2)},
		villagerMinimalLook(),
	}
}

// newOneShotGate ports TriggerGate.triggerOneShuffled: triggers tried in a
// weighted random order until one triggers.
func newOneShotGate(children ...weightedBehavior) *oneShot {
	gate := newRunOne(nil, children...)
	return newOneShot(nil, func(m *Mob, _ *brain, time int64) bool {
		gate.tryStart(m, time)
		gate.doStop(m, time)
		return true
	})
}

// newVillagerPanicTrigger ports VillagerPanicTrigger: a hurt villager or one
// near a hostile mob panics, and every five seconds panicking villagers may
// summon an iron golem.
func newVillagerPanicTrigger(b *villagerBehaviour) *behavior {
	scared := func(m *Mob) bool { return m.brain().has(memHurtBy) || m.brain().has(memNearestHostile) }
	return &behavior{
		canStillUse: func(m *Mob, _ int64) bool { return scared(m) },
		start: func(m *Mob, _ int64) {
			if !scared(m) {
				return
			}
			br := m.brain()
			if !br.isActive(activityPanic) {
				for _, mem := range []memoryType{memPath, memWalkTarget, memLookTarget, memBreedTarget, memInteractionTarget} {
					br.erase(mem)
				}
			}
			br.setActiveIfPossible(activityPanic)
		},
		tick: func(m *Mob, time int64) {
			if time%100 == 0 {
				(&Villager{Ent: m.Ent}).spawnGolemIfNeeded(m.tx, time, 3)
			}
		},
	}
}

// newVillagerCalmDown ports VillagerCalmDown: a villager neither hurt nor
// near danger calms down and returns to its schedule.
func newVillagerCalmDown(b *villagerBehaviour) *oneShot {
	return newOneShot([]memoryCondition{{memHurtBy, memRegistered}, {memHurtByEntity, memRegistered}, {memNearestHostile, memRegistered}}, func(m *Mob, br *brain, _ int64) bool {
		attacker := br.entity(m, memHurtByEntity)
		scared := br.has(memHurtBy) || br.has(memNearestHostile) || attacker != nil && attacker.Position().Sub(m.data.Pos).LenSqr() <= 36
		if !scared {
			br.erase(memHurtBy)
			br.erase(memHurtByEntity)
			b.updateActivityFromSchedule(m)
		}
		return true
	})
}

// newReactToBell ports ReactToBell: a villager that heard a bell without a
// raid near hides.
func newReactToBell(b *villagerBehaviour) *oneShot {
	return newOneShot([]memoryCondition{{memHeardBellTime, memPresent}}, func(m *Mob, br *brain, _ int64) bool {
		if m.tx.Raids().At(m.BlockPos()) == nil {
			br.setActiveIfPossible(activityHide)
		}
		return true
	})
}

// newSetRaidStatus ports SetRaidStatus: a villager in a raid prepares for it
// and then joins it.
func newSetRaidStatus(b *villagerBehaviour) *oneShot {
	return newOneShot(nil, func(m *Mob, br *brain, _ int64) bool {
		if m.Random().NextInt(20) != 0 {
			return false
		}
		if r := m.tx.Raids().At(m.BlockPos()); r != nil {
			act := activityPreRaid
			if r.FirstWaveSpawned() && !r.BetweenWaves() {
				act = activityRaid
			}
			br.defaultAct = act
			br.setActiveIfPossible(act)
		}
		return true
	})
}

// newResetRaidStatus ports ResetRaidStatus.
func newResetRaidStatus() *oneShot {
	return newOneShot(nil, func(m *Mob, br *brain, _ int64) bool {
		if m.Random().NextInt(20) != 0 {
			return false
		}
		if r := m.tx.Raids().At(m.BlockPos()); r == nil || r.Stopped() || r.Loss() {
			br.defaultAct = activityIdle
			villagerOf(m).updateActivityFromSchedule(m)
		}
		return true
	})
}

// newRingBell ports RingBell: a villager by the bell during a raid rings it
// now and then.
func newRingBell() *oneShot {
	return newOneShot([]memoryCondition{{memMeetingPoint, memPresent}}, func(m *Mob, br *brain, _ int64) bool {
		if m.tx.RegionRandom().NextFloat() <= .95 {
			return false
		}
		pos, _ := villagerPoi(m, memMeetingPoint)
		if distSqrPos(pos, m.BlockPos()) < 9 {
			if bell, ok := m.tx.Block(pos).(block.Bell); ok {
				bell.Ring(pos, m.tx, m.data.Rot.Direction().Face())
			}
		}
		return true
	})
}

// newMoveToSkySeeingSpot ports MoveToSkySeeingSpot.
func newMoveToSkySeeingSpot(speed float64) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}}, func(m *Mob, br *brain, _ int64) bool {
		if canSeeSky(m.tx, m.BlockPos()) {
			return false
		}
		r := m.Random()
		for range 10 {
			p := m.BlockPos().Add(cube.Pos{int(r.NextInt(20)) - 10, int(r.NextInt(6)) - 3, int(r.NextInt(20)) - 10})
			if villagerNoBlocksAbove(m, p) {
				br.set(memWalkTarget, walkTarget{target: newVecTracker(mgl64.Vec3{float64(p[0]) + .5, float64(p[1]), float64(p[2]) + .5}), speed: speed})
				break
			}
		}
		return true
	})
}

// villagerNoBlocksAbove ports MoveToSkySeeingSpot.hasNoBlocksAbove.
func villagerNoBlocksAbove(m *Mob, pos cube.Pos) bool {
	if !m.tx.ChunkLoaded(world.ChunkPos{int32(pos[0]) >> 4, int32(pos[2]) >> 4}) {
		return false
	}
	return canSeeSky(m.tx, pos) && float64(m.tx.MotionBlockingHeight(pos[0], pos[2], false)) <= m.data.Pos[1]
}

// newCelebrateVillagersSurvivedRaid ports CelebrateVillagersSurvivedRaid:
// villagers under the open sky celebrate a won raid with fireworks.
func newCelebrateVillagersSurvivedRaid(b *villagerBehaviour, minDuration, maxDuration int) *behavior {
	var raid *world.Raid
	return &behavior{
		minDuration: minDuration, maxDuration: maxDuration,
		checkExtra: func(m *Mob) bool {
			raid = m.tx.Raids().At(m.BlockPos())
			return raid != nil && raid.Victory() && villagerNoBlocksAbove(m, m.BlockPos())
		},
		canStillUse: func(*Mob, int64) bool { return raid != nil && !raid.Stopped() },
		stop: func(m *Mob, _ int64) {
			raid = nil
			b.updateActivityFromSchedule(m)
		},
		tick: func(m *Mob, _ int64) {
			r := m.Random()
			if r.NextInt(100) == 0 {
				m.tx.PlaySound(m.data.Pos, sound.Event{Name: "celebrate", Entity: "minecraft:villager"})
			}
			if r.NextInt(200) == 0 && villagerNoBlocksAbove(m, m.BlockPos()) {
				colours := item.Colours()
				colour := colours[r.NextInt(int32(len(colours)))]
				flight := int(r.NextInt(3))
				firework := item.Firework{Duration: villagerFireworkDuration(flight), Explosions: []item.FireworkExplosion{{Shape: item.FireworkShapeSmallSphere(), Colour: colour}}}
				m.tx.AddEntity(NewFirework(world.EntitySpawnOpts{Position: mgl64.Vec3{m.data.Pos[0], m.EyeY(), m.data.Pos[2]}}, firework))
			}
		},
	}
}

// villagerFireworkDuration is the flight of a firework of a flight duration
// from 0 to 2, as FireworkRocketEntity reads it.
func villagerFireworkDuration(flight int) time.Duration {
	return time.Duration(flight+1) * time.Second / 2
}

// newLocateHidingPlace ports LocateHidingPlace: a villager hides in a nearby
// bed's house, or its own.
func newLocateHidingPlace(radius int, speed float64, closeEnough int) *oneShot {
	return newOneShot([]memoryCondition{{memWalkTarget, memAbsent}, {memHome, memRegistered}, {memHidingPlace, memRegistered}, {memPath, memRegistered},
		{memLookTarget, memRegistered}, {memBreedTarget, memRegistered}, {memInteractionTarget, memRegistered}}, func(m *Mob, br *brain, _ int64) bool {
		var pos cube.Pos
		found := false
		if near, _, ok := m.tx.POIs().Nearest(m.BlockPos(), world.Home, closeEnough+1, nil); ok && near.Vec3Centre().Sub(m.data.Pos).LenSqr() < float64(closeEnough*closeEnough) {
			pos, found = near, true
		} else {
			var homes []cube.Pos
			for p, poi := range m.tx.POIs().InRange(m.BlockPos(), radius) {
				if poi.Kind == world.Home {
					homes = append(homes, p)
				}
			}
			if len(homes) > 0 {
				pos, found = homes[m.Random().NextInt(int32(len(homes)))], true
			} else if home, ok := villagerPoi(m, memHome); ok {
				pos, found = home, true
			}
		}
		if !found {
			return true
		}
		for _, mem := range []memoryType{memPath, memLookTarget, memBreedTarget, memInteractionTarget} {
			br.erase(mem)
		}
		br.set(memHidingPlace, globalPos{dim: m.tx.World().Dimension(), pos: pos})
		if pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= float64(closeEnough*closeEnough) {
			br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(pos), speed: speed, closeEnough: closeEnough})
		}
		return true
	})
}

// newSetHiddenState ports SetHiddenState: a villager stays hidden for some
// seconds after it heard the bell, then returns to its schedule.
func newSetHiddenState(seconds, closeEnough int) *oneShot {
	stay := seconds * 20
	hidden := 0
	return newOneShot([]memoryCondition{{memHidingPlace, memPresent}, {memHeardBellTime, memPresent}}, func(m *Mob, br *brain, time int64) bool {
		v, _ := br.get(memHeardBellTime)
		timedOut := v.(int64)+300 <= time
		if hidden <= stay && !timedOut {
			if p, _ := br.get(memHidingPlace); distSqrPos(p.(globalPos).pos, m.BlockPos()) < float64(closeEnough*closeEnough) {
				hidden++
			}
			return true
		}
		br.erase(memHeardBellTime)
		br.erase(memHidingPlace)
		villagerOf(m).updateActivityFromSchedule(m)
		hidden = 0
		return true
	})
}

// MarkSlept records the LAST_SLEPT memory, which golem summoning needs.
func (v *Villager) MarkSlept(tick int64) { v.behaviour().br.set(memLastSlept, tick) }

// MarkGolemDetected records the GOLEM_DETECTED_RECENTLY memory, as
// GolemSensor.golemDetected.
func (v *Villager) MarkGolemDetected(int64) {
	v.behaviour().br.setWithExpiry(memGolemDetectedRecently, true, 599)
}

// WantsToSpawnGolem ports Villager.wantsToSpawnGolem: a villager that slept
// within a day and saw no golem recently.
func (v *Villager) WantsToSpawnGolem(tick int64) bool {
	br := v.behaviour().br
	slept, ok := br.get(memLastSlept)
	return ok && tick-slept.(int64) < 24000 && !br.has(memGolemDetectedRecently)
}

// villagerGolemSensor ports GolemSensor: a villager that sees an iron golem
// wants no other for thirty seconds.
type villagerGolemSensor struct{}

func (villagerGolemSensor) scanRate() int { return 200 }
func (villagerGolemSensor) requires() []memoryType {
	return []memoryType{memNearestLivingEntities, memGolemDetectedRecently}
}
func (villagerGolemSensor) doTick(m *Mob, b *brain) {
	golem, _ := DefaultRegistry.Lookup("minecraft:iron_golem")
	for _, e := range nearestLiving(m) {
		if e.H().Type() == golem {
			b.setWithExpiry(memGolemDetectedRecently, true, 599)
			return
		}
	}
}

// summonIronGolem ports SpawnUtil.trySpawnMob with the LEGACY_IRON_GOLEM
// strategy: ten attempts within eight blocks horizontally, searching six
// blocks up and down for ground to stand on.
func summonIronGolem(tx *world.Tx, pos cube.Pos) bool {
	random := tx.RegionRandom()
	for range 10 {
		search := pos.Add(cube.Pos{int(random.NextInt(17)) - 8, 6, int(random.NextInt(17)) - 8})
		if !tx.World().WithinBorder(search) {
			continue
		}
		above := tx.Block(search)
		found := false
		for range 13 {
			search = search.Side(cube.FaceDown)
			current := tx.Block(search)
			if legacyIronGolemFloor(tx, search, current, above) {
				search, found = search.Side(cube.FaceUp), true
				break
			}
			above = current
		}
		if !found || !ironGolemFits(tx, search) {
			continue
		}
		tx.AddEntity(NewIronGolem(world.EntitySpawnOpts{Position: search.Vec3Middle(), SpawnReason: "mob_summoned"}))
		return true
	}
	return false
}

// legacyIronGolemFloor ports SpawnUtil.Strategy.LEGACY_IRON_GOLEM: a solid
// block, or powder snow, below air or liquid that is none of the blocks
// golems were never summoned on.
func legacyIronGolemFloor(tx *world.Tx, pos cube.Pos, b, above world.Block) bool {
	switch b.(type) {
	case block.Cobweb, block.Cactus, block.GlassPane, block.StainedGlassPane, block.StainedGlass, block.Leaves, block.Conduit,
		block.Ice, block.TNT, block.Glowstone, block.Beacon, block.SeaLantern, block.FrostedIce, block.TintedGlass, block.Glass:
		return false
	}
	_, air := above.(block.Air)
	_, liquid := tx.Liquid(pos.Side(cube.FaceUp))
	if !air && !liquid {
		return false
	}
	_, snow := b.(block.PowderSnow)
	return snow || len(b.Model().BBox(pos, tx)) != 0
}

// ironGolemFits ports IronGolem.checkSpawnObstruction: ground to stand on, a
// body's height of free space without liquid above the feet, and no other
// entity in the way.
func ironGolemFits(tx *world.Tx, pos cube.Pos) bool {
	below := pos.Side(cube.FaceDown)
	if !tx.Block(below).Model().FaceSolid(below, cube.FaceUp, tx) {
		return false
	}
	for y := range 3 {
		p := pos.Add(cube.Pos{0, y, 0})
		if !isPassable(tx, p) {
			return false
		}
		if _, liquid := tx.Liquid(p); liquid && y > 0 {
			return false
		}
	}
	golem, ok := DefaultRegistry.Lookup("minecraft:iron_golem")
	if !ok {
		return false
	}
	box := golem.BBox(nil).Translate(pos.Vec3Middle())
	for e := range tx.EntitiesWithin(box.Grow(2)) {
		if e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
			return false
		}
	}
	return true
}
