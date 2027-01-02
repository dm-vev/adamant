package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

// dragonFlightSample ports DragonFlightHistory.Sample.
type dragonFlightSample struct {
	y   float64
	yaw float32
}

func (b *enderDragonBehaviour) recordFlight(e *Ent) {
	sample := dragonFlightSample{e.Position()[1], float32(e.Rotation().Yaw())}
	if b.flightHead < 0 {
		for i := range b.flight {
			b.flight[i] = sample
		}
	}
	b.flightHead = (b.flightHead + 1) & 63
	b.flight[b.flightHead] = sample
}

func (b *enderDragonBehaviour) flightSample(delay int, e *Ent) dragonFlightSample {
	if b.flightHead < 0 {
		return dragonFlightSample{e.Position()[1], float32(e.Rotation().Yaw())}
	}
	return b.flight[(b.flightHead-delay)&63]
}

// checkCrystals ports EnderDragon.checkCrystals: a crystal within 32 blocks
// heals the dragon one point every half second.
func (b *enderDragonBehaviour) checkCrystals(e *Ent, tx *world.Tx) {
	if b.nearestCrystal != nil {
		if _, ok := b.nearestCrystal.Entity(tx); !ok {
			b.nearestCrystal = nil
		} else if b.tickCount%10 == 0 && b.health.Health() < b.health.MaxHealth() {
			b.health.AddHealth(1)
		}
	}
	if randInt(tx.RegionRandom(), 10) != 0 {
		return
	}
	box := e.H().Type().BBox(e).Translate(e.Position()).Grow(32)
	var nearest *world.EntityHandle
	best := math.MaxFloat64
	for candidate := range tx.EntitiesWithin(box) {
		if c, ok := candidate.(*EndCrystal); !ok || c.behaviour().exploded {
			continue
		}
		if d := candidate.Position().Sub(e.Position()).LenSqr(); d < best {
			nearest, best = candidate.H(), d
		}
	}
	b.nearestCrystal = nearest
}

// fly ports the flight of EnderDragon.aiStep: the dragon turns and speeds
// towards the target of its phase, and hangs in the air without one.
func (b *enderDragonBehaviour) fly(e *Ent, tx *world.Tx, prevRot cube.Rotation) *Movement {
	b.movement.Drag, b.movement.Gravity = 0, 0
	target := b.flyTarget()
	if !target.set {
		m := b.movement.TickMovement(e, e.Position(), mgl64.Vec3{}, e.data.Rot, prevRot, tx)
		e.data.Rot = m.Rotation()
		m.vel, m.dvel = e.data.Vel, mgl64.Vec3{}
		return m
	}
	pos, vel := e.Position(), e.data.Vel
	oldVel := vel
	xdd, ydd, zdd := target.pos[0]-pos[0], target.pos[1]-pos[1], target.pos[2]-pos[2]
	distToTarget := xdd*xdd + ydd*ydd + zdd*zdd
	maxSpeed := float64(b.flySpeed())
	if horizontal := math.Sqrt(xdd*xdd + zdd*zdd); horizontal > 0 {
		ydd = mgl64.Clamp(ydd/horizontal, -maxSpeed, maxSpeed)
	}
	vel[1] += ydd * .1
	yaw := wrapDegrees32(float32(e.data.Rot[0]))
	aim := normalizeVec3(target.pos.Sub(pos))
	yawRad := yaw * float32(math.Pi/180)
	dir := normalizeVec3(mgl64.Vec3{float64(vanilla.Sin(float64(yawRad))), vel[1], -float64(vanilla.Cos(float64(yawRad)))})
	dot := max((float32(dir.Dot(aim))+.5)/1.5, 0)
	if math.Abs(xdd) > 1e-5 || math.Abs(zdd) > 1e-5 {
		yRotD := mgl64.Clamp(float64(wrapDegrees32(180-float32(vanilla.Atan2(xdd, zdd))*(180/float32(math.Pi))-yaw)), -50, 50)
		b.yRotA *= .8
		b.yRotA += float32(yRotD) * b.turnSpeed(vel)
		yaw += b.yRotA * .1
	}
	span := float32(2 / (distToTarget + 1))
	speed := float64(.06 * (dot*span + (1 - span)))
	yawRad = yaw * float32(math.Pi/180)
	vel = vel.Add(mgl64.Vec3{speed * float64(vanilla.Sin(float64(yawRad))), 0, -speed * float64(vanilla.Cos(float64(yawRad)))})
	move := vel
	if b.inWall {
		move = vel.Mul(float64(float32(.8)))
	}
	rot := cube.Rotation{float64(yaw), e.data.Rot[1]}
	m := b.movement.TickMovement(e, pos, move, rot, prevRot, tx)
	actual := normalizeVec3(vel)
	slide := .8 + .15*(actual.Dot(dir)+1)/2
	vel = mgl64.Vec3{vel[0] * slide, vel[1] * float64(float32(.91)), vel[2] * slide}
	e.data.Pos, e.data.Vel, e.data.Rot = m.Position(), vel, m.Rotation()
	m.vel, m.dvel = vel, vel.Sub(oldVel)
	return m
}

