package entity

import (
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func (m *oceanMob) Health() float64 { return m.state.health.Health() }

func (m *oceanMob) MaxHealth() float64 { return m.state.health.MaxHealth() }

func (m *oceanMob) SetMaxHealth(h float64) { m.state.health.SetMaxHealth(h) }

func (m *oceanMob) Dead() bool { return m.state.dead || m.Health() <= 0 }

func (m *oceanMob) Hurt(d float64, src world.DamageSource) (float64, bool) {
	b := m.state
	if m.Dead() || d < 0 || (src.Fire() && m.hasEffect(effect.FireResistance)) {
		return 0, false
	}
	if g, ok := m.Behaviour().(interface {
		guardianThorns(world.Entity, world.DamageSource)
	}); ok {
		g.guardianThorns(m, src)
	}
	d, ok := b.ai.DamageCooldown(m.tx, d)
	if !ok {
		return 0, false
	}
	d = damageAfterBodyArmour(d, src, m.BodyArmor())
	if res, ok := b.effects.Effect(effect.Resistance); ok {
		d *= effect.Resistance.Multiplier(src, res.Level())
	}
	b.health.AddHealth(-d)
	b.ai.Hurt(src)
	m.viewAction(HurtAction{})
	onMobHurt(m.tx, m)
	if m.Dead() {
		m.die(src)
	}
	return d, true
}

func (m *oceanMob) Heal(h float64, _ world.HealingSource) float64 {
	if m.Dead() || h <= 0 {
		return 0
	}
	old := m.Health()
	m.state.health.AddHealth(h)
	return m.Health() - old
}

func (m *oceanMob) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBackResisted(m, src, force, height, m.state.knockbackResistance)
}

func (m *oceanMob) AddEffect(e effect.Effect) {
	if e.Type() == effect.Poison && m.nautilusState() != nil {
		return
	}
	m.state.effects.Add(e, m)
}

func (m *oceanMob) RemoveEffect(t effect.Type) { m.state.effects.Remove(t, m) }

func (m *oceanMob) Effects() []effect.Effect { return m.state.effects.Effects() }

func (m *oceanMob) Speed() float64 { return m.state.speed }

func (m *oceanMob) SetSpeed(v float64) { m.state.speed = v }

func (m *oceanMob) FollowRange() float64 { return m.state.followRange }

func (m *oceanMob) KnockbackResistance() float64 { return m.state.knockbackResistance }

func (m *oceanMob) hasEffect(t effect.Type) bool { _, ok := m.state.effects.Effect(t); return ok }

func (m *oceanMob) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(m.tx, m, a)
}

func (m *oceanMob) die(src world.DamageSource) {
	b := m.state
	if b.dead {
		return
	}
	b.dead = true
	m.viewAction(DeathAction{})
	dropAllDeathLoot(m.tx, m, src)
	_ = m.CloseIn(m.tx)
}

func (m *oceanMob) dropCustomDeathLoot(killedByPlayer bool, looting int) {
	if m.state.gear != nil {
		dropEquipmentOnDeath(m.tx, m, m.state, killedByPlayer, looting)
	}
	if b := m.nautilusState(); b != nil {
		m.dropEquipment("body", m.BodyArmor(), killedByPlayer, looting)
		if b.saddle {
			m.dropEquipment("saddle", item.NewStack(item.Saddle{}, 1), killedByPlayer, looting)
		}
	}
}

// experienceEquipment counts worn items eligible for an experience reward.
func (m *oceanMob) experienceEquipment() int {
	n := 0
	if b := m.state; b.gear != nil {
		for slot := range equipmentSlots {
			if !b.gear[slot].Empty() && b.dropChance(slot) <= 1 {
				n++
			}
		}
	}
	return n
}

func (m *oceanMob) BreathesUnderwater() bool { return true }

func (m *oceanMob) Age() int { return m.state.age }

func (m *oceanMob) SetAge(age int) { m.state.age = age }

func (m *oceanMob) Baby() bool { b := m.state; return b.baby || b.age < 0 }

func (m *oceanMob) AirSupply() int { return m.state.air }

func (m *oceanMob) SetAirSupply(v int) { m.state.air = v }

func (m *oceanMob) HeldItems() (item.Stack, item.Stack) {
	return m.state.stack(slotMainhand), m.state.stack(slotOffhand)
}

func (m *oceanMob) SetHeldItems(main, off item.Stack) {
	m.state.setStack(slotMainhand, main)
	m.state.setStack(slotOffhand, off)
	viewEquipment(m.tx, m)
}

func (m *oceanMob) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	b := m.state
	return b.stack(slotHead), b.stack(slotChest), b.stack(slotLegs), b.stack(slotFeet)
}

func (m *oceanMob) CanBeHitByPiercingWeapon(attacker world.Entity) bool {
	return !m.Dead() && attacker != nil && attacker.H() != m.H()
}

func (m *oceanMob) Variant() string {
	if m.state.warm {
		return "warm"
	}
	return "temperate"
}

func (m *oceanMob) SetVariant(variant string) { m.state.warm = oceanVariant(variant) == "warm" }

// Preserve the public methods previously promoted on all ocean mobs. Only
// guardians have an active beam and only nautili can be saddled or ridden.
func (*oceanMob) FinalizeSpawn(string, *vanilla.Random) {}

func (*oceanMob) Moving() bool { return false }

func (*oceanMob) BeamTargetHandle() *world.EntityHandle { return nil }

func (*oceanMob) BeamTarget() world.Entity { return nil }

func (*oceanMob) BeamTicks() int { return 0 }

func (m *oceanMob) ArmorShearingSound() world.Sound {
	return sound.Custom{Name: "item.armor.unequip_nautilus", Volume: 1, Pitch: 1}
}

func (m *oceanMob) Dismount(tx *world.Tx, passenger world.Entity) {
	if passenger == nil {
		return
	}
	if b := m.nautilusState(); b != nil && b.rider == passenger.H() {
		b.rider = nil
	}
	if r, ok := passenger.(Rider); ok && r.Riding() == m.H() {
		r.SetRiding(nil)
		m.viewLink(tx, passenger.H(), false)
	}
}

func (m *oceanMob) viewLink(tx *world.Tx, rider *world.EntityHandle, mounted bool) {
	viewers := tx.Viewers(m.Position())
	for _, v := range viewers {
		if lv, ok := v.(interface {
			ViewEntityLinkType(*world.EntityHandle, *world.EntityHandle, LinkType, bool)
		}); ok {
			lv.ViewEntityLinkType(m.H(), rider, LinkRider, mounted)
		}
	}
	tx.ReleaseViewers(viewers)
}

func (m *oceanMob) Tame(user world.Entity) {
	b := m.state
	if n := m.nautilusState(); n != nil {
		n.tamed = true
	}
	b.health.SetMaxHealth(30)
	tx := m.tx
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.nautilus.eat", Volume: 1, Pitch: 1})
}

var _ Living = (*oceanMob)(nil)
var _ PiercingWeaponTarget = (*oceanMob)(nil)
