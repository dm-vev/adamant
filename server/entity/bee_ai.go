package entity

import (
	"math"
	"slices"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports the goals of Java's Bee.

// registerGoals ports Bee.registerGoals and the navigation, move control and
// look control of its constructor.
func (b *beeBehaviour) registerGoals(m *Mob) {
	ai := m.AI
	ai.nav.SetFlying()
	ai.nav.SetCanOpenDoors(false)
	ai.nav.SetCanFloat(false)
	ai.nav.SetRequiredPathLength(m, 48)
	// The navigation of Bee lands on any block but air, and stands still
	// while the bee pollinates.
	ai.nav.StableDestination = func(tx *world.Tx, pos cube.Pos) bool { return !isAir(pathBlockAt(tx, pos.Side(cube.FaceDown))) }
	ai.nav.Paused = func() bool { return b.pollinate.pollinating }
	ai.moveOverride = flyingMoveControl{maxTurn: 20, hoversInPlace: true}
	ai.lookOverride = beeLookControl{b}
	ai.SetPathfindingMalus(PathFire, -1)
	ai.SetPathfindingMalus(PathWater, -1)
	ai.SetPathfindingMalus(PathWaterBorder, 16)
	ai.SetPathfindingMalus(PathCocoa, -1)
	ai.SetPathfindingMalus(PathFence, -1)
	r := m.Random()
	b.flowerCooldown = 20 + int(r.NextInt(41))
	b.pollinate = &beePollinateGoal{goalFlags: goalFlags{GoalMove}, bee: b, unreachable: map[cube.Pos]int64{}}
	b.goToHive = &beeGoToHiveGoal{goalFlags: goalFlags{GoalMove}, bee: b}

	ai.Goals.Add(0, beeAttackGoal{newMeleeAttackGoal(1.4, true), b})
	ai.Goals.Add(1, &beeEnterHiveGoal{bee: b})
	ai.Goals.Add(2, newBreedGoal(1))
	ai.Goals.Add(3, newTemptGoal(1.25, func(s item.Stack) bool { return blockItemInTag(s, "bee_attractive") }, false))
	ai.Goals.Add(3, &beeValidateGoal{bee: b, cooldown: 20 + int(r.NextInt(21)), lastTick: -1, validate: b.validateHive})
	ai.Goals.Add(3, &beeValidateGoal{bee: b, cooldown: 20 + int(r.NextInt(21)), lastTick: -1, validate: b.validateFlower})
	ai.Goals.Add(4, b.pollinate)
	ai.Goals.Add(5, newFollowParentGoal(1.25))
	ai.Goals.Add(5, &beeLocateHiveGoal{bee: b})
	ai.Goals.Add(5, b.goToHive)
	ai.Goals.Add(6, &beeGoToKnownFlowerGoal{goalFlags: goalFlags{GoalMove}, bee: b})
	ai.Goals.Add(7, &beeGrowCropGoal{bee: b})
	ai.Goals.Add(8, &beeWanderGoal{goalFlags{GoalMove}, b})
	ai.Goals.Add(9, newFloatGoal(m))

	hurt := newHurtByTargetGoal()
	hurt.AlertOthers = true
	// BeeHurtByOtherGoal.alertOther: a hurt bee alerts the bees around that
	// it sees the attacker from.
	hurt.AlertOther = func(m, other *Mob, attacker world.Entity) {
		if _, ok := other.Self.(*Bee); ok && m.HasLineOfSight(attacker) {
			other.SetTarget(attacker)
		}
	}
	ai.Targets.Add(1, beeHurtByOtherGoal{hurt, b})
	angry := &nearestAttackableTargetGoal{targetGoal: newTargetGoal(true, false), RandomInterval: reducedTickDelay(10), IsType: isPlayerEntity}
	angry.Selector = func(m *Mob, target world.Entity) bool { return b.angryAt(m, target) }
	ai.Targets.Add(2, beeBecomeAngryTargetGoal{angry, b})
	ai.Targets.Add(3, &resetUniversalAngerTargetGoal{lastHurtByPlayer: -1, alertSameType: true})
}

// walkTargetValue ports Bee.getWalkTargetValue: bees fly to air.
func (b *beeBehaviour) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	if isAir(pathBlockAt(m.tx, pos)) {
		return 10
	}
	return 0
}

// omnidirectionalAirMover ports Bee.omnidirectionalAirMover.
func (b *beeBehaviour) omnidirectionalAirMover() bool { return true }

// jumpFromGround keeps the jump of LivingEntity.
func (b *beeBehaviour) jumpFromGround(*Mob) bool { return false }

// jumpInLiquid ports Bee.jumpInLiquid: a bee in water rises slowly.
func (b *beeBehaviour) jumpInLiquid(m *Mob, _ bool) bool {
	m.data.Vel[1] += .01
	return true
}

