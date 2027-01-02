package player

import (
	"time"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// AttackEntity uses the item held in the main hand of the player to attack the entity passed, provided it is
// within range of the player.
// The damage dealt to the entity will depend on the item held by the player and any effects the player may
// have.
// If the player cannot reach the target or a dragon part along the look ray, the method returns immediately.
//
// It follows Player.attack: cannotAttack, then the event and the swing, the damage the item and the effects
// make of the hit, the hurt, and what the hit leaves behind (the item, the sound, the sweep, the effects shown
// and the knock-back).
func (p *Player) AttackEntity(e world.Entity) bool {
	ac, end := p.beginAction()
	defer end()
	held, _ := p.HeldItems()
	_, piercing := held.Item().(item.PiercingWeapon)
	if p.cannotAttack(ac, e, piercing) {
		return false
	}
	living, isLiving := e.(entity.Living)

	strength := p.attackStrength()
	var (
		force, height = 0.45, 0.3608
		critical      = p.canCriticalAttack(strength)
	)

	if piercing, ok := held.Item().(item.PiercingWeapon); ok {
		return p.attackPiercingWeapon(piercing.PiercingWeaponInfo())
	}
	if k, ok := held.Enchantment(enchantment.Knockback); ok {
		inc := enchantment.Knockback.Force(k.Level())
		force += inc
	}
	sprintHit := p.Sprinting() && strength > 0.9
	if sprintHit {
		force += 0.5
	}

	destructible, isDestructible := e.(entity.Destructible)
	attackable, isAttackable := e.(entity.Attackable)

	if !p.dispatchAttackEntityEvent(e, &force, &height, &critical) {
		return false
	}
	if !isLiving && !isDestructible && !isAttackable {
		p.SwingArm()
		return false
	}

	p.SwingArm()
	strength = p.takeAttackStrength()

	i, left := p.HeldItems()
	if isAttackable {
		attackable.Attack(p, p.tx)
	}
	if !isLiving {
		return p.attackNonLiving(i, left, destructible, isAttackable)
	}

	smash := p.maceSmash(i)
	dmg, base := p.attackDamage(i, living, smash, critical, strength)
	if dmg <= 0 {
		p.tx.PlaySound(entity.EyePosition(e), sound.Attack{Damage: false})
		return true
	}
	n, vulnerable := living.Hurt(dmg, p.createAttackSource(smash))
	if vulnerable {
		p.SetLastHurtMob(e)
	}
	i, left = p.HeldItems()

	p.tx.PlaySound(entity.EyePosition(e), sound.Attack{Damage: !mgl64.FloatEqual(n, 0)})
	if smash.ready && vulnerable {
		p.maceHurtEnemy(e, smash)
	}
	if !vulnerable {
		return true
	}
	p.itemHurtEnemy(i, left)
	p.sweepAttack(e, i, base, strength, critical)
	p.Exhaust(0.1)
	if sprintHit {
		vel := p.Velocity()
		p.SetVelocity(mgl64.Vec3{vel[0] * 0.6, vel[1], vel[2] * 0.6})
		p.StopSprinting()
	}
	if living.H().Closed() {
		// Hurt may synchronously kill and remove the mob. Its viewers no
		// longer have a runtime ID for subsequent hit effects or metadata.
		return true
	}
	p.attackVisualEffects(living, critical)

	living.KnockBack(p.Position(), force, height)
	p.postAttackEffects(i, living)
	return true
}

// cannotAttack returns true if the player may not attack e (Player.cannotAttack): the target, or a dragon part
// along the look ray, is out of reach, it is a player while pvp is off, it is dead, or the anti-cheat refuses the
// attack. A piercing weapon does not need the target to be in reach.
func (p *Player) cannotAttack(ac *acState, e world.Entity, piercing bool) bool {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return true
	}
	reach := 8.0
	if p.GameMode().CreativeInventory() || piercing {
		reach = 14
	}
	if target, ok := e.(interface {
		PartHitFrom(mgl64.Vec3, mgl64.Vec3, float64) (string, mgl64.Vec3, bool)
	}); ok {
		_, hitPos, hit := target.PartHitFrom(entity.EyePosition(p), p.Rotation().Vec3(), reach)
		if !hit || (!piercing && !p.canReachEntity(ac, e, &hitPos)) {
			return true
		}
	} else if !piercing && !p.canReachEntity(ac, e, nil) {
		return true
	}
	if _, isPlayer := e.(*Player); isPlayer && !p.tx.World().GameRuleBool("pvp") {
		return true
	}

	if living, isLiving := e.(entity.Living); isLiving && living.Dead() {
		return true
	}
	return p.refuseAttack(ac, e)
}

