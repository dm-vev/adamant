package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// dragonSitting ports DragonPhaseInstance.isSitting.
func dragonSitting(p dragonPhase) bool {
	switch p {
	case dragonSittingScanning, dragonSittingAttacking, dragonSittingFlaming, dragonHovering:
		return true
	}
	return false
}

// endPhase ports DragonPhaseInstance.end: only the flaming phase puts out its
// flame.
func (b *enderDragonBehaviour) endPhase(tx *world.Tx) {
	if b.phase != dragonSittingFlaming || b.ph.flame == nil {
		return
	}
	if tx != nil {
		if flame, ok := b.ph.flame.Entity(tx); ok {
			_ = flame.(*Ent).CloseIn(tx)
		}
	}
	b.ph.flame = nil
}

// podium returns the top of the End podium, as getHeightmapPos of the fight
// origin.
func (b *enderDragonBehaviour) podium(tx *world.Tx, noLeaves bool) cube.Pos {
	return cube.Pos{b.origin[0], tx.MotionBlockingHeight(b.origin[0], b.origin[2], noLeaves), b.origin[2]}
}

// distToCenterSqr ports Vec3i.distToCenterSqr.
func distToCenterSqr(p cube.Pos, pos mgl64.Vec3) float64 {
	return p.Vec3Centre().Sub(pos).LenSqr()
}

// dragonViewVector ports Entity.calculateViewVector.
func dragonViewVector(xRot, yRot float32) mgl64.Vec3 {
	xRad := xRot * float32(math.Pi/180)
	yRad := -yRot * float32(math.Pi/180)
	xCos, xSin := vanilla.Cos(float64(yRad)), vanilla.Sin(float64(yRad))
	yCos, ySin := vanilla.Cos(float64(xRad)), vanilla.Sin(float64(xRad))
	return mgl64.Vec3{float64(xSin * yCos), float64(-ySin), float64(xCos * yCos)}
}

// headLookVector ports EnderDragon.getHeadLookVector.
func (b *enderDragonBehaviour) headLookVector(e *Ent, tx *world.Tx) mgl64.Vec3 {
	yaw := float32(e.Rotation().Yaw())
	switch {
	case b.phase == dragonLanding || b.phase == dragonTakeoff:
		egg := b.podium(tx, true)
		dist := max(float32(math.Sqrt(distToCenterSqr(egg, e.Position())))/4, 1)
		yOffset := 6 / dist
		return dragonViewVector(-yOffset*1.5*5, yaw)
	case dragonSitting(b.phase):
		return dragonViewVector(-45, yaw)
	}
	return dragonViewVector(float32(e.Rotation().Pitch()), yaw)
}

// tickLandingApproach ports DragonLandingApproachPhase.doServerTick.
func (b *enderDragonBehaviour) tickLandingApproach(e *Ent, tx *world.Tx) {
	ph := &b.ph
	if dist := ph.approachTarget.distanceSqr(e.Position()); dist >= 100 && dist <= 22500 && !b.inWall {
		return
	}
	if ph.approachPath.missingOrDone() {
		current := b.closestNode(tx, e)
		egg := b.podium(tx, true)
		var targetNode int
		if player := dragonNearestPlayer(tx, e, egg.Vec3(), 128, false, nil); player != nil {
			aim := normalizeVec3(mgl64.Vec3{player.Position()[0], 0, player.Position()[2]})
			targetNode = b.closestNodeTo(tx, -aim[0]*40, 105, -aim[2]*40)
		} else {
			targetNode = b.closestNodeTo(tx, 40, float64(egg[1]), 0)
		}
		ph.approachPath = b.findPath(tx, current, targetNode, &egg)
		if ph.approachPath.valid {
			ph.approachPath.advance()
		}
	}
	navigate(tx.RegionRandom(), &ph.approachPath, &ph.approachTarget)
	if ph.approachPath.finished() {
		b.setPhase(tx, e, dragonLanding)
	}
}

// tickLanding ports DragonLandingPhase.doServerTick.
func (b *enderDragonBehaviour) tickLanding(e *Ent, tx *world.Tx) {
	ph := &b.ph
	if !ph.landingTarget.set {
		egg := b.podium(tx, true)
		ph.landingTarget = dragonTarget{mgl64.Vec3{float64(egg[0]), float64(egg[1]), float64(egg[2])}, true}
	}
	if ph.landingTarget.distanceSqr(e.Position()) < 1 {
		ph.flameCount = 0
		b.setPhase(tx, e, dragonSittingScanning)
	}
}

