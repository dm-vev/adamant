package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// lastHurtMobOf returns the living entity an entity last hurt and when.
func lastHurtMobOf(e world.Entity) (world.Entity, int64) {
	return ownerLastHurtMob(e)
}

// targetSet ports Fox.setTarget: a fox that loses its target stops
// defending.
func (s *foxState) targetSet(_ *Mob, target world.Entity) {
	if target == nil && s.defending {
		s.defending = false
	}
}

// doHurtTarget ports Mob.doHurtTarget for foxes, which bite for 2 damage.
func (s *foxState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	if _, hurt := l.Hurt(2, AttackDamageSource{Attacker: m.Self}); !hurt {
		return false
	}
	l.KnockBack(m.data.Pos, .4, .4)
	return true
}

// pathClear ports Fox.isPathClear: nothing but replaceable blocks lies in
// the three blocks above the line from the fox to its target.
func pathClear(m *Mob, target world.Entity) bool {
	tp := target.Position()
	zdiff, xdiff := tp[2]-m.data.Pos[2], tp[0]-m.data.Pos[0]
	slope := zdiff / xdiff
	for i := range 6 {
		z := 0.0
		if slope != 0 {
			z = zdiff * float64(float32(i)/6)
		}
		x := xdiff * float64(float32(i)/6)
		if slope != 0 {
			x = z / slope
		}
		for j := 1; j < 4; j++ {
			pos := cube.PosFromVec3(mgl64.Vec3{m.data.Pos[0] + x, m.data.Pos[1] + float64(j), m.data.Pos[2] + z})
			bl, loaded := m.tx.BlockLoaded(pos)
			if !loaded {
				return false
			}
			if r, ok := bl.(block.Replaceable); !ok || !r.ReplaceableBy(block.Stone{}) {
				return false
			}
		}
	}
	return true
}

// foxFaceplantGoal ports FaceplantGoal: a fox that dove into snow stays
// stuck for a second.
type foxFaceplantGoal struct {
	goalFlags
	fox       *foxState
	countdown int
}

func (g *foxFaceplantGoal) CanUse(*Mob) bool { return g.fox.faceplanted }

func (g *foxFaceplantGoal) CanContinueToUse(m *Mob) bool { return g.CanUse(m) && g.countdown > 0 }

func (g *foxFaceplantGoal) Start(*Mob) { g.countdown = adjustedTickDelay(g, 40) }

func (g *foxFaceplantGoal) Stop(*Mob) { g.fox.faceplanted = false }

func (g *foxFaceplantGoal) Tick(*Mob) { g.countdown-- }

// foxStalkPreyGoal ports StalkPreyGoal: a fox creeps up on a chicken or
// rabbit and crouches six blocks away, ready to pounce.
type foxStalkPreyGoal struct {
	goalFlags
	fox *foxState
}

func (g *foxStalkPreyGoal) CanUse(m *Mob) bool {
	s := g.fox
	if s.sleeping {
		return false
	}
	target := m.Target()
	return target != nil && entityAlive(target) && (target.H().Type() == entityChickenType || target.H().Type() == entityRabbitType) &&
		m.DistanceToSqr(target) > 36 && !s.crouching && !s.interested && !m.AI.jumping
}

func (g *foxStalkPreyGoal) Start(*Mob) { g.fox.sitting, g.fox.faceplanted = false, false }

func (g *foxStalkPreyGoal) Stop(m *Mob) {
	s := g.fox
	if target := m.Target(); target != nil && pathClear(m, target) {
		s.interested, s.crouching = true, true
		m.AI.nav.Stop()
		m.AI.look.SetLookAtEntityWith(target, m.AI.MaxHeadYaw, m.AI.MaxHeadPitch)
		return
	}
	s.interested, s.crouching = false, false
}

func (g *foxStalkPreyGoal) Tick(m *Mob) {
	target := m.Target()
	if target == nil {
		return
	}
	m.AI.look.SetLookAtEntityWith(target, m.AI.MaxHeadYaw, m.AI.MaxHeadPitch)
	if m.DistanceToSqr(target) <= 36 {
		g.fox.interested, g.fox.crouching = true, true
		m.AI.nav.Stop()
	} else {
		m.AI.nav.MoveToEntity(m, target, 1.5)
	}
}

// foxPounceGoal ports FoxPounceGoal: a fully crouched fox with a clear path
// leaps at its prey, biting it on landing, and dives head first into snow.
type foxPounceGoal struct {
	goalFlags
	fox *foxState
}

func (g *foxPounceGoal) CanUse(m *Mob) bool {
	s := g.fox
	if s.crouchAmount != 5 {
		return false
	}
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	if !pathClear(m, target) {
		m.AI.nav.CreatePathToEntity(m, target, 0)
		s.crouching, s.interested = false, false
		return false
	}
	return true
}

