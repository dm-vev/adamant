package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	evokerType     = hostileType{id: "minecraft:evoker", width: .6, height: 1.95, health: 24, speed: .5, attack: 3}
	vindicatorType = hostileType{id: "minecraft:vindicator", width: .6, height: 1.95, health: 24, speed: .35, attack: 5}
	pillagerType   = hostileType{id: "minecraft:pillager", width: .6, height: 1.95, health: 24, speed: .35, attack: 5}
	vexType        = hostileType{id: "minecraft:vex", width: .4, height: .8, health: 14, speed: .35, attack: 4}
	ravagerType    = hostileType{id: "minecraft:ravager", width: 1.95, height: 2.2, health: 100, speed: .3, attack: 12}
)

type illagerMob struct{ hostileLiving }
type Pillager struct{ *illagerMob }
type Vindicator struct{ *illagerMob }
type evoker struct{ *illagerMob }
type vex struct{ *illagerMob }
type ravager struct{ *illagerMob }

func (m *illagerMob) state() *illagerState { return m.Behaviour().(*illagerState) }

func NewPillager(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(pillagerType, pillagerType)
}

func NewVindicator(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(vindicatorType, vindicatorType)
}

func NewEvoker(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(evokerType, evokerType)
}

func NewVex(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(vexType, vexType)
}

func NewRavager(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(ravagerType, ravagerType)
}

type illagerState struct {
	hostileBase
	raiderState
	random                                   vanilla.Random
	headDropGuaranteed, johnny               bool
	chargingCrossbow, crossbowCharged        bool
	spell                                    illagerSpell
	vexHasBound, vexLimitedLife, vexCharging bool
	spellTicks                               int
	wololoTarget, vexOwner                   *world.EntityHandle
	vexBound                                 cube.Pos
	vexLifeTicks                             int
	vexMove                                  vexMoveControl
	ravagerAttack, ravagerStun, ravagerRoar  int
}

func (b *illagerState) decodeFamily(_, extra map[string]any) {
	b.raidID, b.raidWave, b.raidLeader = nbtconv.Int64(extra, "RaidID"), int(nbtconv.Int32(extra, "RaidWave")), nbtBool(extra, "RaidLeader")
	b.headDropGuaranteed = nbtBool(extra, "RaidBannerDrop")
	b.patrolLeader, b.patrolling = nbtBool(extra, "PatrolLeader"), nbtBool(extra, "Patrolling")
	b.johnny = nbtBool(extra, "Johnny")
	b.spellTicks = int(nbtconv.Int32(extra, "SpellTicks"))
	b.ravagerAttack, b.ravagerStun, b.ravagerRoar = int(nbtconv.Int32(extra, "AttackTick")), int(nbtconv.Int32(extra, "StunTick")), int(nbtconv.Int32(extra, "RoarTick"))
	if _, ok := extra["life_ticks"]; ok {
		b.vexLimitedLife, b.vexLifeTicks = true, int(nbtconv.Int32(extra, "life_ticks"))
	}
	if bound, ok := extra["bound_pos"].([]int32); ok && len(bound) == 3 {
		b.vexBound, b.vexHasBound = cube.Pos{int(bound[0]), int(bound[1]), int(bound[2])}, true
	}
	if target, ok := extra["patrol_target"].([]int32); ok && len(target) == 3 {
		b.patrolTarget, b.hasPatrolTarget = cube.Pos{int(target[0]), int(target[1]), int(target[2])}, true
	}
	if b.raidLeader && !b.head.Empty() {
		b.headDropGuaranteed = true
	}
}