// customServerAiStep ports Bee.customServerAiStep: a bee drowns after a
// second in water, a bee that stung dies within a minute, a bee without
// nectar grows tired of looking for it and its anger runs out.
func (b *beeBehaviour) customServerAiStep(m *Mob) {
	bee := m.Self.(*Bee)
	hasStung := b.hasStung
	if m.InWater() {
		b.underWaterTicks++
	} else {
		b.underWaterTicks = 0
	}
	if b.underWaterTicks > 20 {
		bee.Hurt(1, DrowningDamageSource{})
	}
	if hasStung {
		b.timeSinceSting++
		if b.timeSinceSting%5 == 0 && m.Random().NextInt(int32(max(1, min(1200-b.timeSinceSting, 1200)))) == 0 {
			bee.Hurt(bee.Health(), GenericDamageSource{})
		}
	}
	if !b.hasNectar {
		b.ticksWithoutNectar++
	}
	b.updatePersistentAnger(m, false)
}

// afterAiStep ports what Bee.aiStep does after the AI: the cooldowns run
// out, an angry bee close to its target rolls, and the bee forgets a hive
// that is gone.
func (b *beeBehaviour) afterAiStep(m *Mob) {
	if b.stayOut > 0 {
		b.stayOut--
	}
	if b.hiveCooldown > 0 {
		b.hiveCooldown--
	}
	if b.flowerCooldown > 0 {
		b.flowerCooldown--
	}
	target := m.Target()
	b.rolling = b.angry() && !b.hasStung && target != nil && m.DistanceToSqr(target) < 4
	if m.AI.tickCount%20 == 0 && !b.hiveValid(m) {
		b.hive = nil
	}
}

// doHurtTarget ports Bee.doHurtTarget: a bee stings for 2 damage and poisons
// its target on Normal and Hard, losing its stinger and its anger.
func (b *beeBehaviour) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	if _, hurt := l.Hurt(2, AttackDamageSource{Attacker: m.Self}); !hurt {
		return false
	}
	l.KnockBack(m.data.Pos, .4, .4)
	poison := time.Duration(0)
	switch m.tx.World().Difficulty() {
	case world.DifficultyNormal:
		poison = 10 * time.Second
	case world.DifficultyHard:
		poison = 18 * time.Second
	}
	if poison > 0 {
		l.AddEffect(effect.New(effect.Poison, 1, poison))
	}
	b.hasStung = true
	b.stopBeingAngry(m)
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.bee.sting", Volume: 1, Pitch: 1})
	return true
}

// beeCloserThan ports Bee.closerThan: the block of the bee is within
// distance of pos.
func beeCloserThan(m *Mob, pos cube.Pos, distance float64) bool {
	d := m.BlockPos().Sub(pos)
	return float64(d[0]*d[0]+d[1]*d[1]+d[2]*d[2]) < distance*distance
}

// tooFarAway ports Bee.isTooFarAway.
func tooFarAway(m *Mob, pos cube.Pos) bool { return !beeCloserThan(m, pos, 48) }

// beeHome is a beehive or bee nest bees enter.
type beeHome interface {
	world.Block
	AddBeeOccupant(data map[string]any) (world.Block, bool)
	IsFull() bool
}

// beehive ports Bee.getBeehiveBlockEntity: the hive of the bee if it is
// not too far away.
func (b *beeBehaviour) beehive(m *Mob) (beeHome, bool) {
	if b.hive == nil || tooFarAway(m, *b.hive) {
		return nil, false
	}
	bl, loaded := m.tx.BlockLoaded(*b.hive)
	if !loaded {
		return nil, false
	}
	home, ok := bl.(beeHome)
	return home, ok
}

// hiveValid ports Bee.isHiveValid.
func (b *beeBehaviour) hiveValid(m *Mob) bool {
	_, ok := b.beehive(m)
	return ok
}

// dropHive ports Bee.dropHive.
func (b *beeBehaviour) dropHive() { b.hive, b.hiveCooldown = nil, 200 }

// wantsToEnterHive ports Bee.wantsToEnterHive: a bee that is not busy goes
// home with nectar, when it is tired of looking for it or when bees stay in
// their hives, unless fire burns by its hive.
func (b *beeBehaviour) wantsToEnterHive(m *Mob) bool {
	if b.stayOut > 0 || b.pollinate.pollinating || b.hasStung || m.Target() != nil {
		return false
	}
	wants := b.hasNectar || b.ticksWithoutNectar > 3600 || block.BeesStayInHive(m.tx)
	return wants && !b.hiveNearFire(m)
}

