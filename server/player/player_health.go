package player

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// combatState is the combat memory of the player.
type combatState struct {
	absorptionHealth float64
	// attackStrengthTicks counts the ticks since the player last attacked,
	// punched the air or came to hold another item in its main hand, as
	// Java's Player.attackStrengthTicker (tickAttackStrength), and
	// lastMainHand is that item, by name and meta.
	attackStrengthTicks int
	lastMainHand        struct {
		name  string
		meta  int16
		slot  uint32
		ver   uint64
		valid bool
	}
	lastDamage      float64
	immuneUntilTick int64
	// The combat memory of the LivingEntity: the living entity that last
	// hurt the player, the damage it last took and the living entity it
	// last hurt, with the game ticks they happened at.
	lastHurtBy, lastHurtMob         *world.EntityHandle
	lastHurtByTick, lastHurtMobTick int64
	lastDamageSource                world.DamageSource
	lastDamageTick                  int64
}

// Health returns the current health of the player. It will always be lower than Player.MaxHealth().
func (p *Player) Health() float64 {
	return p.health.Health()
}

// MaxHealth returns the maximum amount of health that a player may have. The MaxHealth will always be higher
// than Player.Health().
func (p *Player) MaxHealth() float64 {
	return p.health.MaxHealth()
}

// SetMaxHealth sets the maximum health of the player. If the current health of the player is higher than the
// new maximum health, the health is set to the new maximum.
// SetMaxHealth panics if the max health passed is 0 or lower.
func (p *Player) SetMaxHealth(health float64) {
	p.health.SetMaxHealth(health)
	p.client().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
}

// addHealth adds health to the player's current health.
func (p *Player) addHealth(health float64) {
	p.health.AddHealth(health)
	p.client().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
}

// Heal heals the entity for a given amount of health. The source passed
// represents the cause of the healing, for example entity.FoodHealingSource if
// the entity healed by having a full food bar. If the health added to the
// original health exceeds the entity's max health, Heal will not add the full
// amount. If the health passed is negative, Heal will not do anything.
// Heal returns the amount of health regenerated.
func (p *Player) Heal(health float64, source world.HealingSource) float64 {
	if !finiteFloat(health) || p.Dead() || health < 0 || !p.GameMode().AllowsTakingDamage() {
		return 0
	}
	// Only handlers and listeners need an addressable amount.
	if _, _, listening := hasPlayerEventListeners[HealEvent](p); listening || !p.hasNopHandler() {
		amount := health
		if !p.dispatchHealEvent(&amount, source) {
			return 0
		}
		health = amount
	}
	oldHealth := p.Health()
	p.addHealth(health)
	return p.Health() - oldHealth
}

// Hurt hurts the player for a given amount of damage. The source passed
// represents the cause of the damage, for example entity.AttackDamageSource if
// the player is attacked by another entity. If the final damage exceeds the
// health that the player currently has, the player is killed and will have to
// respawn.
// If the damage passed is negative, Hurt will not do anything. Hurt returns the
// final damage dealt to the Player and if the Player was vulnerable to this
// kind of damage.
func (p *Player) Hurt(dmg float64, src world.DamageSource) (float64, bool) {
	if !finiteFloat(dmg) || p.isInvulnerableTo(dmg, src) {
		return 0, false
	}
	totalDamage := p.FinalDamageFrom(dmg, src)
	if holding, using := p.Blocking(); holding && using {
		if p.tryShieldBlock(dmg, totalDamage, src) {
			return 0, false
		}
	}
	remaining, immune, hurt := p.damageAfterImmunity(totalDamage)
	if !hurt {
		return 0, false
	}

	// Delay the escaping event arguments until immunity has accepted the hit.
	damageLeft, immunity := remaining, time.Second/2
	if !p.dispatchHurtEvent(&damageLeft, immune, &immunity, src) {
		return 0, false
	}
	p.ReleaseShoulderParrots()
	if immune {
		p.lastDamage = totalDamage
	} else {
		p.setAttackImmunity(immunity, totalDamage)
	}
	p.setLastHurtBy(src)

	damageLeft = p.getDamageAfterAbsorb(damageLeft)
	if p.checkTotemDeathProtection(src, damageLeft) {
		return totalDamage, true
	}

	p.addHealth(-damageLeft)
	if damageLeft > 0 {
		p.emitGameEvent(world.GameEventEntityDamage, p.Position(), nil)
	}
	if src.ReducedByArmour() {
		p.hurtArmor(dmg, src)
	}
	p.showHurt(src)

	p.Wake()
	entity.TriggerHurtEffects(p.tx, p, p.Effects())

	if p.Dead() {
		p.kill(src)
	}
	return totalDamage, true
}