// placeParts ports the part placement of EnderDragon.aiStep. Between the
// body and wings and the head, the dragon pushes away what its wings touch
// and hurts what its head and neck touched, as Java does with the head and
// neck where the last tick put them.
func (b *enderDragonBehaviour) placeParts(dragon *enderDragon, live bool) {
	e := dragon.Ent
	pos := e.Position()
	yaw := float32(e.Rotation().Yaw())
	p5, p10 := b.flightSample(5, e), b.flightSample(10, e)
	tilt := float32(p5.y-p10.y) * 10 * float32(math.Pi/180)
	ccTilt, ssTilt := vanilla.Cos(float64(tilt)), vanilla.Sin(float64(tilt))
	rot1 := yaw * float32(math.Pi/180)
	ss1, cc1 := vanilla.Sin(float64(rot1)), vanilla.Cos(float64(rot1))
	b.parts[dragonPartBody] = pos.Add(mgl64.Vec3{float64(ss1 * .5), 0, float64(-cc1 * .5)})
	b.parts[dragonPartWing1] = pos.Add(mgl64.Vec3{float64(cc1 * 4.5), 2, float64(ss1 * 4.5)})
	b.parts[dragonPartWing2] = pos.Add(mgl64.Vec3{float64(cc1 * -4.5), 2, float64(ss1 * -4.5)})
	if live && b.hurtTime <= 0 && !dragonSitting(b.phase) {
		for _, wing := range [2]int{dragonPartWing1, dragonPartWing2} {
			b.knockBack(dragon, b.partBox(wing).GrowVec3(mgl64.Vec3{4, 2, 4}).Translate(mgl64.Vec3{0, -2, 0}))
		}
		if b.partsSet {
			b.hurtTouching(dragon, b.partBox(dragonPartHead).Grow(1))
			b.hurtTouching(dragon, b.partBox(dragonPartNeck).Grow(1))
		}
	}
	headRot := yaw*float32(math.Pi/180) - b.yRotA*.01
	ss2, cc2 := vanilla.Sin(float64(headRot)), vanilla.Cos(float64(headRot))
	yOffset := float32(-1)
	if !dragonSitting(b.phase) {
		yOffset = float32(p5.y - b.flightSample(0, e).y)
	}
	b.parts[dragonPartHead] = pos.Add(mgl64.Vec3{float64(ss2 * 6.5 * ccTilt), float64(yOffset + ssTilt*6.5), float64(-cc2 * 6.5 * ccTilt)})
	b.parts[dragonPartNeck] = pos.Add(mgl64.Vec3{float64(ss2 * 5.5 * ccTilt), float64(yOffset + ssTilt*5.5), float64(-cc2 * 5.5 * ccTilt)})
	for i := range 3 {
		p0 := b.flightSample(4+i*2, e)
		r := yaw*float32(math.Pi/180) + wrapDegrees32(p0.yaw-p5.yaw)*float32(math.Pi/180)
		ss, cc := vanilla.Sin(float64(r)), vanilla.Cos(float64(r))
		dd := float32(i+1) * 2
		b.parts[dragonPartTail1+i] = pos.Add(mgl64.Vec3{
			float64(-(ss1*1.5 + ss*dd) * ccTilt),
			p0.y - p5.y - float64((dd+1.5)*ssTilt) + 1.5,
			float64((cc1*1.5 + cc*dd) * ccTilt),
		})
	}
	b.partsSet = true
	if live {
		tx := e.tx
		head := b.checkWalls(tx, b.partBox(dragonPartHead))
		neck := b.checkWalls(tx, b.partBox(dragonPartNeck))
		body := b.checkWalls(tx, b.partBox(dragonPartBody))
		b.inWall = head || neck || body
	}
}

