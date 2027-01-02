package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	zombieType = hostileType{id: "minecraft:zombie", width: .6, height: 1.95, health: 20, speed: .23, attack: 3}
	huskType   = hostileType{id: "minecraft:husk", width: .6, height: 1.95, health: 20, speed: .23, attack: 3}
)

type zombieMob struct{ hostileLiving }
type zombie struct{ *zombieMob }
type Husk struct{ *zombieMob }

func (m *zombieMob) state() *zombieState { return m.Behaviour().(*zombieState) }

func NewZombie(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(zombieType, zombieType)
}

func NewHusk(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(huskType, huskType)
}

type zombieState struct {
	undeadState
	random vanilla.Random
	*zombieVillagerData
	conversionTime, drownedConversionTime  int
	baby, canBreakDoors, drownedConverting bool
}

func (b *zombieState) Baby() bool { return b.baby }

func (m *zombieMob) Tick(tx *world.Tx, n int64) {
	b := m.state()
	b.effects.Tick(m, tx)
	b.tickRidingLink(m.Ent, tx)
	if !m.tickCure(tx) {
		m.Ent.Tick(tx, n)
	}
}

func (b *zombieState) Tick(e *Ent, tx *world.Tx) *Movement {
	if b.kind != "minecraft:husk" {
		b.burnUndead(e, tx)
	}
	if b.kind != "minecraft:zombie_villager" && b.tickDrowning(e, tx) {
		return nil
	}
	eyeHeight := 1.74
	if b.baby {
		eyeHeight = .93
	}
	b.prepareAI(eyeHeight, 35)
	return b.ai.Tick(e, hostileSelf(e, b.kind), b.registerGoals)
}

func (b *zombieState) afterAiStep(m *Mob) {
	if b.canPickupLoot && !b.dead {
		pickUpLoot(m, b, nil, nil)
	}
}

type zombieSpawnGroupData struct {
	baby                  bool
	canSpawnJockey        bool
	triedToSpawnCamelHusk bool
}

// chickenJockey is how Zombie.finalizeSpawn makes a baby zombie a chicken
// jockey.
type chickenJockey int

const (
	noChickenJockey chickenJockey = iota
	// nearbyChickenJockey rides a chicken near that nothing rides.
	nearbyChickenJockey
	// newChickenJockey rides a chicken that spawns with it.
	newChickenJockey
)

// finalizeZombieSpawn ports what Zombie.finalizeSpawn decides for all
// zombies. populate fills in the equipment of the kind, as its
// populateDefaultEquipmentSlots does, before its spawn equipment may be
// enchanted and, on Halloween, a pumpkin put on its head.
func finalizeZombieSpawn(reason string, difficulty world.LocalDifficulty, r *vanilla.Random, group *world.EntitySpawnGroup, h equipmentHolder, populate func()) (baby, canBreakDoors, canPickupLoot bool, jockey chickenJockey) {
	if r == nil {
		return
	}
	if reason != "conversion" {
		canPickupLoot = float64(r.NextFloat()) < .55*float64(difficulty.SpecialMultiplier())
	}
	data := (*zombieSpawnGroupData)(nil)
	if group != nil {
		data, _ = group.Data.(*zombieSpawnGroupData)
	}
	if data == nil {
		data = &zombieSpawnGroupData{baby: r.NextFloat() < .05, canSpawnJockey: true}
		if group != nil {
			group.Data = data
		}
	}
	baby = data.baby
	if baby && data.canSpawnJockey {
		if r.NextFloat() < .05 {
			jockey = nearbyChickenJockey
		} else if r.NextFloat() < .05 {
			jockey = newChickenJockey
		}
	}
	canBreakDoors = float64(r.NextFloat()) < float64(difficulty.SpecialMultiplier())*.1
	if reason != "conversion" {
		populate()
		populateDefaultEnchantments(h, r, difficulty.SpecialMultiplier())
	}
	halloweenHead(h, r)
	return
}

