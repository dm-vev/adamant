package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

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

// shearOff ports Mob.shearItem: the item drops at the seat of the mob, which
// plays its shearing sound and emits a shear game event.
func shearOff(tx *world.Tx, e world.Entity, user world.Entity, stack item.Stack, seatHeight float64, soundType string) {
	pos := e.Position().Add(mgl64.Vec3{0, seatHeight, 0})
	tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos}, stack))
	tx.PlaySound(e.Position(), sound.Event{Name: soundType, Entity: e.H().Type().EncodeEntity()})
	tx.EmitGameEvent(world.GameEventShear, e.Position(), world.GameEventContext{Source: user})
}

// sheepColourForClimate draws the fleece colour for natural and template
// spawns. Only a common roll consumes the second draw for pink.
func sheepColourForClimate(random *vanilla.Random, climate string) int {
	var rare [4]int
	common := 0
	switch climate {
	case "warm":
		rare, common = [4]int{7, 8, 0, 15}, 12
	case "cold":
		rare, common = [4]int{8, 7, 0, 12}, 15
	default:
		rare = [4]int{15, 7, 8, 12}
	}
	choice := random.NextInt(100)
	for i, weight := range [...]int32{5, 5, 5, 3} {
		choice -= weight
		if choice < 0 {
			return rare[i]
		}
	}
	if random.NextInt(500) == 499 {
		return 6
	}
	return common
}

// dropShorn spawns what an entity sheds when it is sheared at the position
// given, as spawnAtLocation does: one item to an entity.
func dropShorn(tx *world.Tx, at mgl64.Vec3, shorn item.Stack) {
	for range shorn.Count() {
		tx.AddEntity(NewItemDrop(tx, world.EntitySpawnOpts{Position: at}, shorn.Grow(1-shorn.Count())))
	}
}

// playSaddleEquip plays the sound a mob makes when it is saddled, as
// LivingEntity.onEquipItem does with the getEquipSound of the mob: Pig and
// Strider override the horse saddle sound of the Equippable of a saddle with
// their own.
func playSaddleEquip(tx *world.Tx, e world.Entity, name string) {
	tx.PlaySound(e.Position(), sound.Custom{Name: name, Volume: 1, Pitch: 1})
}

// shootVelocity ports Projectile.getMovementToShoot: the direction, spread
// by a triangular distribution growing with the uncertainty, at the power
// passed.
func shootVelocity(r *vanilla.Random, d mgl64.Vec3, power, uncertainty float64) mgl64.Vec3 {
	spread := .0172275 * uncertainty
	triangle := func() float64 { return spread * (r.NextDouble() - r.NextDouble()) }
	return d.Normalize().Add(mgl64.Vec3{triangle(), triangle(), triangle()}).Mul(power)
}

// waterAvoidingRandomFlyingPos ports WaterAvoidingRandomFlyingGoal.getPosition:
// a spot ahead of the mob hovering over the ground, or else in the air.
func waterAvoidingRandomFlyingPos(m *Mob) (mgl64.Vec3, bool) {
	dir := m.data.Rot.Vec3()
	if pos, ok := hoverRandomPos(m, 8, 7, dir[0], dir[2], math.Pi/2, 3, 1); ok {
		return pos, true
	}
	return airAndWaterRandomPos(m, 8, 4, -2, dir[0], dir[2], math.Pi/2)
}

// tickWaterSensitive ports the damage water deals in LivingEntity.aiStep to
// mobs sensitive to water while they stand in water or rain.
func tickWaterSensitive(m *Mob) {
	top := mgl64.Vec3{m.data.Pos[0], m.BBox().Max()[1], m.data.Pos[2]}
	if m.InWater() || m.tx.RainingAt(m.BlockPos()) || m.tx.RainingAt(cube.PosFromVec3(top)) {
		if l, ok := m.Self.(Living); ok {
			l.Hurt(1, DrowningDamageSource{})
		}
	}
}

// nearbyAlivePlayer ports Level.hasNearbyAlivePlayer.
func nearbyAlivePlayer(tx *world.Tx, pos mgl64.Vec3, dist float64) bool {
	for p := range tx.Players() {
		if !spectator(p) && entityAlive(p) && p.Position().Sub(pos).LenSqr() < dist*dist {
			return true
		}
	}
	return false
}

// neutralMob is implemented by the behaviours of mobs angered as Java's
// NeutralMob.
type neutralMob interface {
	forgetCurrentTargetAndRefreshUniversalAnger(m *Mob)
}