// dragonAffected ports EntitySelector.NO_CREATIVE_OR_SPECTATOR for living
// entities.
func dragonAffected(dragon *enderDragon, e world.Entity) bool {
	if _, ok := e.(Living); !ok || e.H() == dragon.H() {
		return false
	}
	if g, ok := e.(interface{ GameMode() world.GameMode }); ok {
		mode := g.GameMode()
		return mode.AllowsTakingDamage() && mode.HasCollision()
	}
	return true
}

// knockBack ports EnderDragon.knockBack: the wings push living entities
// away from the body and, unless the dragon sits, hurt them.
func (b *enderDragonBehaviour) knockBack(dragon *enderDragon, box cube.BBox) {
	tx := dragon.tx
	body := b.partBox(dragonPartBody)
	xm, zm := (body.Min()[0]+body.Max()[0])/2, (body.Min()[2]+body.Max()[2])/2
	if b.wingHitTicks == nil {
		b.wingHitTicks = make(map[*world.EntityHandle]int64)
	} else if len(b.wingHitTicks) > 0 {
		for h, last := range b.wingHitTicks {
			if b.tickCount-last > 2 {
				delete(b.wingHitTicks, h)
			}
		}
	}
	for target := range tx.EntitiesWithin(box) {
		if !dragonAffected(dragon, target) || !box.IntersectsWith(target.H().Type().BBox(target).Translate(target.Position())) {
			continue
		}
		living := target.(Living)
		xd, zd := target.Position()[0]-xm, target.Position()[2]-zm
		dd := math.Max(xd*xd+zd*zd, .1)
		living.SetVelocity(living.Velocity().Add(mgl64.Vec3{xd / dd * 4, float64(float32(.2)), zd / dd * 4}))
		if dragonSitting(b.phase) {
			continue
		}
		if b.wingHitTicks == nil {
			b.wingHitTicks = make(map[*world.EntityHandle]int64)
		}
		if last, ok := b.wingHitTicks[target.H()]; !ok || b.tickCount-last > 2 {
			b.wingHitTicks[target.H()] = b.tickCount
			living.Hurt(5, AttackDamageSource{Attacker: dragon})
		}
	}
}

// hurtTouching ports EnderDragon.hurt of a list of entities: the head and
// neck bite what they touch for 10 damage.
func (b *enderDragonBehaviour) hurtTouching(dragon *enderDragon, box cube.BBox) {
	for target := range dragon.tx.EntitiesWithin(box) {
		if !dragonAffected(dragon, target) || !box.IntersectsWith(target.H().Type().BBox(target).Translate(target.Position())) {
			continue
		}
		target.(Living).Hurt(10, AttackDamageSource{Attacker: dragon})
	}
}

// checkWalls ports EnderDragon.checkWalls: the dragon flies through what is
// not dragon immune while mob griefing is on, and is slowed by it otherwise.
func (b *enderDragonBehaviour) checkWalls(tx *world.Tx, box cube.BBox) bool {
	x0, y0, z0 := int(math.Floor(box.Min()[0])), int(math.Floor(box.Min()[1])), int(math.Floor(box.Min()[2]))
	x1, y1, z1 := int(math.Floor(box.Max()[0])), int(math.Floor(box.Max()[1])), int(math.Floor(box.Max()[2]))
	griefing := !mobGriefingDisabled(tx)
	hitWall, destroyed := false, false
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			for z := z0; z <= z1; z++ {
				pos := cube.Pos{x, y, z}
				if pos.OutOfBounds(tx.Range()) {
					continue
				}
				bl, loaded := tx.BlockLoaded(pos)
				if !loaded {
					continue
				}
				if _, air := bl.(block.Air); air || blockInTag(bl, "minecraft:dragon_transparent") {
					continue
				}
				if !griefing || blockInTag(bl, "minecraft:dragon_immune") {
					hitWall = true
					continue
				}
				// Level.removeBlock leaves the fluid of the block, so that a
				// fluid itself is left as it is.
				if _, liquid := bl.(world.Liquid); liquid {
					continue
				}
				tx.SetBlock(pos, nil, nil)
				destroyed = true
			}
		}
	}
	if destroyed {
		r := tx.RegionRandom()
		at := cube.Pos{x0 + randInt(r, x1-x0+1), y0 + randInt(r, y1-y0+1), z0 + randInt(r, z1-z0+1)}
		tx.AddParticle(at.Vec3(), particle.DragonDestroyBlock{})
	}
	return hitWall
}

