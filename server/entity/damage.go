package entity

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
)

type (
	// AttackDamageSource is used for damage caused by other entities, for
	// example when a player attacks another player.
	AttackDamageSource struct {
		// Attacker holds the attacking entity. The entity may be a player or
		// any other entity.
		Attacker world.Entity
	}

	// SpearDamageSource is used for Java spear kinetic and thrust attacks.
	SpearDamageSource struct {
		AttackDamageSource
	}

	// MaceSmashDamageSource is used for mace smash attacks that scale armour
	// effectiveness based on the Breach enchantment.
	MaceSmashDamageSource struct {
		AttackDamageSource
		ArmourMultiplier float64
	}

	// SonicBoomDamageSource is used for the sonic boom of a warden, which
	// passes through armour and its enchantments.
	SonicBoomDamageSource struct {
		Attacker world.Entity
	}

	// VoidDamageSource is used for damage caused by an entity being in the
	// void.
	VoidDamageSource struct{}

	// SuffocationDamageSource is used for damage caused by an entity
	// suffocating in a block.
	SuffocationDamageSource struct{}

	// DrowningDamageSource is used for damage caused by an entity drowning in
	// water.
	DrowningDamageSource struct{}

	// FallDamageSource is used for damage caused by falling.
	FallDamageSource struct{}

	// GlideDamageSource is used for damage caused by gliding into a block.
	GlideDamageSource struct{}

	// LightningDamageSource is used for damage caused by being struck by
	// lightning.
	LightningDamageSource struct{ BoltUUID string }

	// ProjectileDamageSource is used for damage caused by a projectile.
	ProjectileDamageSource struct {
		// Projectile and Owner are the world.Entity that dealt the damage and
		// the one that fired the projectile respectively.
		Projectile, Owner world.Entity
		// Burning marks incendiary projectiles (such as Blaze small fireballs)
		// that count as both projectile and fire damage.
		Burning bool
	}

	// ExplosionDamageSource is used for damage caused by an explosion.
	ExplosionDamageSource struct {
		// Source is the source of the explosion that dealt the damage.
		Source world.ExplosionSource
	}
	// WindChargeDamageSource is used for damage caused by a wind charge
	// hitting an entity.
	WindChargeDamageSource struct {
		// Projectile and Owner are the wind charge and the entity that shot
		// it, if any.
		Projectile, Owner world.Entity
	}
	// StarvationDamageSource is the damage of an empty food bar, which a vex
	// also takes once its life runs out.
	StarvationDamageSource struct{}
	// GenericDamageSource is damage without a cause of its own, as Java's
	// generic damage type, which a bee that lost its stinger dies of.
	GenericDamageSource struct{}
	// DryOutDamageSource is the damage a dolphin takes drying out on land.
	DryOutDamageSource struct{}
	// OnFireDamageSource is the periodic damage of burning on fire
	// (DamageTypes.ON_FIRE), which bypasses armour unlike walking into a fire block.
	OnFireDamageSource struct{}
	// IndirectMagicDamageSource is magic damage dealt through something,
	// such as the beam of a guardian.
	IndirectMagicDamageSource struct {
		// Projectile is what dealt the damage and Owner the entity
		// responsible for it.
		Projectile, Owner world.Entity
	}
	// SplashPotionDamageSource is the indirect magic damage a splash of water
	// deals to entities that water hurts.
	SplashPotionDamageSource struct {
		// Projectile is the thrown potion and Owner the entity that threw
		// it, if any.
		Projectile, Owner world.Entity
	}
)