func (b *illagerState) encodeFamily(_, extra map[string]any) {
	extra["RaidID"], extra["RaidWave"], extra["RaidLeader"] = b.raidID, int32(b.raidWave), b.raidLeader
	extra["RaidBannerDrop"] = b.headDropGuaranteed
	extra["PatrolLeader"], extra["Patrolling"] = b.patrolLeader, b.patrolling
	delete(extra, "patrol_target")
	if b.hasPatrolTarget {
		extra["patrol_target"] = []int32{int32(b.patrolTarget[0]), int32(b.patrolTarget[1]), int32(b.patrolTarget[2])}
	}
	switch b.kind {
	case "minecraft:vindicator":
		delete(extra, "Johnny")
		if b.johnny {
			extra["Johnny"] = true
		}
	case "minecraft:evoker":
		extra["SpellTicks"] = int32(b.spellTicks)
	case "minecraft:ravager":
		extra["AttackTick"], extra["StunTick"], extra["RoarTick"] = int32(b.ravagerAttack), int32(b.ravagerStun), int32(b.ravagerRoar)
	case "minecraft:vex":
		delete(extra, "life_ticks")
		delete(extra, "bound_pos")
		if b.vexLimitedLife {
			extra["life_ticks"] = int32(b.vexLifeTicks)
		}
		if b.vexHasBound {
			extra["bound_pos"] = []int32{int32(b.vexBound[0]), int32(b.vexBound[1]), int32(b.vexBound[2])}
		}
	}
}

func (b *illagerState) dropChance(slot int) float32 {
	if slot == slotHead && b.headDropGuaranteed {
		return 2
	}
	return b.hostileBase.dropChance(slot)
}

func (b *illagerState) equipBanner() {
	b.head, b.headDropGuaranteed = ominousBannerStack(), true
}

func (m *illagerMob) Tick(tx *world.Tx, n int64) {
	m.state().effects.Tick(m, tx)
	m.Ent.Tick(tx, n)
}

func (b *illagerState) Tick(e *Ent, tx *world.Tx) *Movement {
	b.joinRaid(e, tx)
	ai := &b.ai
	switch b.kind {
	case "minecraft:vex":
		b.prepareAI(.51875, 16)
		ai.NoGravity, ai.NoPhysics = true, true
	case "minecraft:ravager":
		b.prepareAI(1.87, 32)
		ai.StepHeight, ai.MaxHeadYaw = 1, 45
	case "minecraft:pillager":
		b.prepareAI(1.6575, 32)
	default:
		b.prepareAI(1.6575, 12)
	}
	self := hostileSelf(e, b.kind)
	if hostileRaidMob(b.kind) {
		b.raiderTick(ai.Mob(e, self))
	}
	mov := ai.Tick(e, self, b.registerGoals)
	if !b.dead {
		switch b.kind {
		case "minecraft:ravager":
			b.tickRavager(ai.Mob(e, self))
		case "minecraft:vex":
			b.tickVexLife(ai.Mob(e, self))
		}
	}
	return mov
}

func (b *illagerState) registerGoals(m *Mob) {
	switch b.kind {
	case "minecraft:pillager":
		registerPillagerGoals(m, b)
	case "minecraft:vindicator":
		registerVindicatorGoals(m, b)
	case "minecraft:evoker":
		registerEvokerGoals(m, b)
	case "minecraft:vex":
		registerVexGoals(m, b)
	case "minecraft:ravager":
		registerRavagerGoals(m, b)
	}
}

func (b *illagerState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	knockback := .4
	if b.kind == "minecraft:ravager" {
		b.ravagerAttack = 10
		m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.ravager.attack", Volume: 1, Pitch: 1})
		knockback = .95
	}
	_, hurt := b.meleeHit(m, l, knockback)
	return hurt
}

func hostileRaidMob(kind string) bool {
	switch kind {
	case "minecraft:evoker", "minecraft:vindicator", "minecraft:pillager", "minecraft:ravager":
		return true
	}
	return false
}

func (b *illagerState) joinRaid(e *Ent, tx *world.Tx) {
	raid := tx.Raids().ForRaider(e)
	if raid != nil {
		// Raiders stay with a raid they won to celebrate it.
		if raid.Status() == world.RaidDefeat {
			b.raidID = raid.ID()
			return
		}
		if !raid.Active() {
			tx.Raids().RaiderDied(e)
			b.raidID, b.raidWave, b.raidLeader = 0, 0, false
			return
		}
		b.raidID = raid.ID()
		return
	}
	if b.raidID == 0 && hostileRaidMob(b.kind) {
		if nearby := tx.Raids().At(cube.PosFromVec3(e.Position())); nearby != nil {
			b.raidID = nearby.ID()
		}
	}
	if b.raidID == 0 {
		return
	}
	if tx.Raids().RegisterRaider(b.raidID, e) {
		return
	}
	b.raidID, b.raidWave, b.raidLeader = 0, 0, false
}

