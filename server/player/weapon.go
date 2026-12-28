package player

import (
	"iter"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	kineticTicksPerSecond = 20
	spearHitboxMargin     = 0.125
	spearMinReach         = 2.0 - spearHitboxMargin
)

// kineticVelocity returns the velocity used for kinetic weapon speed checks:
// the ridden entity's velocity when mounted, the player's current velocity, or
// the last non-zero move delta from within the past two ticks.
func (p *Player) kineticVelocity() mgl64.Vec3 {
	if ridden := p.Riding(); ridden != nil && p.tx != nil {
		if e, ok := ridden.Entity(p.tx); ok {
			if v, ok := e.(interface{ Velocity() mgl64.Vec3 }); ok {
				return v.Velocity()
			}
		}
	}
	if vel := p.Velocity(); !vel.ApproxEqual(mgl64.Vec3{}) {
		return vel
	}
	if p.tx != nil && !p.lastMoveVel.ApproxEqual(mgl64.Vec3{}) {
		if diff := p.tx.CurrentTick() - p.lastMoveTick; diff >= 0 && diff <= 2 {
			return p.lastMoveVel
		}
	}
	return mgl64.Vec3{}
}

// noTraceEntities filters out all entities so trace.Perform resolves only blocks.
func noTraceEntities(iter.Seq[world.Entity]) iter.Seq[world.Entity] {
	return func(func(world.Entity) bool) {}
}

// rayBoxInterval returns the [tEnter, tExit] parameter interval where the ray
// start + dir*t intersects box, and whether the ray hits the box.
func rayBoxInterval(start, dir mgl64.Vec3, box cube.BBox) (tEnter, tExit float64, hit bool) {
	bmin, bmax := box.Min(), box.Max()
	tEnter, tExit = math.Inf(-1), math.Inf(1)
	for axis := range 3 {
		d := dir[axis]
		if math.Abs(d) < 1e-12 {
			if start[axis] < bmin[axis] || start[axis] > bmax[axis] {
				return 0, 0, false
			}
			continue
		}
		t1 := (bmin[axis] - start[axis]) / d
		t2 := (bmax[axis] - start[axis]) / d
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tEnter {
			tEnter = t1
		}
		if t2 < tExit {
			tExit = t2
		}
		if tEnter > tExit {
			return 0, 0, false
		}
	}
	return tEnter, tExit, tExit >= math.Max(0, tEnter)
}

// spearTargets returns living entities along the spear ray ordered nearest first,
// stopping at the first colliding block and using Java's 0.125 hitbox margin.
func (p *Player) spearTargets(start, look mgl64.Vec3, maxReach float64, filter func(world.Entity) bool) []entity.Living {
	maxDist := maxReach + spearHitboxMargin
	if blockHit, ok := trace.Perform(start, start.Add(look.Mul(maxDist)), p.tx, cube.BBox{}, noTraceEntities, trace.CollisionShape); ok {
		maxDist = min(maxDist, start.Sub(blockHit.Position()).Len())
	}
	end := start.Add(look.Mul(maxDist))
	queryBox := cube.Box(
		math.Min(start[0], end[0]), math.Min(start[1], end[1]), math.Min(start[2], end[2]),
		math.Max(start[0], end[0]), math.Max(start[1], end[1]), math.Max(start[2], end[2]),
	).Grow(8.0)

	type targetHit struct {
		living entity.Living
		t      float64
	}
	var hits []targetHit
	for candidate := range p.tx.EntitiesWithin(queryBox) {
		if filter != nil && !filter(candidate) {
			continue
		}
		living, isLiving := candidate.(entity.Living)
		if !isLiving {
			continue
		}
		bb := candidate.H().Type().BBox(candidate).Translate(candidate.Position()).Grow(spearHitboxMargin)
		tEnter, tExit, ok := rayBoxInterval(start, look, bb)
		if !ok || tEnter > maxDist || tExit < spearMinReach {
			continue
		}
		hits = append(hits, targetHit{living: living, t: tEnter})
	}
	slices.SortFunc(hits, func(a, b targetHit) int {
		if a.t < b.t {
			return -1
		}
		if a.t > b.t {
			return 1
		}
		return 0
	})
	targets := make([]entity.Living, len(hits))
	for i, h := range hits {
		targets[i] = h.living
	}
	return targets
}

// sameWeaponStack reports whether a and b are both non-empty and represent the
// same weapon stack ignoring durability loss.
func sameWeaponStack(a, b item.Stack) bool {
	return !a.Empty() && !b.Empty() && a.Comparable(b)
}

