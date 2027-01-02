package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func (f *Frostbite) Hurt(d float64, s world.DamageSource) (float64, bool) {
	if f.Dead() || d < 0 || (s.Fire() && f.hasEffect(effect.FireResistance)) {
		return 0, false
	}
	b := f.state()
	d, ok := b.ai.DamageCooldown(f.tx, d)
	if !ok {
		return 0, false
	}
	d = mobArmourAbsorb(b, frostbiteBaseArmour, d, s)
	if r, ok := b.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(s, r.Level())
	}
	d = mobProtectionAbsorb(b, d, s)
	b.health.AddHealth(-d)
	b.ai.Hurt(s)
	f.viewAction(HurtAction{})
	onMobHurt(f.tx, f)
	if f.Dead() {
		b.dead = true
		f.viewAction(DeathAction{})
		f.dropDeathLoot(s)
		_ = f.CloseIn(f.tx)
	}
	return d, true
}

func (f *Frostbite) Heal(h float64, _ world.HealingSource) float64 {
	if h <= 0 || f.Dead() {
		return 0
	}
	old := f.Health()
	f.state().health.AddHealth(h)
	return f.Health() - old
}

func (f *Frostbite) KnockBack(src mgl64.Vec3, force, height float64) {
	b := f.state()
	knockBackResisted(f, src, force, height, b.attrs.get("minecraft:knockback_resistance", 0).value(0, 1))
}

func (f *Frostbite) AddEffect(e effect.Effect) {
	// Undead mobs are immune to Poison and FatalPoison; Frostbites are also immune to Freezing.
	if e.Type() == effect.Poison || e.Type() == effect.FatalPoison || e.Type() == effect.Freezing {
		return
	}
	f.state().effects.Add(e, f)
}

func (f *Frostbite) RemoveEffect(t effect.Type)   { f.state().effects.Remove(t, f) }
func (f *Frostbite) Effects() []effect.Effect     { return f.state().effects.Effects() }
func (f *Frostbite) hasEffect(t effect.Type) bool { _, ok := f.state().effects.Effect(t); return ok }

func (b *frostbiteState) mobAI() *MobAI                 { return &b.ai }
func (b *frostbiteState) effectManager() *EffectManager { return b.effects }
func (b *frostbiteState) headEmpty() bool               { return b.head.Empty() }
func (b *frostbiteState) canPickUpLoot() bool           { return b.canPickupLoot }
func (b *frostbiteState) setCanPickUpLoot(v bool)       { b.canPickupLoot = v }

func (b *frostbiteState) Tick(e *Ent, tx *world.Tx) *Movement {
	ai := &b.ai
	if b.baby {
		ai.EyeHeight = frostbiteBabyEyeHeight
	} else {
		ai.EyeHeight = frostbiteEyeHeight
	}
	self := &Frostbite{Ent: e}
	if sunBurnTick(e, tx) {
		if b.head.Empty() {
			if e.OnFireDuration() < 8*time.Second {
				e.SetOnFire(8 * time.Second)
			}
		} else if _, durable := b.head.Item().(item.Durable); durable {
			b.head = b.head.Damage(randInt(entRandom(tx, e), 2))
			if b.head.Empty() {
				viewEquipment(tx, self)
			}
		}
	}
	if b.tickDrowning(e, tx, self) {
		return nil
	}
	ai.MovementSpeed = b.speed
	ai.FollowRange = frostbiteFollowRange
	if a, ok := b.attrs["minecraft:follow_range"]; ok {
		a.Base = ai.FollowRange
		ai.FollowRange = a.value(0, 2048)
	}
	return ai.Tick(e, self, func(m *Mob) {
		// Java 26.4 Frostbite constructor:
		// setPathfindingMalus(PathType.POWDER_SNOW, 0.0f);
		// setPathfindingMalus(PathType.ON_TOP_OF_POWDER_SNOW, 0.0f);
		m.AI.SetPathfindingMalus(PathPowderSnow, 0)
		m.AI.SetPathfindingMalus(PathOnTopOfPowderSnow, 0)

		m.AI.Goals.Add(1, &frostbiteRangedAttackGoal{
			state:         b,
			speedModifier: 1,
			attackRadius:  frostbiteRangedMaxDist,
			attackTime:    -1,
		})
		m.AI.Goals.Add(2, newMeleeAttackGoal(1, false))
		m.AI.Goals.Add(3, newRandomStrollGoal(1))
		m.AI.Goals.Add(4, newLookAtPlayerGoal(8))
		m.AI.Goals.Add(5, newRandomLookAroundGoal())

		m.AI.Targets.Add(1, newHurtByTargetGoal())
		m.AI.Targets.Add(2, newNearestAttackableTargetGoal(isPlayerEntity, true))
		m.AI.Targets.Add(3, newNearestAttackableTargetGoal(isVillagerOrWanderer, false))
		m.AI.Targets.Add(3, newNearestAttackableTargetGoal(isIronGolem, true))
	})
}