// canCriticalAttack returns true if a hit of the player is critical (Player.canCriticalAttack): it is falling,
// not on the ground, on a climbable block or in water, neither sprinting nor flying, has neither Slow Falling
// nor Blindness, and is charged past 0.9 attack strength.
func (p *Player) canCriticalAttack(strength float64) bool {
	_, slowFalling := p.Effect(effect.SlowFalling)
	_, blind := p.Effect(effect.Blindness)
	return strength > 0.9 && !p.OnGround() && !p.onClimbable() && !p.touchingWater() && !p.Sprinting() && !p.Flying() && p.FallDistance() > 0 && !slowFalling && !blind
}

// attackNonLiving finishes an attack of a target that is not a living entity, after it was told of it: a
// target that can only be attacked is done with, and a destructible one is destroyed. The item i of the main
// hand, with the one in the off hand, takes the damage of an attack when the target took the hit.
func (p *Player) attackNonLiving(i, left item.Stack, destructible entity.Destructible, isAttackable bool) bool {
	if isAttackable && destructible == nil {
		p.itemHurtEnemy(i, left)
		p.Exhaust(0.1)
		return true
	}

	src := world.DamageSource(entity.AttackDamageSource{Attacker: p})
	if !destructible.Destroy(p.tx, src, p) {
		return false
	}
	p.itemHurtEnemy(i, left)
	p.Exhaust(0.1)
	return true
}

// itemHurtEnemy damages the item i of the main hand by what an attack costs it (ItemStack.hurtEnemy), if it
// has a durability. left is the item of the off hand.
func (p *Player) itemHurtEnemy(i, left item.Stack) {
	if durable, ok := i.Item().(item.Durable); ok {
		p.SetHeldItems(p.damageItem(i, durable.DurabilityInfo().AttackDurability), left)
	}
}

// maceSmash is what the fall of the player makes of a hit with a mace (MaceItem.canSmashAttack and
// getAttackDamageBonus).
type maceSmash struct {
	// ready is true if the hit smashes: the player holds a mace, has fallen far enough, is not gliding, and
	// the fall adds damage.
	ready bool
	// bonus is the damage the smash adds, with Density.
	bonus float64
	// fallDistance is how far the player has fallen.
	fallDistance float64
	// breachLevel and windLevel are the levels of Breach and Wind Burst on the mace.
	breachLevel, windLevel int
}

// maceSmash returns the smash of a hit with the item i of the main hand.
func (p *Player) maceSmash(i item.Stack) (s maceSmash) {
	s.fallDistance = p.FallDistance()
	mace, ok := i.Item().(item.Mace)
	if !ok {
		return s
	}
	if b, ok := i.Enchantment(enchantment.Breach); ok {
		s.breachLevel = b.Level()
	}
	if w, ok := i.Enchantment(enchantment.WindBurst); ok {
		s.windLevel = w.Level()
	}
	effective := mace.EffectiveFallDistance(s.fallDistance)
	// MaceItem.canSmashAttack: falling more than 1.5 blocks, not gliding.
	if effective > mace.SmashThreshold() && !p.Gliding() {
		smashDistance := effective
		s.bonus = mace.SmashBonus(smashDistance)
		if dens, ok := i.Enchantment(enchantment.Density); ok {
			s.bonus += enchantment.Density.AdditionalDamage(dens.Level(), smashDistance)
		}
		if s.bonus > 0 {
			s.ready = true
		}
	}
	return s
}

// attackDamage returns the damage of a hit of living with the item i of the main hand (Player.attack):
// the damage of the item, the smash, flat Strength and Weakness bonuses (clamped at 0), scaled by the
// attack cooldown strength, then the enchantments and bonuses against the mob scaled by strength, and a
// critical hit's half more. base is the unscaled damage before the enchantments, as the sweep scales it.
func (p *Player) attackDamage(i item.Stack, living entity.Living, smash maceSmash, critical bool, strength float64) (dmg, base float64) {
	dmg = i.AttackDamage()
	if smash.ready {
		dmg += smash.bonus
	}
	if eff, ok := p.Effect(effect.Strength); ok {
		dmg += 3 * float64(eff.Level())
	}
	if eff, ok := p.Effect(effect.Weakness); ok {
		dmg -= 4 * float64(eff.Level())
	}
	dmg = max(dmg, 0)
	base = dmg
	dmg *= 0.2 + strength*strength*0.8
	if critical {
		dmg *= 1.5
	}

	enchantBonus := 0.0
	if s, ok := i.Enchantment(enchantment.Sharpness); ok {
		enchantBonus += enchantment.Sharpness.Addend(s.Level())
		p.magicCrit(living)
	}
	target := living.H().Type().EncodeEntity()
	enchantBonus += mobDamageBonus(i, target)
	if imp, ok := i.Enchantment(enchantment.Impaling); ok {
		if bonus := enchantment.Impaling.Damage(imp.Level(), living, p.tx); bonus > 0 {
			enchantBonus += bonus
		}
	}
	dmg += enchantBonus * strength
	return dmg, base
}