// Hurt hurts the part of the dragon that was hit: the part a player looks
// at or a projectile is in, and the body otherwise.
func (d *enderDragon) Hurt(amount float64, src world.DamageSource) (float64, bool) {
	if attacker := dragonPlayerAttacker(src); attacker != nil {
		if _, melee := src.(AttackDamageSource); melee {
			if part, _, ok := d.PartHitFrom(EyePosition(attacker), attacker.Rotation().Vec3(), 14); ok {
				return d.HurtPart(part, amount, src)
			}
		}
	}
	if projectile, ok := src.(ProjectileDamageSource); ok && projectile.Projectile != nil {
		if part, hit := d.PartAt(projectile.Projectile.Position()); hit {
			return d.HurtPart(part, amount, src)
		}
	}
	return d.HurtPart("body", amount, src)
}

// HurtPart ports EnderDragon.hurt of a part: arrows and wind charges bounce
// off a sitting dragon, parts other than the head and neck take a quarter of
// the damage, and only players and explosions hurt it at all.
func (d *enderDragon) HurtPart(part string, amount float64, src world.DamageSource) (float64, bool) {
	b := d.behaviour()
	if d.Dead() || b.phase == dragonDying {
		return 0, false
	}
	damage := float32(amount)
	if projectile, ok := src.(ProjectileDamageSource); ok && projectile.Projectile != nil && b.phase != dragonHovering && dragonSitting(b.phase) {
		switch projectile.Projectile.H().Type().EncodeEntity() {
		case "minecraft:arrow", "minecraft:spectral_arrow", "minecraft:thrown_trident", "minecraft:wind_charge_projectile", "minecraft:breeze_wind_charge":
			if f, ok := projectile.Projectile.(interface{ SetOnFire(time.Duration) }); ok {
				f.SetOnFire(time.Second)
			}
			damage = 0
		}
	}
	if !bypassesInvulnerability(src) && part != "head" && part != "neck" {
		damage = damage/4 + min(damage, 1)
	}
	if _, isVoid := src.(VoidDamageSource); !isVoid && damage < .01 {
		return 0, false
	}
	if !dragonDamageAllowed(src) {
		return 0, true
	}
	before := d.Health()
	// /kill (and other bypassesInvulnerability lethal hits) kill the dragon
	// directly instead of clamping to 1 HP for the dying flight (Bedrock
	// 0x5997148 cause == 0xD, Java EnderDragon.kill()).
	if bypassesInvulnerability(src) && before-float64(damage) <= 0 {
		d.viewAction(HurtAction{})
		b.health.AddHealth(-b.health.Health())
		b.dead = true
		if b.fight != nil {
			b.fight.UpdateDragon(d.tx, d)
			b.fight.SetDragonKilled(d.tx, d)
		}
		_ = d.CloseIn(d.tx)
		return before, true
	}
	if !b.reallyHurt(d, damage) {
		return 0, true
	}
	dealt := before - d.Health()
	if dragonSitting(b.phase) {
		b.sittingDamage += float32(dealt)
		if b.sittingDamage > .25*float32(d.MaxHealth()) {
			b.sittingDamage = 0
			b.setPhase(d.tx, d.Ent, dragonTakeoff)
		}
	}
	return dealt, true
}

// HurtByCommand applies command-originated damage (/damage) directly to the
// dragon, bypassing combat-only source filtering and part multipliers while
// preserving the normal invulnerability window and dying-phase transition.
func (d *enderDragon) HurtByCommand(damage float64, _ world.DamageSource) (float64, bool) {
	b := d.behaviour()
	if d.Dead() || b.phase == dragonDying || damage < 0 {
		return 0, false
	}
	before := d.Health()
	if !b.reallyHurt(d, float32(damage)) {
		return 0, false
	}
	return before - d.Health(), true
}

// DeflectProjectile bounces arrows, tridents and wind charges off a perched
// dragon, setting them alight for one second without changing ownership.
func (d *enderDragon) DeflectProjectile(e *Ent, m *Movement, vel mgl64.Vec3) bool {
	b := d.behaviour()
	if d.Dead() || b.phase == dragonHovering || !dragonSitting(b.phase) {
		return false
	}
	switch e.H().Type().EncodeEntity() {
	case "minecraft:arrow", "minecraft:spectral_arrow", "minecraft:thrown_trident", "minecraft:wind_charge_projectile", "minecraft:breeze_wind_charge":
	default:
		return false
	}
	e.SetOnFire(time.Second)
	rebound := vel.Mul(-0.1)
	if rebound.LenSqr() < 1e-6 {
		away := e.Position().Sub(d.Position())
		if away.LenSqr() < 1e-6 {
			away = mgl64.Vec3{0, 1, 0}
		}
		rebound = away.Normalize().Mul(0.1)
	}
	rot := cube.Rotation{e.data.Rot.Yaw() + 180, -e.data.Rot.Pitch()}
	e.data.Vel = rebound
	e.data.Rot = rot
	m.vel = rebound
	m.dvel = rebound.Sub(vel)
	m.rot = rot
	m.rotChanged = true
	return true
}