func (b *frostbiteState) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return monsterWalkTarget(m, pos)
}

// tickDrowning ports Frostbite.convertsToWhenDrowning: after 600 ticks with eyes
// underwater, a Frostbite shakes for 300 ticks and converts to a regular Zombie.
func (b *frostbiteState) tickDrowning(e *Ent, tx *world.Tx, self world.Entity) bool {
	if b.ai.NoAI || b.dead || !b.ai.started {
		return false
	}
	m := b.ai.Mob(e, self)
	if !eyeInWater(m) {
		b.inWaterTime = -1
		if b.drownedConverting {
			b.drownedConverting = false
			e.updateState()
		}
		return false
	}
	if !b.drownedConverting {
		if b.inWaterTime++; b.inWaterTime >= 600 {
			b.drownedConversionTime, b.drownedConverting = 300, true
			e.updateState()
		}
		return false
	}
	if b.drownedConversionTime--; b.drownedConversionTime >= 0 {
		return false
	}
	opts := world.EntitySpawnOpts{Position: e.Position(), Rotation: e.Rotation(), SpawnReason: "conversion", SpawnFinalized: true}
	convertMob(tx, self, convertedZombie(opts, b.baby), conversion{keepEquipment: true, preserveCanPickUpLoot: true})
	tx.PlaySound(e.Position(), sound.Custom{Name: "entity.frostbite.converted_to_zombie", Volume: 1, Pitch: 1})
	return true
}

// doHurtTarget ports Frostbite.doHurtTarget: melee attacks deal zombie damage
// and inflict 60 ticks (3s) of Freezing.
func (b *frostbiteState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	damage := b.attack
	if w, ok := b.main.Item().(item.Weapon); ok {
		damage += w.AttackDamage() - 1
	}
	_, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self})
	if !hurt {
		return false
	}
	l.KnockBack(m.data.Pos, 0.4, 0.4)
	if l.Dead() {
		b.convertVillager(m.tx, target)
	}
	l.AddEffect(effect.New(effect.Freezing, 1, frostbiteMeleeFreezeTicks*time.Second/20))
	return true
}

// convertVillager ports Zombie.convertVillagerToZombieVillager for a Frostbite
// that killed a villager.
func (b *frostbiteState) convertVillager(tx *world.Tx, target world.Entity) {
	zombifyVillager(tx, target, &b.random)
}

func (b *frostbiteState) shouldDoRangedAttack(m *Mob) bool {
	if b.main.Empty() {
		return false
	}
	name, _ := b.main.Item().EncodeItem()
	if name != "minecraft:ice_ball" {
		return false
	}
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	distSqr := m.DistanceToSqr(target)
	if distSqr > frostbiteRangedMaxDist*frostbiteRangedMaxDist {
		return false
	}
	minDistSqr := 25.0
	if b.isRanged {
		minDistSqr = 9.0
	}
	return distSqr >= minDistSqr
}