// createAttackSource returns the damage source of a hit with the smash passed (ItemStack.getDamageSource): a
// smash with Breach ignores part of the armour.
func (p *Player) createAttackSource(smash maceSmash) world.DamageSource {
	src := world.DamageSource(entity.AttackDamageSource{Attacker: p})
	if smash.ready && smash.breachLevel > 0 {
		if armourMultiplier := enchantment.Breach.ArmourMultiplier(smash.breachLevel); armourMultiplier != 1 {
			src = world.DamageSource(entity.MaceSmashDamageSource{AttackDamageSource: entity.AttackDamageSource{Attacker: p}, ArmourMultiplier: armourMultiplier})
		}
	}
	return src
}

// maceHurtEnemy applies a smash that hurt e (MaceItem.hurtEnemy): the attacker stops falling and the entities
// around its target are thrown away, then Wind Burst launches the attacker back up before
// MaceItem.postHurtEnemy resets its fall.
func (p *Player) maceHurtEnemy(e world.Entity, smash maceSmash) {
	velocity := p.Velocity()
	velocity[1] = float64(float32(.01))
	p.SetVelocity(velocity)
	entity.MaceSmashKnockback(p.tx, p, e, smash.fallDistance)
	onGround := false
	if g, ok := e.(interface{ OnGround() bool }); ok {
		onGround = g.OnGround()
	}
	soundName := "item.mace.smash_air"
	if onGround {
		if smash.fallDistance > 5 {
			soundName = "item.mace.smash_ground_heavy"
		} else {
			soundName = "item.mace.smash_ground"
		}
		p.tx.AddParticle(e.Position(), particle.MaceSmash{Power: 750})
	}
	p.tx.PlaySound(e.Position(), sound.Custom{Name: soundName, Volume: 1, Pitch: 1})
	if smash.windLevel > 0 {
		entity.WindBurst(p.tx, p, smash.windLevel)
	}
	p.ResetFallDistance()
}

// magicCrit shows the enchanted hit on living (Player.magicCrit).
func (p *Player) magicCrit(living entity.Living) {
	world.BroadcastEntityAction(p.tx, living, entity.EnchantedHitAction{})
}

// attackVisualEffects shows the others what a hit of living leaves to see (Player.attackVisualEffects): a
// critical hit's stars.
func (p *Player) attackVisualEffects(living entity.Living, critical bool) {
	if critical {
		world.BroadcastEntityAction(p.tx, living, entity.CriticalHitAction{})
	}
}

// SwingArm makes the player swing its arm.
func (p *Player) SwingArm() {
	if p.Dead() {
		return
	}
	duration := time.Millisecond * 300
	if e, ok := p.Effect(effect.Haste); ok {
		duration -= time.Duration(e.Level()) * time.Millisecond * 50
	} else if e, ok = p.Effect(effect.MiningFatigue); ok {
		duration += time.Duration(e.Level()*2) * time.Millisecond * 50
	}
	if duration > p.BlockingDelay() {
		p.SetBlockingDelay(duration)
	}
	p.broadcastAction(entity.SwingArmAction{})
}

// PunchAir makes the player punch the air and plays the sound for attacking with no damage.
// When holding a piercing weapon such as a spear, it performs the weapon's piercing stab instead.
func (p *Player) PunchAir() {
	if p.Dead() {
		return
	}
	if !p.dispatchPunchAirEvent() {
		return
	}
	held, _ := p.HeldItems()
	if piercing, ok := held.Item().(item.PiercingWeapon); ok {
		if p.Dead() || !p.GameMode().AllowsInteraction() {
			return
		}
		// ServerGamePacketListenerImpl.handlePunch restarts the attack strength.
		p.attackStrengthTicks = 0
		p.attackPiercingWeapon(piercing.PiercingWeaponInfo())
		return
	}
	p.SwingArm()
	// ServerGamePacketListenerImpl.handlePunch restarts the attack strength.
	p.attackStrengthTicks = 0
	p.tx.PlaySound(p.Position(), sound.Attack{})
}