func (DryOutDamageSource) ReducedByArmour() bool     { return false }
func (DryOutDamageSource) ReducedByResistance() bool { return true }
func (DryOutDamageSource) Fire() bool                { return false }
func (DryOutDamageSource) IgnoreTotem() bool         { return false }
func (OnFireDamageSource) ReducedByArmour() bool     { return false }
func (OnFireDamageSource) ReducedByResistance() bool { return true }
func (OnFireDamageSource) Fire() bool                { return true }
func (OnFireDamageSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	return e == enchantment.FireProtection
}
func (OnFireDamageSource) IgnoreTotem() bool          { return false }
func (GenericDamageSource) ReducedByArmour() bool     { return false }
func (GenericDamageSource) ReducedByResistance() bool { return true }
func (GenericDamageSource) Fire() bool                { return false }
func (GenericDamageSource) IgnoreTotem() bool         { return false }
func (FallDamageSource) ReducedByArmour() bool        { return false }
func (FallDamageSource) ReducedByResistance() bool    { return true }
func (FallDamageSource) Fire() bool                   { return false }
func (FallDamageSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	return e == enchantment.FeatherFalling
}
func (FallDamageSource) IgnoreTotem() bool              { return false }
func (GlideDamageSource) ReducedByArmour() bool         { return false }
func (GlideDamageSource) ReducedByResistance() bool     { return true }
func (GlideDamageSource) Fire() bool                    { return false }
func (GlideDamageSource) IgnoreTotem() bool             { return false }
func (LightningDamageSource) ReducedByArmour() bool     { return true }
func (LightningDamageSource) ReducedByResistance() bool { return true }
func (LightningDamageSource) Fire() bool                { return false }
func (LightningDamageSource) IgnoreTotem() bool         { return false }
func (AttackDamageSource) ReducedByArmour() bool        { return true }
func (AttackDamageSource) ReducedByResistance() bool    { return true }
func (AttackDamageSource) Fire() bool                   { return false }
func (AttackDamageSource) IgnoreTotem() bool            { return false }

// SourceEntity returns the entity responsible for this direct attack or break.
func (s AttackDamageSource) SourceEntity() world.Entity { return s.Attacker }
func (SonicBoomDamageSource) ReducedByArmour() bool     { return false }
func (SonicBoomDamageSource) ReducedByResistance() bool { return true }
func (SonicBoomDamageSource) Fire() bool                { return false }
func (SonicBoomDamageSource) IgnoreTotem() bool         { return false }

// BypassesEnchantments reports that no enchantment reduces a sonic boom.
func (SonicBoomDamageSource) BypassesEnchantments() bool  { return true }
func (VoidDamageSource) ReducedByResistance() bool        { return false }
func (VoidDamageSource) ReducedByArmour() bool            { return false }
func (VoidDamageSource) Fire() bool                       { return false }
func (VoidDamageSource) IgnoreTotem() bool                { return true }
func (SuffocationDamageSource) ReducedByResistance() bool { return false }
func (SuffocationDamageSource) ReducedByArmour() bool     { return false }
func (SuffocationDamageSource) Fire() bool                { return false }
func (SuffocationDamageSource) IgnoreTotem() bool         { return false }
func (DrowningDamageSource) ReducedByResistance() bool    { return false }
func (DrowningDamageSource) ReducedByArmour() bool        { return false }
func (DrowningDamageSource) Fire() bool                   { return false }
func (DrowningDamageSource) IgnoreTotem() bool            { return false }
func (ProjectileDamageSource) ReducedByResistance() bool  { return true }
func (ProjectileDamageSource) ReducedByArmour() bool      { return true }
func (s ProjectileDamageSource) Fire() bool               { return s.Burning }
func (s ProjectileDamageSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	return e == enchantment.ProjectileProtection || (s.Burning && e == enchantment.FireProtection)
}
func (ProjectileDamageSource) IgnoreTotem() bool        { return false }
func (ExplosionDamageSource) ReducedByResistance() bool { return true }
func (ExplosionDamageSource) ReducedByArmour() bool     { return true }
func (ExplosionDamageSource) Fire() bool                { return false }
func (ExplosionDamageSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	return e == enchantment.BlastProtection
}
func (ExplosionDamageSource) IgnoreTotem() bool { return false }