// hiveNearFire ports Bee.isHiveNearFire: fire burns within a block of the
// hive.
func (b *beeBehaviour) hiveNearFire(m *Mob) bool {
	if !b.hiveValid(m) {
		return false
	}
	for x := -1; x <= 1; x++ {
		for y := -1; y <= 1; y++ {
			for z := -1; z <= 1; z++ {
				if bl, loaded := m.tx.BlockLoaded(b.hive.Add(cube.Pos{x, y, z})); loaded {
					if f, ok := bl.(block.Fire); ok && f.Type == block.NormalFire() {
						return true
					}
				}
			}
		}
	}
	return false
}

// enterHive ports BeehiveBlockEntity.addOccupant: the bee leaves the world
// for the hive, which keeps what it saved but its hive and counters.
func (b *beeBehaviour) enterHive(m *Mob, home beeHome) {
	pos := *b.hive
	data := entityBeeType.EncodeNBT(m.data)
	if j := readNativeMobExtraState(data); j != nil {
		// BeehiveBlockEntity.IGNORED_BEE_TAGS.
		for _, key := range [...]string{"NoGravity", "CannotEnterHiveTicks", "TicksSincePollination", "CropsGrownSincePollination", "hive_pos"} {
			delete(j, key)
		}
		data = mergeNativeMobExtraState(data, j)
	}
	next, ok := home.AddBeeOccupant(data)
	if !ok {
		return
	}
	m.tx.SetBlock(pos, next, nil)
	m.tx.ScheduleBlockUpdate(pos, next, time.Second/20)
	m.tx.PlaySound(pos.Vec3Centre(), sound.Custom{Name: "block.beehive.enter", Volume: 1, Pitch: 1})
	m.tx.EmitGameEvent(world.GameEventBlockChange, pos.Vec3Centre(), world.GameEventContext{Source: m.Self, AffectedState: next})
	_ = m.Ent.CloseIn(m.tx)
}

// pathfindRandomlyTowards ports Bee.pathfindRandomlyTowards: a bee far from
// where it wants to go flies to a spot in the air on the way there.
func (b *beeBehaviour) pathfindRandomlyTowards(m *Mob, target cube.Pos) {
	targetVec := mgl64.Vec3{float64(target.X()) + .5, float64(target.Y()), float64(target.Z()) + .5}
	beePos := m.BlockPos()
	yAdjust := 0
	if yDelta := target.Y() - beePos.Y(); yDelta > 2 {
		yAdjust = 4
	} else if yDelta < -2 {
		yAdjust = -4
	}
	xzDist, yDist := 6, 8
	if dist := absInt(beePos.X()-target.X()) + absInt(beePos.Y()-target.Y()) + absInt(beePos.Z()-target.Z()); dist < 15 {
		xzDist, yDist = dist/2, dist/2
	}
	if next, ok := airRandomPosTowards(m, xzDist, yDist, yAdjust, targetVec, math.Pi/10); ok {
		m.AI.nav.SetMaxVisitedNodesMultiplier(.5)
		m.AI.nav.MoveToPos(m, next[0], next[1], next[2], 1)
	}
}

// beeLookControl ports BeeLookControl: an angry bee does not look around,
// and a pollinating one keeps looking down at its flower.
type beeLookControl struct{ bee *beeBehaviour }

func (c beeLookControl) tick(m *Mob) {
	if c.bee.angry() {
		return
	}
	m.AI.look.keepPitch = c.bee.pollinate.pollinating
	m.AI.look.tick(m)
}

// beeAttackGoal ports BeeAttackGoal: an angry bee that still has its stinger
// attacks.
type beeAttackGoal struct {
	*meleeAttackGoal
	bee *beeBehaviour
}

func (g beeAttackGoal) CanUse(m *Mob) bool {
	return g.meleeAttackGoal.CanUse(m) && g.bee.angry() && !g.bee.hasStung
}

func (g beeAttackGoal) CanContinueToUse(m *Mob) bool {
	return g.meleeAttackGoal.CanContinueToUse(m) && g.bee.angry() && !g.bee.hasStung
}

// beeEnterHiveGoal ports BeeEnterHiveGoal: a bee within two blocks of its
// hive that wants to go home enters it, and forgets a full one.
type beeEnterHiveGoal struct {
	goalFlags
	bee *beeBehaviour
}

func (g *beeEnterHiveGoal) CanUse(m *Mob) bool {
	b := g.bee
	if b.angry() || b.hive == nil || !b.wantsToEnterHive(m) || b.hive.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 4 {
		return false
	}
	home, ok := b.beehive(m)
	if !ok {
		return false
	}
	if !home.IsFull() {
		return true
	}
	b.hive = nil
	return false
}

func (g *beeEnterHiveGoal) CanContinueToUse(*Mob) bool { return false }

func (g *beeEnterHiveGoal) Start(m *Mob) {
	if home, ok := g.bee.beehive(m); ok {
		g.bee.enterHive(m, home)
	}
}