func (m *zombieMob) FinalizeSpawn(reason string, r *vanilla.Random) {
	if r == nil {
		return
	}
	b := m.state()
	difficulty := m.finalizeBaseSpawn(r)
	special, hard := difficulty.SpecialMultiplier(), difficulty.Base == world.DifficultyHard
	if m.tx == nil {
		return
	}
	baby, doors, pickup, jockey := finalizeZombieSpawn(reason, difficulty, r, m.H().SpawnGroup(), b, func() {
		// Zombie.populateDefaultEquipmentSlots: armour, then now and
		// then an iron weapon.
		populateDefaultArmour(b, r, special, hard)
		chance := float32(.01)
		if hard {
			chance = .05
		}
		if r.NextFloat() < chance {
			switch r.NextInt(6) {
			case 0:
				b.main = item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
			case 1:
				b.main = item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			default:
				b.main = item.NewStack(item.Shovel{Tier: item.ToolTierIron}, 1)
			}
		}
	})
	// Zombie.finalizeSpawn only ever makes a zombie a baby.
	b.baby, b.canBreakDoors = b.baby || baby, doors
	if reason != "conversion" {
		b.canPickupLoot = pickup
	}
	rideChickenJockey(m.tx, m, jockey)
	if b.baby {
		b.speed = hostileTypeFor(b.kind).speed * 1.5
	}
	b.handleZombieAttributes(special, r)
	if b.kind == "minecraft:husk" {
		if reason != "conversion" {
			b.canPickupLoot = r.NextFloat() < .55*special
		}
		m.finalizeHuskCamel(reason, r)
	}
}

// rideChickenJockey makes a baby zombie a chicken jockey as
// Zombie.finalizeSpawn does: it gets on the first chicken near that nothing
// rides, or on one that spawns with it.
func rideChickenJockey(tx *world.Tx, rider world.Entity, jockey chickenJockey) {
	var chicken *Chicken
	switch jockey {
	case nearbyChickenJockey:
		box := rider.H().Type().BBox(rider).Translate(rider.Position()).GrowVec3(mgl64.Vec3{5, 3, 5})
		for e := range tx.EntitiesWithin(box) {
			if c, ok := e.(*Chicken); ok && !c.Dead() && len(passengersOf(tx, c)) == 0 {
				chicken = c
				break
			}
		}
	case newChickenJockey:
		opts := world.EntitySpawnOpts{Position: rider.Position(), Rotation: cube.Rotation{rider.Rotation().Yaw(), 0}, SpawnReason: "jockey"}
		chicken, _ = tx.AddEntity(NewChicken(opts, ChickenBehaviourConfig{})).(*Chicken)
	}
	if chicken == nil {
		return
	}
	chicken.behaviour().jockey = true
	mobStartRiding(tx, rider, chicken, false)
}

func (m *zombieMob) finalizeHuskCamel(reason string, r *vanilla.Random) {
	group := m.H().SpawnGroup()
	if group == nil {
		return
	}
	data, ok := group.Data.(*zombieSpawnGroupData)
	if !ok || data == nil {
		return
	}
	if reason != "natural" {
		data.triedToSpawnCamelHusk = true
	}
	if data.triedToSpawnCamelHusk {
		return
	}
	pos := m.Position()
	if !spawnNoCollision(m.tx, camelHuskType.BBox(nil).Translate(pos)) {
		return
	}
	data.triedToSpawnCamelHusk = true
	if r.NextFloat() >= .1 {
		return
	}
	m.state().main = item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
	opts := world.EntitySpawnOpts{Position: pos, Rotation: m.Rotation(), SpawnReason: "natural"}
	entity := m.tx.AddEntity(NewCamelHusk(opts))
	var camel *Mount
	switch v := entity.(type) {
	case *CamelHusk:
		camel = v.Mount
	case *Mount:
		camel = v
	}
	if camel == nil {
		return
	}
	camel.b().passengers[0] = m.H()
	seatRider(m, camel)
	m.state().ridingLinkPending = true
	rider := m.tx.AddEntity(NewParched(opts))
	if parched, ok := rider.(*Parched); ok {
		camel.b().passengers[1] = parched.H()
		seatRider(parched, camel)
		parched.state().ridingLinkPending = true
	}
}