// tickSittingScanning ports DragonSittingScanningPhase.doServerTick: the
// dragon turns to the nearest player close by, roars at it after 25 ticks,
// and takes off after 100 without one, charging at one within 150 blocks.
func (b *enderDragonBehaviour) tickSittingScanning(e *Ent, tx *world.Tx) {
	ph := &b.ph
	ph.scanTime++
	pos := e.Position()
	target := dragonNearestPlayer(tx, e, pos, 20, true, nil)
	if target != nil {
		if ph.scanTime > 25 {
			b.setPhase(tx, e, dragonSittingAttacking)
			return
		}
		tp := target.Position()
		aim := normalizeVec3(mgl64.Vec3{tp[0] - pos[0], 0, tp[2] - pos[2]})
		yaw := float32(e.Rotation().Yaw())
		yawRad := yaw * float32(math.Pi/180)
		dir := normalizeVec3(mgl64.Vec3{float64(vanilla.Sin(float64(yawRad))), 0, -float64(vanilla.Cos(float64(yawRad)))})
		dot := float32(dir.Dot(aim))
		angle := float32(math.Acos(max(-1, min(1, float64(dot))))*180/math.Pi) + .5
		if angle < 0 || angle > 10 {
			head := b.parts[dragonPartHead]
			xd, zd := tp[0]-head[0], tp[2]-head[2]
			delta := mgl64.Clamp(wrapDegrees64(180-vanilla.Atan2(xd, zd)*180/float64(float32(math.Pi))-float64(yaw)), -100, 100)
			b.yRotA *= .8
			dist := float32(math.Sqrt(xd*xd+zd*zd)) + 1
			rotSpeed := dist
			if dist > 40 {
				dist = 40
			}
			b.yRotA += float32(delta) * (1.0 / dist / rotSpeed)
			e.data.Rot[0] = float64(yaw + b.yRotA)
		}
		return
	}
	if ph.scanTime >= 100 {
		target = dragonNearestPlayer(tx, e, pos, 150, true, nil)
		b.setPhase(tx, e, dragonTakeoff)
		if target != nil {
			b.setPhase(tx, e, dragonChargingPlayer)
			b.ph.chargeTarget = dragonTarget{target.Position(), true}
		}
	}
}

// tickSittingAttacking ports DragonSittingAttackingPhase.doServerTick.
func (b *enderDragonBehaviour) tickSittingAttacking(e *Ent, tx *world.Tx) {
	b.ph.attackTicks++
	if b.ph.attackTicks == 1 {
		r := tx.RegionRandom()
		tx.PlaySound(e.Position(), sound.Custom{Name: "entity.ender_dragon.growl", Volume: 2.5, Pitch: float64(0.8 + r.NextFloat()*0.3)})
	}
	if b.ph.attackTicks-1 >= 40 {
		b.setPhase(tx, e, dragonSittingFlaming)
	}
}

// tickSittingFlaming ports DragonSittingFlamingPhase.doServerTick: ten
// ticks in, the dragon breathes a cloud of dragon's breath before its head.
func (b *enderDragonBehaviour) tickSittingFlaming(e *Ent, tx *world.Tx) {
	ph := &b.ph
	ph.flameTicks++
	if ph.flameTicks >= 200 {
		if ph.flameCount >= 4 {
			b.setPhase(tx, e, dragonTakeoff)
		} else {
			b.setPhase(tx, e, dragonSittingScanning)
		}
		return
	}
	if ph.flameTicks != 10 {
		return
	}
	head, pos := b.parts[dragonPartHead], e.Position()
	look := normalizeVec3(mgl64.Vec3{head[0] - pos[0], 0, head[2] - pos[2]})
	x, z := head[0]+look[0]*5/2, head[2]+look[2]*5/2
	initialY := head[1] + .5
	y := initialY
	minY := tx.Range().Min()
	for {
		bl, loaded := tx.BlockLoaded(cube.Pos{int(math.Floor(x)), int(math.Floor(y)), int(math.Floor(z))})
		if !loaded {
			y = initialY
			break
		}
		if _, air := bl.(block.Air); !air {
			break
		}
		if y--; int(math.Floor(y)) < minY {
			y = initialY
			break
		}
	}
	y = math.Floor(y) + 1
	cloud := newCloud(world.EntitySpawnOpts{Position: mgl64.Vec3{x, y, z}}, AreaEffectCloudBehaviourConfig{
		Potion:             potion.Harming(),
		Radius:             5,
		RadiusUseGrowth:    -0.5,
		Duration:           200 * time.Second / 20,
		ReapplicationDelay: time.Second,
		WaitTime:           time.Second,
		DurationScale:      0.25,
		Owner:              e.H(),
		Particle:           CloudParticleDragonBreath,
	})
	ph.flame = tx.AddEntity(cloud).H()
}