func (g *foxPounceGoal) CanContinueToUse(m *Mob) bool {
	target := m.Target()
	if target == nil || !entityAlive(target) {
		return false
	}
	yd := m.data.Vel[1]
	return (yd*yd >= .05 || math.Abs(m.data.Rot.Pitch()) >= 15 || !m.OnGround()) && !g.fox.faceplanted
}

func (g *foxPounceGoal) IsInterruptable() bool { return false }

func (g *foxPounceGoal) Start(m *Mob) {
	s := g.fox
	m.AI.jumping = true
	s.pouncing, s.interested = true, false
	if target := m.Target(); target != nil {
		m.AI.look.SetLookAtEntityWith(target, 60, 30)
		uv := target.Position().Sub(m.data.Pos)
		if uv.Len() > 0 {
			uv = uv.Normalize()
		}
		m.data.Vel = m.data.Vel.Add(mgl64.Vec3{uv[0] * .8, .9, uv[2] * .8})
	}
	m.AI.nav.Stop()
}

func (g *foxPounceGoal) Stop(*Mob) {
	s := g.fox
	s.crouching, s.crouchAmount, s.interested, s.pouncing = false, 0, false, false
}

func (g *foxPounceGoal) Tick(m *Mob) {
	s := g.fox
	target := m.Target()
	if target != nil {
		m.AI.look.SetLookAtEntityWith(target, 60, 30)
	}
	if !s.faceplanted {
		v := m.data.Vel
		if v[1]*v[1] < .03 && m.data.Rot.Pitch() != 0 {
			m.data.Rot[1] = rotlerpDelta(.2, m.data.Rot.Pitch(), 0)
		} else {
			direction := math.Hypot(v[0], v[2])
			bias := 1.0
			if m.AI.jumping && v[1] > 0 {
				bias = 6.5
			}
			biasedY := v[1] * bias
			if l := math.Hypot(direction, biasedY); l > 1e-5 {
				sign := 1.0
				if -biasedY < 0 {
					sign = -1
				} else if biasedY == 0 {
					sign = 0
				}
				m.data.Rot[1] = sign * math.Acos(direction/l) * 180 / math.Pi
			}
		}
	}
	if target != nil && math.Sqrt(m.DistanceToSqr(target)) <= 2 {
		m.doHurtTarget(target)
	} else if m.data.Rot.Pitch() > 0 && m.OnGround() && float32(m.data.Vel[1]) != 0 {
		if bl, loaded := m.tx.BlockLoaded(m.BlockPos()); loaded {
			if _, snow := bl.(block.SnowLayer); snow {
				m.data.Rot[1] = 60
				m.SetTarget(nil)
				s.faceplanted = true
			}
		}
	}
}

// rotlerpDelta ports Mth.rotLerp: a fraction of the way from a to b.
func rotlerpDelta(f, a, b float64) float64 {
	d := math.Mod(b-a+540, 360) - 180
	return a + f*d
}

// foxMeleeAttackGoal ports FoxMeleeAttackGoal: a fox only bites standing
// up.
type foxMeleeAttackGoal struct {
	*meleeAttackGoal
	fox *foxState
}

func (g foxMeleeAttackGoal) CanUse(m *Mob) bool {
	s := g.fox
	return !s.sitting && !s.sleeping && !s.crouching && !s.faceplanted && g.meleeAttackGoal.CanUse(m)
}

func (g foxMeleeAttackGoal) Start(m *Mob) {
	g.fox.interested = false
	g.meleeAttackGoal.Start(m)
}

// foxEatBerriesGoal ports FoxEatBerriesGoal: a fox walks to a sweet berry
// bush with berries or glow berries within twelve blocks, sniffing, waits
// two seconds and picks them.
type foxEatBerriesGoal struct {
	blockVisit
	fox         *foxState
	ticksWaited int
}

func (g *foxEatBerriesGoal) Flags() GoalFlag { return GoalMove | GoalJump }

func (g *foxEatBerriesGoal) valid(m *Mob, pos cube.Pos) bool {
	bl, loaded := m.tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	switch b := bl.(type) {
	case block.SweetBerries:
		return b.Growth >= 2
	case block.CaveVines:
		return b.HasBerries()
	}
	return false
}

func (g *foxEatBerriesGoal) CanUse(m *Mob) bool {
	return !g.fox.sleeping && g.search(m, 12, 0, 1, 0, g.valid)
}

func (g *foxEatBerriesGoal) CanContinueToUse(m *Mob) bool {
	return g.canStay(m, g.valid)
}

func (g *foxEatBerriesGoal) RequiresUpdateEveryTick() bool { return true }

func (g *foxEatBerriesGoal) Start(m *Mob) {
	g.ticksWaited = 0
	g.fox.sitting = false
	g.start(m, 1.2)
}

func (g *foxEatBerriesGoal) Tick(m *Mob) {
	if g.reached {
		if g.ticksWaited >= 40 {
			g.pick(m)
		} else {
			g.ticksWaited++
		}
	} else if m.Random().NextFloat() < .05 {
		m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.fox.sniff", Volume: 1, Pitch: 1})
	}
	g.tick(m, 1.2, 2, 100)
}

