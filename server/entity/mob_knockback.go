package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// knockBackable is a living entity that may be knocked back.
type knockBackable interface {
	world.Entity
	Velocity() mgl64.Vec3
	SetVelocity(mgl64.Vec3)
	OnGround() bool
}

// knockBack ports LivingEntity.knockback for an entity with the knockback
// resistance entityKnockbackResistance finds.
func knockBack(e knockBackable, src mgl64.Vec3, force, height float64) {
	knockBackResisted(e, src, force, height, entityKnockbackResistance(e))
}

// knockBackResisted ports LivingEntity.knockback: the resistance takes off its
// share of the push, the entity keeps half its speed and is pushed away from
// src, and it is lifted up to the height only if it stands on the ground.
func knockBackResisted(e knockBackable, src mgl64.Vec3, force, height, resistance float64) {
	if !isFiniteFloat(force) || !isFiniteFloat(height) || !isFiniteFloat(resistance) || !isFiniteVec3(src) {
		return
	}
	pos := e.Position()
	if !isFiniteVec3(pos) {
		return
	}
	scale := 1 - min(1, max(0, resistance))
	if force*scale <= 0 && height*scale <= 0 {
		return
	}
	xd, zd := pos[0]-src[0], pos[2]-src[2]
	distSq := xd*xd + zd*zd
	if r := knockBackRandom(e); r != nil {
		for i := 0; i < 16 && distSq < 1e-5; i++ {
			xd, zd = (r.NextDouble()-r.NextDouble())*.01, (r.NextDouble()-r.NextDouble())*.01
			distSq = xd*xd + zd*zd
		}
	}
	if distSq < 1e-5 {
		xd, zd = 0.01, 0
		distSq = xd * xd
	}
	l := math.Sqrt(distSq)
	if !isFiniteFloat(l) || l <= 0 {
		return
	}
	push := force * scale
	v := e.Velocity()
	if !isFiniteVec3(v) {
		v = zeroVec3
	}
	y := v[1]
	if e.OnGround() {
		y = math.Min(height, v[1]/2+height*scale)
	}
	next := mgl64.Vec3{v[0]/2 + xd/l*push, y, v[2]/2 + zd/l*push}
	if !isFiniteVec3(next) {
		return
	}
	e.SetVelocity(next)
}

// entityKnockbackResistance returns the knockback resistance attribute of an
// entity.
func entityKnockbackResistance(e world.Entity) float64 {
	if k, ok := e.(interface{ KnockbackResistance() float64 }); ok {
		return k.KnockbackResistance()
	}
	if a, ok := e.(interface{ Armour() *inventory.Armour }); ok {
		return a.Armour().KnockBackResistance()
	}
	return 0
}

// knockBackRandom returns the random stream of an entity that is knocked back,
// its mob's, as LivingEntity.knockback draws from the random of the entity.
func knockBackRandom(e knockBackable) *vanilla.Random {
	p, ok := e.(interface{ currentTx() *world.Tx })
	if !ok {
		return nil
	}
	tx := p.currentTx()
	if tx == nil {
		return nil
	}
	return randomOf(tx, e)
}