// tryKineticWeapon advances the kinetic weapon's charged stab while it is held.
// It resolves every eligible entity along the weapon's attack line, nearest first,
// stopping at the first colliding block.
func (p *Player) tryKineticWeapon(weapon item.KineticWeapon) {
	info := weapon.KineticWeaponInfo()
	ticksUsed := int(p.usingTicks)
	if ticksUsed < info.DelayTicks {
		return
	}
	ticksUsed -= info.DelayTicks
	look := p.Rotation().Vec3()
	attackerSpeed := look.Dot(p.kineticVelocity().Mul(kineticTicksPerSecond))
	start := p.Position().Add(mgl64.Vec3{0, p.EyeHeight(), 0})
	maxReach := 4.5
	if p.GameMode().CreativeInventory() {
		maxReach = 6.5
	}
	currentTick := p.tx.CurrentTick()
	cooldown := int64(max(info.ContactCooldownTicks, 1))
	pvp := p.tx.World().GameRuleBool("pvp")
	targets := p.spearTargets(start, look, maxReach, func(candidate world.Entity) bool {
		if lastHit, wasHit := p.kineticRecent[candidate.H()]; wasHit && currentTick-lastHit < cooldown {
			return false
		}
		if !pvp {
			if _, isPlayer := candidate.(*Player); isPlayer {
				return false
			}
		}
		return entity.CanBeHitByPiercingWeapon(candidate, p)
	})
	for _, targetLiving := range targets {
		if p.Dead() || p.H().Closed() {
			break
		}
		if !p.applyKineticHit(weapon, info, targetLiving, ticksUsed, attackerSpeed, look, currentTick) {
			return
		}
	}
}

func (p *Player) applyKineticHit(weapon item.KineticWeapon, info item.KineticWeaponInfo, targetLiving entity.Living, ticksUsed int, attackerSpeed float64, look mgl64.Vec3, currentTick int64) bool {
	initialHeld, _ := p.HeldItems()
	targetVel := targetLiving.Velocity()
	if tp, ok := targetLiving.(*Player); ok {
		targetVel = tp.kineticVelocity()
	}
	targetSpeed := look.Dot(targetVel.Mul(kineticTicksPerSecond))
	relativeSpeed := math.Max(0, attackerSpeed-targetSpeed)
	dealsDismount := info.Dismount.Matches(ticksUsed, attackerSpeed, relativeSpeed, 1)
	dealsKnockback := info.Knockback.Matches(ticksUsed, attackerSpeed, relativeSpeed, 1)
	dealsDamage := info.Damage.Matches(ticksUsed, attackerSpeed, relativeSpeed, 1)
	if !dealsDismount && !dealsKnockback && !dealsDamage {
		return true
	}

	force, height, critical := 0.4, 0.0, false
	if !p.dispatchAttackEntityEvent(targetLiving, &force, &height, &critical) {
		return true
	}
	p.kineticRecent[targetLiving.H()] = currentTick
	damage := 1 + math.Floor(relativeSpeed*info.DamageMultiplier)
	affected := false
	if dealsDamage && damage > 0 {
		_, affected = targetLiving.Hurt(damage, world.DamageSource(entity.SpearDamageSource{AttackDamageSource: entity.AttackDamageSource{Attacker: p}}))
	}
	if p.Dead() || p.H().Closed() {
		return false
	}
	if !targetLiving.H().Closed() {
		if dealsKnockback {
			targetLiving.KnockBack(p.Position(), force, height)
			if p.Riding() == nil {
				if velocity := p.kineticVelocity(); !velocity.ApproxEqual(mgl64.Vec3{}) {
					p.SetVelocity(mgl64.Vec3{velocity[0] * 0.6, velocity[1], velocity[2] * 0.6})
				}
			}
			affected = true
		}
		if dealsDismount {
			affected = entity.DismountRider(targetLiving, p.tx) || affected
		}
	}
	if affected {
		p.SwingArm()
		if spear, ok := weapon.(item.Spear); ok {
			p.tx.PlaySound(p.Position(), sound.Custom{Name: spearHitSound(spear), Volume: 1, Pitch: 1})
		}
	}
	current, _ := p.HeldItems()
	if !sameWeaponStack(current, initialHeld) {
		p.cancelItemUse()
		return false
	}
	useCtx := p.useContext()
	useCtx.DamageItem(1)
	p.handleUseContext(useCtx)
	held, _ := p.HeldItems()
	if held.Empty() || !p.usingItem || !sameWeaponStack(held, initialHeld) {
		p.cancelItemUse()
		return false
	}
	p.usingStack = held
	return true
}

func (p *Player) piercingWeaponDamage(held item.Stack) float64 {
	damage := held.AttackDamage()
	if strength, ok := p.Effect(effect.Strength); ok {
		damage += 3 * float64(strength.Level())
	}
	if weakness, ok := p.Effect(effect.Weakness); ok {
		damage -= 4 * float64(weakness.Level())
	}
	if damage < 0 {
		damage = 0
	}
	if sharpness, ok := held.Enchantment(enchantment.Sharpness); ok {
		damage += enchantment.Sharpness.Addend(sharpness.Level())
	}
	return damage
}