func bypassesInvulnerability(src world.DamageSource) bool {
	if _, ok := src.(entity.VoidDamageSource); ok {
		return true
	}
	b, ok := src.(interface{ BypassesInvulnerability() bool })
	return ok && b.BypassesInvulnerability()
}

// isInvulnerableTo returns true if a hit of dmg damage by src does not hurt the player (Player.isInvulnerableTo
// and LivingEntity.hurtServer): the game rules of fire, drowning, fall and freezing damage, Fire Resistance
// and Frost Walker, and a player that is dead, cannot take damage, or is hit for less than 0.
func (p *Player) isInvulnerableTo(dmg float64, src world.DamageSource) bool {
	if bypassesInvulnerability(src) {
		return p.Dead() || dmg < 0
	}
	w := p.tx.World()
	if !w.GameRuleBool("pvp") {
		if attacker, ok := entity.DamageSourceKiller(src).(*Player); ok && attacker.H() != p.H() {
			return true
		}
	}
	if !w.GameRuleBool("fire_damage") && src.Fire() {
		return true
	}
	if !w.GameRuleBool("drowning_damage") {
		if _, ok := src.(entity.DrowningDamageSource); ok {
			return true
		}
	}
	// Player.isInvulnerableTo: the is_fall and is_freezing damage types.
	switch src.(type) {
	case entity.FallDamageSource, block.StalagmiteDamageSource:
		if !w.GameRuleBool("fall_damage") {
			return true
		}
	case entity.FreezeDamageSource, effect.FreezingDamageSource:
		if !w.GameRuleBool("freeze_damage") {
			return true
		}
	}
	_, fireResistant := p.Effect(effect.FireResistance)
	return p.frostWalkerProtectsFrom(src) || (fireResistant && src.Fire()) || p.Dead() || !p.GameMode().AllowsTakingDamage() || dmg < 0
}

// damageAfterImmunity returns the damage of a hit of totalDamage that is left while the player is immune from
// an earlier hit (LivingEntity.invulnerableTime): the part over the damage of that hit. immune is true while the
// player is immune, and hurt is false if nothing is left.
func (p *Player) damageAfterImmunity(totalDamage float64) (damageLeft float64, immune, hurt bool) {
	damageLeft = totalDamage
	immune = p.tx.CurrentTick() < p.immuneUntilTick
	if immune {
		if damageLeft -= p.lastDamage; damageLeft <= 0 {
			return 0, immune, false
		}
	}
	return damageLeft, immune, true
}

// setLastHurtBy remembers the source of the last hit, and the living entity that made it, with the tick
// (LivingEntity.setLastHurtByMob).
func (p *Player) setLastHurtBy(src world.DamageSource) {
	p.lastDamageSource, p.lastDamageTick = src, p.tx.CurrentTick()
	if attacker, ok := entity.DamageAttacker(src).(entity.Living); ok {
		p.lastHurtBy, p.lastHurtByTick = attacker.H(), p.tx.CurrentTick()
	}
}

// getDamageAfterAbsorb takes damageLeft from the absorption of the player first and returns what is left of it
// (LivingEntity.getDamageAfterAbsorb), removing the Absorption effect when it is used up.
func (p *Player) getDamageAfterAbsorb(damageLeft float64) float64 {
	if a := p.Absorption(); a > 0 {
		remaining := a - damageLeft
		p.SetAbsorption(remaining)
		damageLeft = max(0, damageLeft-a)
		if _, exists := p.Effect(effect.Absorption); exists && remaining <= 0 {
			p.RemoveEffect(effect.Absorption)
		}
	}
	return damageLeft
}

// checkTotemDeathProtection spends a Totem of Undying, from the off hand first, if damageLeft would kill the
// player, and returns true if it did (LivingEntity.checkTotemDeathProtection).
func (p *Player) checkTotemDeathProtection(src world.DamageSource, damageLeft float64) bool {
	if p.Health()-damageLeft <= mgl64.Epsilon && !src.IgnoreTotem() {
		hand, offHand := p.HeldItems()
		if _, ok := offHand.Item().(item.Totem); ok {
			p.applyTotemEffects()
			p.SetHeldItems(hand, offHand.Grow(-1))
			return true
		} else if _, ok := hand.Item().(item.Totem); ok {
			p.applyTotemEffects()
			p.SetHeldItems(hand.Grow(-1), offHand)
			return true
		}
	}
	return false
}