func (WindChargeDamageSource) ReducedByResistance() bool { return true }
func (WindChargeDamageSource) ReducedByArmour() bool     { return true }
func (WindChargeDamageSource) Fire() bool                { return false }
func (WindChargeDamageSource) AffectedByEnchantment(e item.EnchantmentType) bool {
	return e == enchantment.BlastProtection
}
func (WindChargeDamageSource) IgnoreTotem() bool { return false }

func (IndirectMagicDamageSource) ReducedByArmour() bool     { return false }
func (IndirectMagicDamageSource) ReducedByResistance() bool { return true }
func (IndirectMagicDamageSource) Fire() bool                { return false }
func (IndirectMagicDamageSource) IgnoreTotem() bool         { return false }

// Attacker returns the entity responsible for the magic.
func (s IndirectMagicDamageSource) Attacker() world.Entity { return s.Owner }

func (StarvationDamageSource) ReducedByArmour() bool     { return false }
func (StarvationDamageSource) ReducedByResistance() bool { return false }
func (StarvationDamageSource) Fire() bool                { return false }
func (StarvationDamageSource) IgnoreTotem() bool         { return false }

func (SplashPotionDamageSource) ReducedByResistance() bool { return true }
func (SplashPotionDamageSource) ReducedByArmour() bool     { return false }
func (SplashPotionDamageSource) Fire() bool                { return false }
func (SplashPotionDamageSource) IgnoreTotem() bool         { return false }

// ArmourEffectivenessMultiplier returns the armour scaling applied for the smash attack.
func (s MaceSmashDamageSource) ArmourEffectivenessMultiplier() float64 {
	if s.ArmourMultiplier <= 0 {
		return 0
	}
	return s.ArmourMultiplier
}

// bodyArmour is armour an animal wears on its body, such as horse or
// nautilus armour.
type bodyArmour interface {
	DefencePoints() float64
	Toughness() float64
	KnockBackResistance() float64
}

// damageAfterBodyArmour ports CombatRules.getDamageAfterAbsorb for the body
// armour an animal wears: damage armour reduces is lowered by its defence,
// less so the harder the hit unless the armour is tough.
func damageAfterBodyArmour(d float64, src world.DamageSource, armour item.Stack) float64 {
	a, ok := armour.Item().(bodyArmour)
	if armour.Empty() || !ok {
		return d
	}
	return damageAfterArmour(d, src, a.DefencePoints(), a.Toughness())
}

func armourEffectivenessMultiplier(src world.DamageSource) float64 {
	if scaler, ok := src.(world.ArmourEffectivenessReducer); ok {
		return max(0, min(1, scaler.ArmourEffectivenessMultiplier()))
	}
	return 1
}

// damageAfterArmour ports CombatRules.getDamageAfterAbsorb: damage armour
// reduces is lowered by its defence points, less so the harder the hit
// unless the armour is tough.
func damageAfterArmour(d float64, src world.DamageSource, defence, toughness float64) float64 {
	if defence <= 0 || !src.ReducedByArmour() {
		return d
	}
	points, t := float32(defence), float32(2+toughness/4)
	real := min(max(points-float32(d)/t, points*0.2), 20)
	reduction := float64(real/25) * armourEffectivenessMultiplier(src)
	return d * (1 - reduction)
}

// DamageSourceKiller returns the entity credited with a kill: the attacker of
// a melee source or the owner of a projectile.
func DamageSourceKiller(src world.DamageSource) world.Entity { return mobKiller(src) }

func mobKiller(src world.DamageSource) world.Entity {
	switch s := src.(type) {
	case AttackDamageSource:
		return s.Attacker
	case SpearDamageSource:
		return s.Attacker
	case MaceSmashDamageSource:
		return s.Attacker
	case ProjectileDamageSource:
		return s.Owner
	case WindChargeDamageSource:
		return s.Owner
	case SonicBoomDamageSource:
		return s.Attacker
	}
	return nil
}

func directDamageAttacker(src world.DamageSource) world.Entity {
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