// attackPiercingWeapon applies the Java piercing attack to every valid entity intersected by the stab ray.
func (p *Player) attackPiercingWeapon(info item.PiercingWeaponInfo) bool {
	p.SwingArm()
	held, _ := p.HeldItems()
	initialHeld := held
	spear, isSpear := held.Item().(item.Spear)
	lunge, hasLunge := held.Enchantment(enchantment.Lunge)
	start := p.Position().Add(mgl64.Vec3{0, p.EyeHeight(), 0})
	maxReach := 4.5
	if p.GameMode().CreativeInventory() {
		maxReach = 6.5
	}
	pvp := p.tx.World().GameRuleBool("pvp")
	targets := p.spearTargets(start, p.Rotation().Vec3(), maxReach, func(candidate world.Entity) bool {
		if !entity.CanBeHitByPiercingWeapon(candidate, p) {
			return false
		}
		if !pvp {
			if _, isPlayer := candidate.(*Player); isPlayer {
				return false
			}
		}
		return true
	})
	hitSomething := false
	for _, living := range targets {
		if p.Dead() || p.H().Closed() {
			break
		}
		damage := p.piercingWeaponDamage(held)
		force, height, critical := 0.4, 0.0, false
		if !p.dispatchAttackEntityEvent(living, &force, &height, &critical) {
			continue
		}
		affected := false
		if damage > 0 {
			_, affected = living.Hurt(damage, world.DamageSource(entity.SpearDamageSource{AttackDamageSource: entity.AttackDamageSource{Attacker: p}}))
		}
		if p.Dead() || p.H().Closed() {
			break
		}
		if damage > 0 && !living.H().Closed() {
			if info.DealsKnockback {
				if knockback, ok := held.Enchantment(enchantment.Knockback); ok {
					force += enchantment.Knockback.Force(knockback.Level())
				}
				living.KnockBack(p.Position(), force, height)
				velocity := p.Velocity()
				p.SetVelocity(mgl64.Vec3{velocity[0] * 0.6, velocity[1], velocity[2] * 0.6})
				affected = true
			}
			if info.Dismount {
				affected = entity.DismountRider(living, p.tx) || affected
			}
		}
		hitSomething = hitSomething || affected
		current, left := p.HeldItems()
		if !sameWeaponStack(current, initialHeld) {
			break
		}
		if damage > 0 {
			if durable, ok := current.Item().(item.Durable); ok {
				p.SetHeldItems(p.damageItem(current, durable.DurabilityInfo().AttackDurability), left)
				held, _ = p.HeldItems()
				if held.Empty() {
					break
				}
			}
		}
	}
	if isSpear {
		p.tx.PlaySound(p.Position(), sound.Custom{Name: spearAttackSound(spear), Volume: 1, Pitch: 1})
		if hitSomething {
			p.tx.PlaySound(p.Position(), sound.Custom{Name: spearHitSound(spear), Volume: 1, Pitch: 1})
		}
	}
	if hasLunge && !p.Dead() && !p.H().Closed() {
		if current, _ := p.HeldItems(); sameWeaponStack(current, initialHeld) {
			p.applyLunge(lunge.Level())
		}
	}
	if !p.Dead() && !p.H().Closed() {
		p.Exhaust(0.1)
	}
	return true
}

// applyLunge runs the Java POST_PIERCING_ATTACK effect for Lunge.
func (p *Player) applyLunge(level int) {
	if p.Riding() != nil || p.Gliding() || p.insideOfWater() || (!p.GameMode().CreativeInventory() && p.Food() < 7) {
		return
	}
	forward := p.Rotation().Vec3()
	p.SetVelocity(p.Velocity().Add(mgl64.Vec3{forward[0], 0, forward[2]}.Mul(enchantment.Lunge.Impulse(level))))
	p.Exhaust(float64(level) * 4)
	current, left := p.HeldItems()
	if _, ok := current.Item().(item.Durable); ok {
		p.SetHeldItems(p.damageItem(current, 1), left)
	}
	p.tx.PlaySound(p.Position(), sound.Custom{Name: "item.spear.lunge_" + string(rune('1'+rand.IntN(3))), Volume: 1, Pitch: 1})
}

func spearAttackSound(spear item.Spear) string {
	if spear.Tier == item.ToolTierWood {
		return "item.spear_wood.attack"
	}
	return "item.spear.attack"
}

func spearHitSound(spear item.Spear) string {
	if spear.Tier == item.ToolTierWood {
		return "item.spear_wood.hit"
	}
	return "item.spear.hit"
}
