package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// registerGoals ports Llama.registerGoals and the goals TraderLlama
// adds: trader llamas panic faster and defend their trader from those who
// hurt it, zombies and illagers.
func (b *llamaBehaviour) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(0, newFloatGoal(m))
	ai.Goals.Add(1, &runAroundLikeCrazyGoal{goalFlags: goalFlags{GoalMove}, mount: &b.mountBase})
	ai.Goals.Add(2, &llamaFollowCaravanGoal{goalFlags: goalFlags{GoalMove}, mount: b, speed: 2.1})
	ai.Goals.Add(3, newRangedAttackGoal(1.25, 40, 20, func(m *Mob, target world.Entity, _ float64) {
		(&Mount{Ent: m.Ent}).spit(m.tx, target)
	}))
	b.panic = newPanicGoal(1.2)
	ai.Goals.Add(3, b.panic)
	ai.Goals.Add(4, newBreedGoal(1))
	ai.Goals.Add(5, newTemptGoal(1.25, func(s item.Stack) bool { return itemNamed(s, "minecraft:hay_block") }, false))
	ai.Goals.Add(6, newFollowParentGoal(1))
	ai.Goals.Add(7, newWaterAvoidingRandomStrollGoal(.7))
	ai.Goals.Add(8, newLookAtPlayerGoal(6))
	ai.Goals.Add(9, newRandomLookAroundGoal())
	ai.Targets.Add(1, llamaHurtByTargetGoal{newHurtByTargetGoal(), b})
	// LlamaAttackWolfGoal spits at untamed wolves within a quarter of the
	// follow range it can reach.
	wolves := &nearestAttackableTargetGoal{targetGoal: newTargetGoal(false, true), RandomInterval: reducedTickDelay(16),
		IsType: func(e world.Entity) bool { return e.H().Type() == entityWolfType },
		Selector: func(_ *Mob, e world.Entity) bool {
			w, ok := e.(*Wolf)
			return ok && !w.Tamed()
		}}
	wolves.followScale = .25
	ai.Targets.Add(2, wolves)
	if b.species != traderLlamaType {
		return
	}
	b.panic = newPanicGoal(2)
	ai.Goals.Add(1, b.panic)
	ai.Targets.Add(1, &traderLlamaDefendTraderGoal{targetGoal: newTargetGoal(false, false), stamp: -1})
	ai.Targets.Add(2, newNearestAttackableTargetGoal(func(e world.Entity) bool {
		id := e.H().Type().EncodeEntity()
		return zombieClass[id] && id != "minecraft:zombified_piglin"
	}, true))
	ai.Targets.Add(2, newNearestAttackableTargetGoal(func(e world.Entity) bool {
		switch e.H().Type().EncodeEntity() {
		case "minecraft:pillager", "minecraft:vindicator", "minecraft:evoker", "minecraft:illusioner":
			return true
		}
		return false
	}, true))
}

func (m *Mount) llamaBehaviour() *llamaBehaviour {
	b, _ := m.Behaviour().(*llamaBehaviour)
	return b
}

// leashed reports whether the llama is on a lead.
func (m *Mount) leashed() bool { return m.HolderLeashID() != 0 }

// leashedToKnot reports whether the llama is tied to a fence.
func (m *Mount) leashedToKnot(tx *world.Tx) bool {
	id := m.HolderLeashID()
	if id == 0 {
		return false
	}
	e, ok := tx.EntityByUniqueID(id)
	knot, registered := DefaultRegistry.Lookup("minecraft:leash_knot")
	return ok && e.H() != nil && registered && e.H().Type() == knot
}

// llamaMount returns the llama behind a caravan link, or nil if it is gone.
func llamaMount(tx *world.Tx, h *world.EntityHandle) *Mount {
	if h == nil {
		return nil
	}
	e, ok := h.Entity(tx)
	if !ok {
		return nil
	}
	m := mountFromEntity(e)
	if m == nil || m.llamaBehaviour() == nil || m.Dead() {
		return nil
	}
	return m
}

// leaveCaravan ports Llama.leaveCaravan.
func (b *llamaBehaviour) leaveCaravan(tx *world.Tx) {
	if head := llamaMount(tx, b.caravanHead); head != nil {
		head.llamaBehaviour().caravanTail = nil
	}
	b.caravanHead = nil
}

// caravanLeashed ports LlamaFollowCaravanGoal.firstIsLeashed: whether a
// leashed llama leads the caravan of m within eight links.
func caravanLeashed(tx *world.Tx, m *Mount, depth int) bool {
	for ; depth <= 8; depth++ {
		head := llamaMount(tx, m.llamaBehaviour().caravanHead)
		if head == nil {
			return false
		}
		if head.leashed() {
			return true
		}
		m = head
	}
	return false
}

// spit ports Llama.spit: a llama spit flies from in front of the llama at a
// third of the target's height with an uncertainty of 10.
func (m *Mount) spit(tx *world.Tx, target world.Entity) {
	yaw := m.Rotation().Yaw() * math.Pi / 180
	width := m.H().Type().BBox(m).Width()
	origin := mgl64.Vec3{m.Position()[0] - (width+1)*.5*math.Sin(yaw), EyePosition(m)[1] - .1, m.Position()[2] + (width+1)*.5*math.Cos(yaw)}
	box := target.H().Type().BBox(target)
	d := mgl64.Vec3{target.Position()[0] - m.Position()[0], target.Position()[1] + box.Height()/3 - origin[1], target.Position()[2] - m.Position()[2]}
	d[1] += math.Hypot(d[0], d[2]) * .2
	if d.Len() == 0 {
		return
	}
	tx.AddEntity(NewLlamaSpit(world.EntitySpawnOpts{Position: origin, Velocity: shootVelocity(randomOf(tx, m), d, 1.5, 10)}, m))
	tx.PlaySound(m.Position(), sound.Event{Name: "spit", Entity: m.H().Type().EncodeEntity()})
	m.llamaBehaviour().didSpit = true
}