// tickDying ports DragonDeathPhase.doServerTick: the dragon flies to the
// podium and dies once it is there.
func (b *enderDragonBehaviour) tickDying(e *Ent, tx *world.Tx) {
	ph := &b.ph
	ph.dyingTime++
	if ph.dyingTime%10 == 0 {
		r := tx.RegionRandom()
		offset := mgl64.Vec3{float64((r.NextFloat() - .5) * 8), 2 + float64((r.NextFloat()-.5)*4), float64((r.NextFloat() - .5) * 8)}
		tx.AddParticle(e.Position().Add(offset), particle.HugeExplosion{})
	}
	if !ph.dyingTarget.set {
		egg := b.podium(tx, false)
		ph.dyingTarget = dragonTarget{mgl64.Vec3{float64(egg[0]), float64(egg[1]), float64(egg[2])}, true}
	}
	if dist := ph.dyingTarget.distanceSqr(e.Position()); dist >= 100 && dist <= 22500 && !b.inWall {
		b.health.AddHealth(1 - b.health.Health())
	} else {
		b.health.AddHealth(-b.health.Health())
		world.BroadcastEntityState(tx, &enderDragon{Ent: e})
	}
}

// tickHovering holds the position where the dragon began hovering.
func (b *enderDragonBehaviour) tickHovering(e *Ent) {
	if !b.ph.hoverTarget.set {
		b.ph.hoverTarget = dragonTarget{e.Position(), true}
	}
}

// dragonNearestPlayer ports getNearestPlayer with the dragon's combat
// TargetingConditions: players it may attack, within the range from it if
// one is given, in its sight if asked, nearest to pos.
func dragonNearestPlayer(tx *world.Tx, dragon *Ent, pos mgl64.Vec3, maxRange float64, sight bool, selector func(world.Entity) bool) world.Entity {
	var nearest world.Entity
	best := math.MaxFloat64
	for p := range tx.Players() {
		if !canBeSeenAsEnemy(p) || (selector != nil && !selector(p)) {
			continue
		}
		if maxRange > 0 {
			// Visibility can only shorten the range, with a two-block floor.
			// Skip the armour snapshot for invisible players beyond it.
			dist := p.Position().Sub(pos).LenSqr()
			if limit := max(maxRange, 2); dist > limit*limit {
				continue
			}
			visible := max(maxRange*visibilityPercent(p), 2)
			if dist > visible*visible {
				continue
			}
		}
		if sight && !dragonSees(tx, dragon, p) {
			continue
		}
		if d := p.Position().Sub(pos).LenSqr(); d < best {
			nearest, best = p, d
		}
	}
	return nearest
}

// dragonSees ports LivingEntity.hasLineOfSight from the dragon's eyes.
func dragonSees(tx *world.Tx, dragon *Ent, target world.Entity) bool {
	pos := dragon.Position()
	return lineOfSight(tx, mgl64.Vec3{pos[0], pos[1] + dragonEyeHeight, pos[2]}, mgl64.Vec3{target.Position()[0], entityEyeY(target), target.Position()[2]})
}

func wrapDegrees64(v float64) float64 {
	v = math.Mod(v, 360)
	if v >= 180 {
		v -= 360
	}
	if v < -180 {
		v += 360
	}
	return v
}

func wrapDegrees32(v float32) float32 {
	v = float32(math.Mod(float64(v), 360))
	if v >= 180 {
		v -= 360
	}
	if v < -180 {
		v += 360
	}
	return v
}