// handleZombieAttributes ports Zombie.handleAttributes: a zombie spawns with
// a small chance to call reinforcements, a knockback resistance and follow
// range bonus, and now and then as a leader with more health, a greater
// chance of reinforcements and the strength to break doors.
func (b *zombieState) handleZombieAttributes(special float32, r *vanilla.Random) {
	b.attrs.get("minecraft:spawn_reinforcements", 0).Base = r.NextDouble() * float64(float32(.1))
	b.attrs.get("minecraft:knockback_resistance", 0).setModifier("minecraft:random_spawn_bonus", r.NextDouble()*float64(float32(.05)), "add_value")
	if bonus := r.NextDouble() * 1.5 * float64(special); bonus > 1 {
		b.attrs.get("minecraft:follow_range", 0).setModifier("minecraft:zombie_random_spawn_bonus", bonus, "add_multiplied_total")
	}
	if r.NextFloat() < special*.05 {
		b.attrs.get("minecraft:spawn_reinforcements", 0).setModifier("minecraft:leader_zombie_bonus", r.NextDouble()*.25+.5, "add_value")
		health := b.attrs.get("minecraft:max_health", 20)
		health.setModifier("minecraft:leader_zombie_bonus", r.NextDouble()*3+1, "add_multiplied_total")
		maxHealth := health.value(1, 1024)
		b.health.SetMaxHealth(maxHealth)
		b.health.AddHealth(maxHealth)
		b.canBreakDoors = true
	}
}

// zombieKind reports whether a hostile mob kind is a Zombie in Java.
func zombieKind(kind string) bool {
	return kind == "minecraft:zombie" || kind == "minecraft:husk" || kind == "minecraft:zombie_villager"
}

type reinforcementCaller interface {
	callReinforcements(*hostileLiving, world.DamageSource)
}

// callReinforcements ports the reinforcements of Zombie.hurtServer: on hard,
// a zombie fighting a target may call another zombie of its kind to a spot
// seven to forty blocks away out of sight of players, each call lowering
// the chance of the next for both.
func (b *zombieState) callReinforcements(m *hostileLiving, src world.DamageSource) {
	tx := m.tx
	mob, ok := mobOf(m)
	if !ok {
		return
	}
	target := mob.Target()
	if target == nil {
		if attacker := damageAttacker(src); attacker != nil {
			if _, living := attacker.(Living); living {
				target = attacker
			}
		}
	}
	r := mob.Random()
	chance := b.attrs.get("minecraft:spawn_reinforcements", 0)
	if target == nil || tx.World().Difficulty() != world.DifficultyHard || float64(r.NextFloat()) >= chance.value(0, 1) || !tx.World().SpawnMobsEnabled() {
		return
	}
	spawn := tx.World().EntityRegistry().Config().SpawnMob
	if spawn == nil {
		return
	}
	p := m.Position()
	x, y, z := int(math.Floor(p[0])), int(math.Floor(p[1])), int(math.Floor(p[2]))
	nextInt := func(lo, hi int) int { return lo + int(r.NextInt(int32(hi-lo+1))) }
	t, ok := tx.World().EntityRegistry().Lookup(b.kind)
	if !ok {
		return
	}
	for range 50 {
		pos := cube.Pos{x + nextInt(7, 40)*nextInt(-1, 1), y + nextInt(7, 40)*nextInt(-1, 1), z + nextInt(7, 40)*nextInt(-1, 1)}
		if !spawnPositionOk(tx, b.kind, pos) || !checkSpawnRules(tx, b.kind, pos, r) {
			continue
		}
		at := pos.Vec3()
		box := t.BBox(nil).Translate(at)
		if nearbyAlivePlayer(tx, at, 7) || livingEntityIn(tx, box) || !spawnNoCollision(tx, box) || liquidIn(tx, box) {
			continue
		}
		handle := spawn(b.kind, world.EntitySpawnOpts{Position: at, SpawnReason: "reinforcement", SpawnSeed: r.NextLong()})
		if handle == nil {
			return
		}
		called := tx.AddEntity(handle)
		if cm, ok := mobOf(called); ok {
			cm.SetTarget(target)
		}
		charge, _ := chance.modifier("minecraft:reinforcement_caller_charge")
		chance.setModifier("minecraft:reinforcement_caller_charge", charge-.05, "add_value")

		if callee, ok := called.(interface{ chargeReinforcement() }); ok {
			callee.chargeReinforcement()
		}
		return
	}
}