// beeGoToHiveGoal ports BeeGoToHiveGoal: a bee that wants to go home flies
// to its hive, giving up on one it took two minutes to reach or cannot.
type beeGoToHiveGoal struct {
	goalFlags
	bee                         *beeBehaviour
	travellingTicks, ticksStuck int
	blacklisted                 []cube.Pos
	lastPath                    *mobPath
}

func (g *beeGoToHiveGoal) CanUse(m *Mob) bool {
	b := g.bee
	if b.angry() || b.hive == nil || tooFarAway(m, *b.hive) || m.AI.home.set() || !b.wantsToEnterHive(m) || g.reachedTarget(m, *b.hive) {
		return false
	}
	bl, loaded := m.tx.BlockLoaded(*b.hive)
	return loaded && blockInTag(bl, "beehives")
}

func (g *beeGoToHiveGoal) CanContinueToUse(m *Mob) bool { return g.CanUse(m) }

func (g *beeGoToHiveGoal) Start(*Mob) { g.travellingTicks, g.ticksStuck = 0, 0 }

func (g *beeGoToHiveGoal) Stop(m *Mob) {
	g.travellingTicks, g.ticksStuck = 0, 0
	m.AI.nav.Stop()
	m.AI.nav.ResetMaxVisitedNodesMultiplier()
}

func (g *beeGoToHiveGoal) Tick(m *Mob) {
	b := g.bee
	if b.hive == nil {
		return
	}
	g.travellingTicks++
	switch {
	case g.travellingTicks > adjustedTickDelay(g, 2400):
		g.dropAndBlacklistHive()
	case m.AI.nav.InProgress():
	case !beeCloserThan(m, *b.hive, 16):
		if tooFarAway(m, *b.hive) {
			b.dropHive()
		} else {
			b.pathfindRandomlyTowards(m, *b.hive)
		}
	case !g.pathfindDirectlyTowards(m, *b.hive):
		g.dropAndBlacklistHive()
	case g.lastPath != nil && m.AI.nav.Path().sameAs(g.lastPath):
		if g.ticksStuck++; g.ticksStuck > 60 {
			b.dropHive()
			g.ticksStuck = 0
		}
	default:
		g.lastPath = m.AI.nav.Path()
	}
}

// pathfindDirectlyTowards reports if the bee found a path all the way to
// its hive.
func (g *beeGoToHiveGoal) pathfindDirectlyTowards(m *Mob, pos cube.Pos) bool {
	closeEnough := 2
	if beeCloserThan(m, pos, 3) {
		closeEnough = 1
	}
	m.AI.nav.SetMaxVisitedNodesMultiplier(10)
	m.AI.nav.MoveToPosReach(m, float64(pos.X()), float64(pos.Y()), float64(pos.Z()), closeEnough, 1)
	path := m.AI.nav.Path()
	return path != nil && path.CanReach()
}

func (g *beeGoToHiveGoal) blacklistedHive(pos cube.Pos) bool {
	return slices.Contains(g.blacklisted, pos)
}

func (g *beeGoToHiveGoal) dropAndBlacklistHive() {
	if b := g.bee; b.hive != nil {
		g.blacklisted = append(g.blacklisted, *b.hive)
		if len(g.blacklisted) > 3 {
			g.blacklisted = g.blacklisted[len(g.blacklisted)-3:]
		}
	}
	g.bee.dropHive()
}

func (g *beeGoToHiveGoal) reachedTarget(m *Mob, pos cube.Pos) bool {
	if beeCloserThan(m, pos, 2) {
		return true
	}
	path := m.AI.nav.Path()
	return path != nil && path.Target() == pos && path.CanReach() && path.Done()
}

// beeHurtByOtherGoal ports BeeHurtByOtherGoal, which only keeps an angry
// bee after its attacker.
type beeHurtByOtherGoal struct {
	*hurtByTargetGoal
	bee *beeBehaviour
}

func (g beeHurtByOtherGoal) CanContinueToUse(m *Mob) bool {
	return g.bee.angry() && g.hurtByTargetGoal.CanContinueToUse(m)
}

// beeBecomeAngryTargetGoal ports BeeBecomeAngryTargetGoal: an angry bee that
// still has its stinger targets the player it is angry at.
type beeBecomeAngryTargetGoal struct {
	*nearestAttackableTargetGoal
	bee *beeBehaviour
}

func (g beeBecomeAngryTargetGoal) canTarget() bool { return g.bee.angry() && !g.bee.hasStung }

func (g beeBecomeAngryTargetGoal) CanUse(m *Mob) bool {
	return g.canTarget() && g.nearestAttackableTargetGoal.CanUse(m)
}

func (g beeBecomeAngryTargetGoal) CanContinueToUse(m *Mob) bool {
	if g.canTarget() && m.Target() != nil {
		return g.nearestAttackableTargetGoal.CanContinueToUse(m)
	}
	g.target = nil
	return false
}