// reallyHurt ports LivingEntity.hurtServer for the dragon: damage within
// ten ticks of the last hurts only as far as it exceeds it, and a killing
// blow to a flying dragon leaves it one point to fly to its death with.
func (b *enderDragonBehaviour) reallyHurt(d *enderDragon, damage float32) bool {
	if b.invulnerableTime > 10 {
		if !isFiniteFloat(float64(damage)) || damage <= b.lastHurt {
			return false
		}
		damage, b.lastHurt = damage-b.lastHurt, damage
	} else {
		if !isFiniteFloat(float64(damage)) {
			return false
		}
		b.lastHurt, b.invulnerableTime = damage, 20
		b.hurtTime = 10
		d.viewAction(HurtAction{})
	}
	b.health.AddHealth(-float64(damage))
	if b.health.Health() <= 0 {
		// EnderDragon.handleKillingBlow (Bedrock 0x5997318 applies even while sitting).
		b.health.AddHealth(1 - b.health.Health())
		wasDying := b.phase == dragonDying
		b.setPhase(d.tx, d.Ent, dragonDying)
		if wasDying {
			world.BroadcastEntityState(d.tx, d)
		}
	}
	return true
}

// Explode hurts every part an explosion reaches, as Java's explosions hurt
// the dragon's parts each as entities, and pushes the dragon away.
func (d *enderDragon) Explode(src world.ExplosionSource, impact float64) {
	b := d.behaviour()
	center := src.Position()
	diameter := src.Size() * 2
	explosion := ExplosionDamageSource{Source: src}
	if impact > 0 {
		d.HurtPart("body", (impact*impact+impact)/2*7*diameter+1, explosion)
		push := normalizeVec3(mgl64.Vec3{d.Position()[0] - center[0], d.Position()[1] + dragonEyeHeight - center[1], d.Position()[2] - center[2]})
		d.data.Vel = d.data.Vel.Add(push.Mul(impact))
	}
	for i := range b.parts {
		dist := b.parts[i].Sub(center).Len() / diameter
		if dist > 1 {
			continue
		}
		pow := (1 - dist) * block.ExplosionSeenPercent(d.tx, center, b.partBox(i))
		d.HurtPart(dragonParts[i].name, (pow*pow+pow)/2*7*diameter+1, explosion)
	}
}

// CrystalDestroyed ports EnderDragon.onCrystalDestroyed: the crystal the
// dragon heals from hurts its head as it explodes, and a circling dragon
// turns on the player who destroyed it.
func (d *enderDragon) CrystalDestroyed(tx *world.Tx, crystal world.Entity, pos cube.Pos, source world.DamageSource) {
	b := d.behaviour()
	player := dragonPlayerAttacker(source)
	if player == nil && tx.World().Difficulty() != world.DifficultyPeaceful {
		player = dragonNearestPlayer(tx, d.Ent, pos.Vec3(), 64, false, nil)
	}
	if b.nearestCrystal != nil && b.nearestCrystal == crystal.H() {
		d.HurtPart("head", 10, ExplosionDamageSource{Source: world.NewEntityExplosionSource(crystal, 6)})
	}
	if !dragonSitting(b.phase) {
		b.crystalDestroyed(d.Ent, tx, player)
	}
}

func dragonPlayerAttacker(src world.DamageSource) world.Entity {
	var attacker world.Entity
	switch source := src.(type) {
	case AttackDamageSource:
		attacker = source.Attacker
	case SpearDamageSource:
		attacker = source.Attacker
	case MaceSmashDamageSource:
		attacker = source.Attacker
	case ProjectileDamageSource:
		attacker = source.Owner
	}
	if attacker != nil && attacker.H().Type().EncodeEntity() == "minecraft:player" {
		return attacker
	}
	return nil
}

func dragonDamageAllowed(src world.DamageSource) bool {
	if dragonPlayerAttacker(src) != nil || bypassesInvulnerability(src) {
		return true
	}
	// Java's ALWAYS_HURTS_ENDER_DRAGONS tag expands to is_explosion.
	_, explosion := src.(ExplosionDamageSource)
	return explosion
}