// shootVelocity ports Projectile.getMovementToShoot: the direction, spread
// by a triangular distribution growing with the uncertainty, at the power
// passed.
func shootVelocity(r *vanilla.Random, d mgl64.Vec3, power, uncertainty float64) mgl64.Vec3 {
	spread := .0172275 * uncertainty
	triangle := func() float64 { return spread * (r.NextDouble() - r.NextDouble()) }
	return d.Normalize().Add(mgl64.Vec3{triangle(), triangle(), triangle()}).Mul(power)
}

// llamaFollowCaravanGoal ports LlamaFollowCaravanGoal: a free llama joins
// the end of a caravan within nine blocks, or starts one behind a leashed
// llama, as long as a leashed llama leads it, and walks up to two blocks
// behind the llama ahead of it.
type llamaFollowCaravanGoal struct {
	goalFlags
	mount     *llamaBehaviour
	speed     float64
	distCheck int
}

func (g *llamaFollowCaravanGoal) CanUse(m *Mob) bool {
	b := g.mount
	self := &Mount{Ent: m.Ent}
	if self.leashed() || b.caravanHead != nil {
		return false
	}
	var closest *Mount
	best := math.MaxFloat64
	box := m.BBox().GrowVec3(mgl64.Vec3{9, 4, 9})
	for _, pass := range [2]func(*Mount) bool{
		func(o *Mount) bool { return o.llamaBehaviour().caravanHead != nil },
		func(o *Mount) bool { return o.leashed() },
	} {
		for e := range m.tx.EntitiesWithin(box) {
			o := mountFromEntity(e)
			if o == nil || e.H() == m.H() || o.llamaBehaviour() == nil || o.llamaBehaviour().caravanTail != nil || !pass(o) {
				continue
			}
			if d := m.DistanceToSqr(e); d <= best {
				closest, best = o, d
			}
		}
		if closest != nil {
			break
		}
	}
	if closest == nil || best < 4 || !closest.leashed() && !caravanLeashed(m.tx, closest, 1) {
		return false
	}
	b.caravanHead = closest.H()
	closest.llamaBehaviour().caravanTail = m.H()
	return true
}

func (g *llamaFollowCaravanGoal) CanContinueToUse(m *Mob) bool {
	b := g.mount
	head := llamaMount(m.tx, b.caravanHead)
	if head == nil || !caravanLeashed(m.tx, &Mount{Ent: m.Ent}, 0) {
		return false
	}
	if m.DistanceToSqr(head) > 676 {
		if g.speed <= 3 {
			g.speed *= 1.2
			g.distCheck = reducedTickDelay(40)
			return true
		}
		if g.distCheck == 0 {
			return false
		}
	}
	if g.distCheck > 0 {
		g.distCheck--
	}
	return true
}

func (g *llamaFollowCaravanGoal) Stop(m *Mob) {
	g.mount.leaveCaravan(m.tx)
	g.speed = 2.1
}

func (g *llamaFollowCaravanGoal) Tick(m *Mob) {
	head := llamaMount(m.tx, g.mount.caravanHead)
	if head == nil || (&Mount{Ent: m.Ent}).leashedToKnot(m.tx) {
		return
	}
	d := head.Position().Sub(m.data.Pos)
	if d.Len() == 0 {
		return
	}
	to := m.data.Pos.Add(d.Normalize().Mul(math.Max(d.Len()-2, 0)))
	m.AI.nav.MoveToPos(m, to[0], to[1], to[2], g.speed)
}

// llamaHurtByTargetGoal ports Llama.LlamaHurtByTargetGoal: a llama spits at
// whoever hurt it once and leaves it be.
type llamaHurtByTargetGoal struct {
	*hurtByTargetGoal
	mount *llamaBehaviour
}

func (g llamaHurtByTargetGoal) CanContinueToUse(m *Mob) bool {
	if g.mount.didSpit {
		g.mount.didSpit = false
		return false
	}
	return g.hurtByTargetGoal.CanContinueToUse(m)
}

// traderLlamaDefendTraderGoal ports
// TraderLlama.TraderLlamaDefendWanderingTraderGoal: a trader llama targets
// whoever hurt the wandering trader holding its lead.
type traderLlamaDefendTraderGoal struct {
	targetGoal
	attacker *world.EntityHandle
	stamp    int64
}

func (g *traderLlamaDefendTraderGoal) CanUse(m *Mob) bool {
	trader, ok := leashedTrader(m.Ent, m.tx)
	if !ok {
		return false
	}
	attacker, stamp := ownerLastHurtBy(m.tx, trader)
	if attacker == nil || stamp == g.stamp || !g.canAttack(m, attacker, forCombat()) {
		return false
	}
	g.attacker = attacker.H()
	return true
}

func (g *traderLlamaDefendTraderGoal) Start(m *Mob) {
	if attacker, ok := g.attacker.Entity(m.tx); ok {
		m.SetTarget(attacker)
	}
	if trader, ok := leashedTrader(m.Ent, m.tx); ok {
		if attacker, stamp := ownerLastHurtBy(m.tx, trader); attacker != nil {
			g.stamp = stamp
		}
	}
	g.start()
}

func (g *traderLlamaDefendTraderGoal) CanContinueToUse(m *Mob) bool { return g.canContinue(m) }

func (g *traderLlamaDefendTraderGoal) Stop(m *Mob) { g.stop(m) }