func (m *zombieMob) chargeReinforcement() {
	m.state().attrs.get("minecraft:spawn_reinforcements", 0).setModifier("minecraft:reinforcement_callee_charge", -.05, "add_value")
}

// registerGoals ports Zombie.registerGoals and addBehaviourGoals.
func (b *zombieState) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(8, newLookAtPlayerGoal(8))
	ai.Goals.Add(8, newRandomLookAroundGoal())
	attack := newMeleeAttackGoal(1, false)
	raiseArmTicks := 0
	attack.OnTick = func(m *Mob, g *meleeAttackGoal) {
		raiseArmTicks++
		m.SetAggressive(raiseArmTicks >= 5 && g.TicksUntilNextAttack() < g.AttackInterval()/2)
	}
	ai.Goals.Add(2, newSpearUseGoal(1, 1, 10, 2))
	ai.Goals.Add(3, &zombieAttackGoal{meleeAttackGoal: attack, raiseArmTicks: &raiseArmTicks})
	ai.Goals.Add(7, newWaterAvoidingRandomStrollGoal(1))
	if b.canBreakDoors {
		ai.nav.SetCanOpenDoors(true)
		ai.Goals.Add(1, newBreakDoorGoal(func(d world.Difficulty) bool { return d == world.DifficultyHard }))
	}
	hurt := newHurtByTargetGoal()
	hurt.AlertOthers, hurt.AlertIgnore = true, entityIs("minecraft:zombified_piglin")
	ai.Targets.Add(1, hurt)
	ai.Targets.Add(2, newNearestAttackableTargetGoal(nil, true))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(entityTypes{"minecraft:villager", "minecraft:wandering_trader"}, false))
	ai.Targets.Add(3, newNearestAttackableTypesGoal(entityTypes{"minecraft:iron_golem"}, true))
	turtles := newNearestAttackableTypesGoal(entityTypes{"minecraft:turtle"}, true)
	turtles.Selector = func(m *Mob, target world.Entity) bool {
		baby, ok := target.(interface{ Baby() bool })
		return ok && baby.Baby() && !pathWater(m.tx, cube.PosFromVec3(target.Position()))
	}
	ai.Targets.Add(5, turtles)
}

// zombieAttackGoal is Java's ZombieAttackGoal: a melee attack that lowers
// the arms of the zombie when it stops.
type zombieAttackGoal struct {
	*meleeAttackGoal
	raiseArmTicks *int
}

func (g *zombieAttackGoal) Start(m *Mob) {
	g.meleeAttackGoal.Start(m)
	*g.raiseArmTicks = 0
}

func (g *zombieAttackGoal) Stop(m *Mob) {
	g.meleeAttackGoal.Stop(m)
	m.SetAggressive(false)
}

// doHurtTarget ports Mob.doHurtTarget with the overrides of Zombie and Husk:
// a burning zombie with empty hands may set its target alight and a husk
// makes it hungry.
func (b *zombieState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}

	dealt, hurt := b.meleeHit(m, l, .4)
	if !hurt {
		return false
	}
	difficulty := float64(m.tx.LocalDifficulty(m.BlockPos()).Effective)
	if b.main.Empty() && m.OnFireDuration() > 0 && float64(m.Random().NextFloat()) < difficulty*.3 {
		if f, ok := target.(interface{ SetOnFire(time.Duration) }); ok {
			f.SetOnFire(time.Duration(2*int(difficulty)) * time.Second)
		}
	}
	if l.Dead() {
		zombifyVillager(m.tx, target, &b.random)
	}
	if b.kind == "minecraft:husk" && b.main.Empty() && dealt > 0 {
		ticks := 140 * int(difficulty)
		l.AddEffect(effect.New(effect.Hunger, 1, time.Duration(ticks)*time.Second/20))
	}
	return true
}
