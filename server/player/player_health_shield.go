package player

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// Blocking returns true if the player is currently blocking with a shield. The first boolean is true if the player was
// holding a shield. The second boolean is true if the player was performing the necessary actions in order to block.
func (p *Player) Blocking() (holding bool, using bool) {
	held, other := p.HeldItems()
	_, heldShield := held.Item().(item.Shield)
	_, otherShield := other.Item().(item.Shield)
	holding = heldShield || otherShield
	if p.BlockingDelay() > 0 || !holding {
		return holding, false
	}
	if p.usingItem {
		_, usingShield := p.usingStack.Item().(item.Shield)
		return holding, usingShield
	}
	return holding, p.sneaking
}

// BlockingDelay returns the remaining duration of the player's shield blocking delay. If this value is larger than 0,
// they should not be able to use their shield.
func (p *Player) BlockingDelay() time.Duration {
	return time.Duration(p.blockingDelayTicks) * time.Second / 20
}

// SetBlockingDelay updates the current blocking delay to the new duration provided. If the player is currently blocking
// with a shield, they will no longer be blocking and cannot do so until the duration is over.
func (p *Player) SetBlockingDelay(duration time.Duration) {
	blocking, _ := p.Blocking()
	p.blockingDelayTicks = int64(duration.Seconds() * 20)
	if blocking {
		p.updateState()
	}
}

// shieldBlockable reports whether src can be blocked by a shield, along with
// the world position the damage came from (if known) and any melee attacker to
// knock back or check for axe shield disabling.
func shieldBlockable(src world.DamageSource) (blockable bool, origin mgl64.Vec3, hasOrigin bool, attacker world.Entity) {
	switch s := src.(type) {
	case entity.AttackDamageSource:
		if s.Attacker != nil {
			return true, s.Attacker.Position(), true, s.Attacker
		}
		return true, mgl64.Vec3{}, false, nil
	case entity.SpearDamageSource:
		if s.Attacker != nil {
			return true, s.Attacker.Position(), true, s.Attacker
		}
		return true, mgl64.Vec3{}, false, nil
	case entity.MaceSmashDamageSource:
		if s.Attacker != nil {
			return true, s.Attacker.Position(), true, s.Attacker
		}
		return true, mgl64.Vec3{}, false, nil
	case entity.ProjectileDamageSource:
		if s.Projectile != nil {
			return true, s.Projectile.Position(), true, nil
		}
		if s.Owner != nil {
			return true, s.Owner.Position(), true, nil
		}
		return true, mgl64.Vec3{}, false, nil
	case entity.WindChargeDamageSource:
		if s.Projectile != nil {
			return true, s.Projectile.Position(), true, nil
		}
		if s.Owner != nil {
			return true, s.Owner.Position(), true, nil
		}
		return true, mgl64.Vec3{}, false, nil
	case entity.ExplosionDamageSource:
		if s.Source != nil {
			return true, s.Source.Position(), true, nil
		}
		return true, mgl64.Vec3{}, false, nil
	default:
		return false, mgl64.Vec3{}, false, nil
	}
}

// tryShieldBlock tries to block an attack with a shield. If the attack was blocked, true is returned. If the
// attack was not blocked, false is returned.
func (p *Player) tryShieldBlock(dmg float64, totalDamage float64, src world.DamageSource) bool {
	holding, using := p.Blocking()
	if !holding || !using {
		return false
	}
	blockable, origin, hasOrigin, attacker := shieldBlockable(src)
	if !blockable {
		return false
	}
	if hasOrigin {
		diff := p.Position().Sub(origin)
		diff[1] = 0
		look := cube.Rotation{p.Rotation().Yaw(), 0}.Vec3()
		if diff.Dot(look) >= 0 {
			return false
		}
	}

	p.tx.PlaySound(p.Position(), sound.ShieldBlock{})
	p.SetBlockingDelay(time.Millisecond * 250)

	if attacker != nil {
		if living, ok := attacker.(entity.Living); ok {
			living.KnockBack(p.Position(), 0.5, 0.4)
		}
		if other, ok := attacker.(interface {
			HeldItems() (item.Stack, item.Stack)
		}); ok {
			held, _ := other.HeldItems()
			if _, axe := held.Item().(item.Axe); axe {
				p.SetBlockingDelay(time.Second * 5)
			}
		}
	}

	if dmg >= 3 {
		damage := int(math.Ceil(dmg))
		held, other := p.HeldItems()
		_, heldShield := held.Item().(item.Shield)
		_, otherShield := other.Item().(item.Shield)
		switch {
		case p.usingItem && p.usingOffHand && otherShield:
			damaged := p.damageItem(other, damage)
			p.SetHeldItems(held, damaged)
			if damaged.Empty() {
				p.cancelItemUse()
			} else {
				p.usingStack = damaged
			}
		case heldShield:
			damaged := p.damageItem(held, damage)
			p.SetHeldItems(damaged, other)
			if p.usingItem && !p.usingOffHand {
				if damaged.Empty() {
					p.cancelItemUse()
				} else {
					p.usingStack = damaged
				}
			}
		default:
			damaged := p.damageItem(other, damage)
			p.SetHeldItems(held, damaged)
			if p.usingItem && p.usingOffHand {
				if damaged.Empty() {
					p.cancelItemUse()
				} else {
					p.usingStack = damaged
				}
			}
		}
	}
	return true
}