func (m *illagerMob) FinalizeSpawn(reason string, r *vanilla.Random) {
	if r == nil {
		return
	}
	b := m.state()
	special := m.finalizeBaseSpawn(r).SpecialMultiplier()
	switch b.kind {
	case "minecraft:pillager":
		b.main = item.NewStack(item.Crossbow{}, 1)
		populateDefaultEnchantments(b, r, special)
		// Pillager.enchantSpawnedWeapon: one in 300 crossbows pierce.
		if r.NextInt(300) == 0 {
			b.main = b.main.WithEnchantments(item.NewEnchantment(enchantment.Piercing, 1))
		}
	case "minecraft:vindicator":
		b.main = item.NewStack(item.Axe{Tier: item.ToolTierIron}, 1)
	case "minecraft:vex":
		b.main = item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
		b.setDropChance(slotMainhand, 0)
		populateDefaultEnchantments(b, r, special)
	}
	// PatrollingMonster.finalizeSpawn: outside patrols, events and
	// structures, 6% of raiders that can lead become patrol leaders; patrol
	// spawns patrol.
	if hostileRaidMob(b.kind) && b.kind != "minecraft:ravager" && reason != "patrol" && reason != "event" && reason != "structure" && r.NextFloat() < .06 {
		b.patrolLeader = true
	}
	if reason == "patrol" {
		b.patrolling = true
	}
	if b.kind == "minecraft:vindicator" {
		// Vindicator.finalizeSpawn equips it after PatrollingMonster's.
		populateDefaultEnchantments(b, r, special)
	}
	if b.raidLeader || b.patrolLeader {
		b.equipBanner()
	}
}

func ominousBannerStack() item.Stack {
	return item.NewStack(block.Banner{Colour: item.ColourWhite(), Illager: true, Patterns: []block.BannerPatternLayer{
		{Type: block.BorderBannerPattern(), Colour: item.ColourLightGrey()},
		{Type: block.StripeMiddleBannerPattern(), Colour: item.ColourBlack()},
		{Type: block.HalfHorizontalBannerPattern(), Colour: item.ColourLightGrey()},
		{Type: block.CircleBannerPattern(), Colour: item.ColourLightGrey()},
		{Type: block.BorderBannerPattern(), Colour: item.ColourBlack()},
	}}, 1)
}

func (b *illagerState) afterAiStep(m *Mob) {
	if b.dead || !b.canPickupLoot || !hostileRaidMob(b.kind) {
		return
	}
	// Pillager.pickUpItem: a raider that may pick up loot takes the
	// banners lying near, which make it captain of its wave.
	if mobGriefingDisabled(m.tx) {
		return
	}
	box := m.BBox().GrowVec3(mgl64.Vec3{1, 0, 1})
	for e := range m.tx.EntitiesOfTypesWithin(box.Grow(1), itemEntityTypes) {
		if stack, ok := pickableItem(e); ok && ominousBanner(stack) && e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
			raiderPickUpItem(m, e)
		}
	}
}

func (b *illagerState) removeWhenFarAway(m *Mob, distSqr float64) bool {
	return !hostileRaidMob(b.kind) || raiderRemoveWhenFarAway(m, &b.raiderState, distSqr)
}

// requiresCustomPersistence ports Raider.requiresCustomPersistence: a
// raider in a raid stays.
func (b *illagerState) requiresCustomPersistence(m *Mob) bool {
	return hostileRaidMob(b.kind) && m.tx.Raids().ForRaider(m.Self) != nil
}

func raidDamageAttacker(src world.DamageSource) world.Entity {
	switch source := src.(type) {
	case AttackDamageSource:
		return source.Attacker
	case SpearDamageSource:
		return source.Attacker
	case MaceSmashDamageSource:
		return source.Attacker
	case ProjectileDamageSource:
		return source.Owner
	case WindChargeDamageSource:
		return source.Owner
	case *AttackDamageSource:
		if source != nil {
			return source.Attacker
		}
	case *SpearDamageSource:
		if source != nil {
			return source.Attacker
		}
	case *MaceSmashDamageSource:
		if source != nil {
			return source.Attacker
		}
	case *ProjectileDamageSource:
		if source != nil {
			return source.Owner
		}
	}
	return nil
}