// hurtArmor tires the player and wears its armour by a hit of dmg of src, which armour reduces
// (LivingEntity.hurtArmor), then hurts the entity that hit it back with the Thorns of its armour.
func (p *Player) hurtArmor(dmg float64, src world.DamageSource) {
	p.Exhaust(0.1)
	p.Armour().Damage(dmg, src.Fire(), p.damageItem)

	var origin world.Entity
	switch s := src.(type) {
	case entity.AttackDamageSource:
		origin = s.Attacker
	case entity.SpearDamageSource:
		origin = s.Attacker
	case entity.MaceSmashDamageSource:
		origin = s.Attacker
	case entity.ProjectileDamageSource:
		origin = s.Owner
	case entity.WindChargeDamageSource:
		origin = s.Owner
	}
	if l, ok := origin.(entity.Living); ok {
		if thornsDmg := p.Armour().ThornsDamage(p.damageItem); thornsDmg > 0 {
			l.Hurt(thornsDmg, enchantment.ThornsDamageSource{Owner: p})
		}
	}
}

// showHurt shows the viewers that the player was hurt, and plays the sound of fire or drowning for a hit of
// either.
func (p *Player) showHurt(src world.DamageSource) {
	pos := p.Position()
	p.broadcastAction(entity.HurtAction{})
	if src.Fire() {
		p.tx.PlaySound(pos, sound.Burning{})
	} else if _, ok := src.(entity.DrowningDamageSource); ok {
		p.tx.PlaySound(pos, sound.Drowning{})
	}
}

// LastHurtByMob returns the living entity that hurt the player in the last
// 100 ticks and the game tick it last did, as LivingEntity.getLastHurtByMob
// and getLastHurtByMobTimestamp.
func (p *Player) LastHurtByMob() (world.Entity, int64) {
	if p.lastHurtBy == nil {
		return nil, p.lastHurtByTick
	}
	if p.tx.CurrentTick()-p.lastHurtByTick > 100 {
		p.lastHurtBy = nil
		return nil, p.lastHurtByTick
	}
	e, ok := p.lastHurtBy.Entity(p.tx)
	if !ok {
		p.lastHurtBy = nil
		return nil, p.lastHurtByTick
	}
	return e, p.lastHurtByTick
}

// LastHurtMob returns the living entity the player last hurt and the game
// tick it did, as LivingEntity.getLastHurtMob.
func (p *Player) LastHurtMob() (world.Entity, int64) {
	if p.lastHurtMob == nil {
		return nil, p.lastHurtMobTick
	}
	e, ok := p.lastHurtMob.Entity(p.tx)
	if !ok {
		p.lastHurtMob = nil
		return nil, p.lastHurtMobTick
	}
	return e, p.lastHurtMobTick
}

// SetLastHurtMob records the entity the player hurt, as
// LivingEntity.setLastHurtMob.
func (p *Player) SetLastHurtMob(e world.Entity) {
	p.lastHurtMob, p.lastHurtMobTick = nil, p.tx.CurrentTick()
	if _, ok := e.(entity.Living); ok {
		p.lastHurtMob = e.H()
	}
}

// LastDamageSource returns the damage the player took last if it took it
// within the ticks passed, as LivingEntity.getLastDamageSource.
func (p *Player) LastDamageSource(timeout int64) world.DamageSource {
	if p.tx.CurrentTick()-p.lastDamageTick > timeout {
		p.lastDamageSource = nil
		return nil
	}
	return p.lastDamageSource
}

// clearCombatMemory releases cached damage source and attacker handles.
func (p *Player) clearCombatMemory() {
	p.lastDamageSource = nil
	p.lastHurtBy = nil
	p.lastHurtMob = nil
	p.immuneUntilTick, p.lastDamage = 0, 0
}

// expireCombatMemory drops expired combat handles so closed entities are not retained.
func (p *Player) expireCombatMemory(current int64) {
	if p.lastHurtBy != nil && current-p.lastHurtByTick > 100 {
		p.lastHurtBy = nil
	}
	if p.lastDamageSource != nil && current-p.lastDamageTick > 100 {
		p.lastDamageSource = nil
	}
}