func (b *frostbiteState) performRangedAttack(m *Mob, target world.Entity) {
	spawnPos := m.Position().Add(mgl64.Vec3{0, m.AI.EyeHeight - 0.1, 0})
	dx := target.Position()[0] - m.Position()[0]
	targetY := target.Position()[1] + target.H().Type().BBox(target).Max()[1]/3
	dy := targetY - spawnPos[1]
	dz := target.Position()[2] - m.Position()[2]
	horiz := math.Sqrt(dx*dx + dz*dz)
	vel := shootDirection(m, mgl64.Vec3{dx, dy + horiz*0.2, dz}, 1.6, rangedAttackUncertainty(m))
	opts := world.EntitySpawnOpts{Position: spawnPos, Velocity: vel}
	m.tx.AddEntity(NewIceBall(opts, m.Self))
	m.swing()
	r := m.Random()
	pitch := 1.0 / (float64(r.NextFloat())*0.4 + 0.8)
	m.tx.PlaySound(m.Position(), sound.Custom{Name: "entity.frostbite.throw", Volume: 1, Pitch: pitch})
}

func (b *frostbiteState) rangedAttackIntervals(m *Mob) (minTicks, maxTicks int) {
	switch m.tx.World().Difficulty() {
	case world.DifficultyEasy:
		return 60, 60
	case world.DifficultyHard:
		return 15, 30
	default:
		// Peaceful and Normal: 20..40 ticks.
		return 20, 40
	}
}

type frostbiteRangedAttackGoal struct {
	goalFlags
	state         *frostbiteState
	speedModifier float64
	attackRadius  float64
	target        *world.EntityHandle
	attackTime    int
	seeTime       int
}

func (g *frostbiteRangedAttackGoal) Flags() GoalFlag { return GoalMove | GoalLook }

func (g *frostbiteRangedAttackGoal) CanUse(m *Mob) bool {
	if !g.state.shouldDoRangedAttack(m) {
		return false
	}
	t := m.Target()
	g.target = t.H()
	return true
}

func (g *frostbiteRangedAttackGoal) CanContinueToUse(m *Mob) bool {
	if g.CanUse(m) {
		return true
	}
	if g.target == nil {
		return false
	}
	t, ok := g.target.Entity(m.tx)
	return ok && entityAlive(t) && g.state.shouldDoRangedAttack(m) && !m.AI.nav.IsDone()
}

func (g *frostbiteRangedAttackGoal) Start(m *Mob) {
	m.SetAggressive(true)
	g.state.isRanged = true
}

func (g *frostbiteRangedAttackGoal) Stop(m *Mob) {
	m.SetAggressive(false)
	g.state.isRanged = false
	g.target, g.seeTime, g.attackTime = nil, 0, -1
}

func (g *frostbiteRangedAttackGoal) RequiresUpdateEveryTick() bool { return true }

func (g *frostbiteRangedAttackGoal) Tick(m *Mob) {
	if g.target == nil {
		return
	}
	target, ok := g.target.Entity(m.tx)
	if !ok {
		return
	}
	distSqr := m.DistanceToSqr(target)
	sight := m.HasLineOfSight(target)
	if sight {
		g.seeTime++
	} else {
		g.seeTime = 0
	}
	if distSqr <= g.attackRadius*g.attackRadius && g.seeTime >= 5 {
		m.AI.nav.Stop()
	} else {
		m.AI.nav.MoveToEntity(m, target, g.speedModifier)
	}
	m.AI.look.SetLookAtEntityWith(target, 30, 30)
	minInt, maxInt := g.state.rangedAttackIntervals(m)
	span := float64(maxInt - minInt)
	if g.attackTime--; g.attackTime == 0 {
		if !sight {
			return
		}
		g.state.performRangedAttack(m, target)
		dist := math.Sqrt(distSqr) / g.attackRadius
		g.attackTime = int(math.Floor(dist*span)) + minInt
	} else if g.attackTime < 0 {
		g.attackTime = int(math.Floor(float64(minInt) + math.Sqrt(distSqr)/g.attackRadius*span))
	}
}

func isVillagerOrWanderer(e world.Entity) bool {
	id := e.H().Type().EncodeEntity()
	return id == "minecraft:villager" || id == "minecraft:wandering_trader"
}

func isIronGolem(e world.Entity) bool {
	return e.H().Type().EncodeEntity() == "minecraft:iron_golem"
}