// resetUniversalAngerTargetGoal makes a mob hit by a player angry at all
// players under the universal_anger game rule, ported from Java's
// ResetUniversalAngerTargetGoal.
type resetUniversalAngerTargetGoal struct {
	goalFlags
	lastHurtByPlayer int
	// alertSameType makes the mobs of the same type around angry at all
	// players too.
	alertSameType bool
}

func (g *resetUniversalAngerTargetGoal) CanUse(m *Mob) bool {
	if !m.tx.World().GameRuleBool("universal_anger") {
		return false
	}
	attacker, timestamp := m.LastHurtBy()
	return attacker != nil && isPlayerEntity(attacker) && timestamp > g.lastHurtByPlayer
}

func (g *resetUniversalAngerTargetGoal) Start(m *Mob) {
	_, g.lastHurtByPlayer = m.LastHurtBy()
	if n, ok := m.Behaviour().(neutralMob); ok {
		n.forgetCurrentTargetAndRefreshUniversalAnger(m)
	}
	if !g.alertSameType {
		return
	}
	r := m.AI.FollowRange
	for e := range m.tx.EntitiesWithin(m.BBox().GrowVec3(mgl64.Vec3{r, 10, r})) {
		if e.H() == m.H() || e.H().Type() != m.H().Type() || spectator(e) {
			continue
		}
		if other, ok := mobOf(e); ok {
			if n, ok := other.Behaviour().(neutralMob); ok {
				n.forgetCurrentTargetAndRefreshUniversalAnger(other)
			}
		}
	}
}

// newUniversalAngerGoal gives each neutral mob its own hit timestamp.
// Wolves, bees and zombified piglins alert nearby members of their species.
func newUniversalAngerGoal(alertSameType bool) Goal {
	return &resetUniversalAngerTargetGoal{lastHurtByPlayer: -1, alertSameType: alertSameType}
}

// spawnNoCollision ports Level.noCollision for a spawn box: no block and no
// boat or shulker collides with it. Like BlockCollisions, which skips the
// cells of chunks that are not loaded, it takes those for empty: the cells it
// searches a block further than the box include those of the chunk beside the
// one a mob spawns at the edge of, which a newly generated chunk may have no
// neighbours loaded for.
func spawnNoCollision(tx *world.Tx, box cube.BBox) bool {
	for x := int(math.Floor(box.Min()[0])) - 1; x <= int(math.Ceil(box.Max()[0])); x++ {
		for y := int(math.Floor(box.Min()[1])) - 1; y <= int(math.Ceil(box.Max()[1])); y++ {
			for z := int(math.Floor(box.Min()[2])) - 1; z <= int(math.Ceil(box.Max()[2])); z++ {
				pos := cube.Pos{x, y, z}
				b, ok := tx.BlockLoaded(pos)
				if !ok {
					continue
				}
				for _, bb := range b.Model().BBox(pos, tx) {
					if bb.Translate(pos.Vec3()).IntersectsWith(box) {
						return false
					}
				}
			}
		}
	}
	for e := range tx.EntitiesWithin(box) {
		switch e.H().Type().EncodeEntity() {
		case "minecraft:boat", "minecraft:chest_boat", "minecraft:shulker":
			if e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
				return false
			}
		}
	}
	return true
}

// zombieAttackGoal is Java's ZombieAttackGoal: a melee attack that lowers
// the arms of the zombie when it stops.
type zombieAttackGoal struct {
	*meleeAttackGoal
	raiseArmTicks int
}

func newZombieAttackGoal() *zombieAttackGoal {
	goal := &zombieAttackGoal{}
	goal.initAttack()
	return goal
}

func (goal *zombieAttackGoal) initAttack() {
	goal.meleeAttackGoal = newMeleeAttackGoal(1, false)
	goal.OnTick = func(m *Mob, g *meleeAttackGoal) {
		goal.raiseArmTicks++
		m.SetAggressive(goal.raiseArmTicks >= 5 && g.TicksUntilNextAttack() < g.AttackInterval()/2)
	}
}

func (g *zombieAttackGoal) Start(m *Mob) {
	g.meleeAttackGoal.Start(m)
	g.raiseArmTicks = 0
}

func (g *zombieAttackGoal) Stop(m *Mob) {
	g.meleeAttackGoal.Stop(m)
	m.SetAggressive(false)
}