// applyTotemEffects is an unexported function that is used to handle totem effects.
func (p *Player) applyTotemEffects() {
	p.addHealth(2 - p.Health())

	for _, e := range p.Effects() {
		p.RemoveEffect(e.Type())
	}

	p.AddEffect(effect.New(effect.Regeneration, 2, time.Second*40))
	p.AddEffect(effect.New(effect.FireResistance, 1, time.Second*40))
	p.AddEffect(effect.New(effect.Absorption, 2, time.Second*5))

	p.tx.PlaySound(p.Position(), sound.Totem{})

	p.broadcastAction(entity.TotemUseAction{})
}

// FinalDamageFrom resolves the final damage received by the player if it is attacked by the source passed
// with the damage passed. FinalDamageFrom takes into account things such as the armour worn and the
// enchantments on the individual pieces.
// The damage returned will be at the least 0.
func (p *Player) FinalDamageFrom(dmg float64, src world.DamageSource) float64 {
	if !finiteFloat(dmg) {
		return 0
	}
	dmg = max(dmg, 0)

	dmg -= p.Armour().DamageReduction(dmg, src)
	if res, ok := p.Effect(effect.Resistance); ok {
		dmg *= effect.Resistance.Multiplier(src, res.Level())
	}
	return dmg
}

// Explode ...
func (p *Player) Explode(src world.ExplosionSource, impact float64) {
	if !finiteFloat(impact) || impact < 0 {
		return
	}
	p.Hurt(math.Floor((impact*impact+impact)*3.5*src.Size()*2+1), entity.ExplosionDamageSource{Source: src})
	if p.Dead() || p.GameMode() == world.GameModeSpectator || (p.GameMode().AllowsFlying() && p.Flying()) {
		return
	}
	impulse := entity.ExplosionImpulse(p, src, impact).Mul(1 - p.Armour().KnockBackResistance())
	if !finiteVec3(impulse) {
		return
	}
	const maxImpulse = 64.0
	if l := impulse.Len(); l > maxImpulse {
		impulse = impulse.Mul(maxImpulse / l)
	}
	velocity := p.Velocity().Add(impulse)
	if !finiteVec3(velocity) {
		return
	}
	p.data.Vel = velocity
	p.SetVelocity(velocity)
}

// Prick ...
func (p *Player) Prick(pos cube.Pos) {
	p.Hurt(0.5, block.DamageSource{Block: p.tx.Block(pos)})
}

// SetAbsorption sets the absorption health of a player. This extra health shows as golden hearts and do not
// actually increase the maximum health. Once the hearts are lost, they will not regenerate.
// Nothing happens if a negative number is passed.
func (p *Player) SetAbsorption(health float64) {
	if !finiteFloat(health) {
		return
	}
	p.absorptionHealth = max(health, 0)
	p.client().SendHealth(p.Health(), p.MaxHealth(), p.absorptionHealth)
}

// Absorption returns the absorption health that the player has.
func (p *Player) Absorption() float64 {
	return p.absorptionHealth
}

// KnockBack knocks the player back with a given force and height. A source is passed which indicates the
// source of the velocity, typically the position of an attacking entity. The source is used to calculate the
// direction which the entity should be knocked back in.
func (p *Player) KnockBack(src mgl64.Vec3, force, height float64) {
	if !finiteVec3(src) || !finiteFloat(force) || !finiteFloat(height) || p.Dead() || !p.GameMode().AllowsTakingDamage() {
		return
	}
	p.knockBack(src, force, height)
}

// knockBack is an unexported function that is used to knock the player back. This function does not check if the player
// can take damage or not.
func (p *Player) knockBack(src mgl64.Vec3, force, height float64) {
	velocity := p.Position().Sub(src)
	velocity[1] = 0

	if velocity.Len() != 0 {
		velocity = velocity.Normalize().Mul(force)
	}
	velocity[1] = height

	p.SetVelocity(velocity.Mul(1 - p.Armour().KnockBackResistance()))
}

// setAttackImmunity sets the duration the player is immune to entity attacks.
func (p *Player) setAttackImmunity(d time.Duration, dmg float64) {
	ticks := max(0, int64(d/(time.Second/20)))
	p.immuneUntilTick = p.tx.CurrentTick() + ticks
	p.lastDamage = dmg
}