// pick ports FoxEatBerriesGoal.onReachedTarget: the fox takes a berry into
// its mouth and leaves the rest of the berries of the bush on the ground.
func (g *foxEatBerriesGoal) pick(m *Mob) {
	if mobGriefingDisabled(m.tx) {
		return
	}
	bl, loaded := m.tx.BlockLoaded(g.pos)
	if !loaded {
		return
	}
	switch b := bl.(type) {
	case block.SweetBerries:
		count := 1 + int(m.Random().NextInt(2))
		if b.Growth == 3 {
			count++
		}
		if g.fox.held.Empty() {
			g.fox.held = item.NewStack(block.SweetBerries{}, 1)
			count--
			m.updateState()
		}
		if count > 0 {
			m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: g.pos.Vec3Centre()}, item.NewStack(block.SweetBerries{}, count)))
		}
		m.tx.PlaySound(g.pos.Vec3Centre(), sound.Custom{Name: "block.sweet_berry_bush.pick_berries", Volume: 1, Pitch: 1})
		b.Growth = 1
		m.tx.SetBlock(g.pos, b, nil)
		m.tx.EmitGameEvent(world.GameEventBlockChange, g.pos.Vec3Centre(), world.GameEventContext{Source: m.Self})
	case block.CaveVines:
		b.PickBerries(g.pos, m.tx)
	}
}

// foxSearchForItemsGoal ports FoxSearchForItemsGoal: a fox with nothing in
// its mouth walks to an item within eight blocks.
type foxSearchForItemsGoal struct {
	goalFlags
	fox *foxState
}

// readyGroundItem checks the exact zero delay used by foxes and pandas.
// pickableItem also permits negative delays and rejects empty stacks.
func readyGroundItem(e world.Entity) (*ItemBehaviour, bool) {
	i, ok := e.(*Ent)
	if !ok || i.H().Type() != ItemType {
		return nil, false
	}
	b, ok := i.Behaviour().(*ItemBehaviour)
	return b, ok && b.pickupDelay == 0
}

// items returns the item entities within eight blocks a fox may pick up.
func (g *foxSearchForItemsGoal) items(m *Mob) []world.Entity {
	var items []world.Entity
	for e := range m.tx.EntitiesWithin(m.BBox().Grow(8)) {
		if _, ok := readyGroundItem(e); ok {
			items = append(items, e)
		}
	}
	return items
}

func (g *foxSearchForItemsGoal) CanUse(m *Mob) bool {
	s := g.fox
	if !s.held.Empty() || m.Target() != nil {
		return false
	}
	if attacker, _ := m.LastHurtBy(); attacker != nil {
		return false
	}
	if !s.canMove() || m.Random().NextInt(int32(reducedTickDelay(10))) != 0 {
		return false
	}
	return len(g.items(m)) > 0
}

func (g *foxSearchForItemsGoal) Start(m *Mob) {
	if items := g.items(m); len(items) > 0 {
		m.AI.nav.MoveToEntity(m, items[0], 1.2)
	}
}

func (g *foxSearchForItemsGoal) Tick(m *Mob) {
	if items := g.items(m); g.fox.held.Empty() && len(items) > 0 {
		m.AI.nav.MoveToEntity(m, items[0], 1.2)
	}
}

// foxDefendTrustedTargetGoal ports DefendTrustedTargetGoal: a fox defends a
// player it trusts from whatever hurt it.
type foxDefendTrustedTargetGoal struct {
	*nearestAttackableTargetGoal
	fox       *foxState
	attacker  *world.EntityHandle
	trusted   *world.EntityHandle
	timestamp int64
}

func (g *foxDefendTrustedTargetGoal) CanUse(m *Mob) bool {
	if g.RandomInterval > 0 && m.Random().NextInt(int32(g.RandomInterval)) != 0 {
		return false
	}
	for _, id := range g.fox.trusted {
		for p := range m.tx.Players() {
			if p.H().UUID().String() != id {
				continue
			}
			attacker, ts := ownerLastHurtBy(m.tx, p)
			g.trusted = p.H()
			if ts == g.timestamp || !g.canAttack(m, attacker, g.conditions(m)) {
				return false
			}
			g.attacker = attacker.H()
			return true
		}
	}
	return false
}

func (g *foxDefendTrustedTargetGoal) Start(m *Mob) {
	if attacker, ok := g.attacker.Entity(m.tx); ok {
		m.SetTarget(attacker)
		g.target = attacker.H()
	}
	if trusted, ok := g.trusted.Entity(m.tx); ok {
		_, g.timestamp = ownerLastHurtBy(m.tx, trusted)
	}
	m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.fox.aggro", Volume: 1, Pitch: 1})
	g.fox.defending, g.fox.sleeping = true, false
	g.start()
}
