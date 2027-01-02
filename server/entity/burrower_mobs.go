package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

type silverfishType struct{}

var entitySilverfishType silverfishType
var silverfishAttributes = monsterAttributes{8, .25, 1}

type silverfish struct{ *speciesMob }

type silverfishState struct {
	monsterState
	friends silverfishWakeUpFriendsGoal
}

func NewSilverfish(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entitySilverfishType, entitySilverfishType)
}

func (silverfishType) EncodeEntity() string        { return "minecraft:silverfish" }
func (silverfishType) BBox(world.Entity) cube.BBox { return cube.Box(-.2, 0, -.2, .2, .3, .2) }
func (silverfish) SpeciesType() world.EntityType   { return entitySilverfishType }
func (m silverfish) s() *silverfishState           { return m.Behaviour().(*silverfishState) }

func (t silverfishType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &silverfish{&speciesMob{}}
	m.open(tx, h, d, t, m)
	return m
}

func (silverfishType) Apply(d *world.EntityData) {
	s := &silverfishState{}
	s.init(silverfishAttributes)
	d.Data = s
}

func (t silverfishType) DecodeNBT(n map[string]any, d *world.EntityData) {
	t.Apply(d)
	s := d.Data.(*silverfishState)
	s.decodeHostile(d, n)
}

func (silverfishType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*silverfishState)
	return s.encodeHostile(d, silverfishAttributes)
}

type endermiteType struct{}

var entityEndermiteType endermiteType
var endermiteAttributes = monsterAttributes{8, .25, 2}

type endermite struct{ *speciesMob }

type endermiteState struct {
	monsterState
}

func NewEndermite(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityEndermiteType, entityEndermiteType)
}

func (endermiteType) EncodeEntity() string        { return "minecraft:endermite" }
func (endermiteType) BBox(world.Entity) cube.BBox { return cube.Box(-.2, 0, -.2, .2, .3, .2) }
func (endermite) SpeciesType() world.EntityType   { return entityEndermiteType }

func (t endermiteType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &endermite{&speciesMob{}}
	m.open(tx, h, d, t, m)
	return m
}

func (endermiteType) Apply(d *world.EntityData) {
	s := &endermiteState{}
	s.init(endermiteAttributes)
	d.Data = s
}

func (t endermiteType) DecodeNBT(n map[string]any, d *world.EntityData) {
	t.Apply(d)
	s := d.Data.(*endermiteState)
	s.decodeHostile(d, n)
}

func (endermiteType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*endermiteState)
	return s.encodeHostile(d, endermiteAttributes)
}

func (m silverfish) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if m.Dead() || d < 0 {
		return 0, false
	}
	if damageAttacker(src) != nil || silverfishAlwaysTriggered(src) {
		// The goal also hears damage taken before the first tick.
		m.s().friends.notifyHurt()
	}
	return m.applyDamage(d, src)
}

func (s *silverfishState) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	if infestedHost(m.tx.Block(pos.Side(cube.FaceDown))) != nil {
		return 10
	}
	return monsterWalkTarget(m, pos)
}

func (s *silverfishState) Tick(e *Ent, _ *world.Tx) *Movement {
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.EyeHeight = s.speed, 16, .13
	return s.ai.Tick(e, monsterSelf(e, entitySilverfishType), s.registerGoals)
}

func (s *endermiteState) Tick(e *Ent, _ *world.Tx) *Movement {
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.EyeHeight = s.speed, 16, .13
	return s.ai.Tick(e, monsterSelf(e, entityEndermiteType), registerEndermiteGoals)
}

func (s *silverfishState) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(1, newFloatGoal(m))
	ai.Goals.Add(3, &s.friends)
	ai.Goals.Add(4, newMeleeAttackGoal(1, false))
	ai.Goals.Add(5, newSilverfishMergeWithStoneGoal())
	registerBurrowerTargets(ai)
}

func registerEndermiteGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(1, newFloatGoal(m))
	ai.Goals.Add(2, newMeleeAttackGoal(1, false))
	ai.Goals.Add(3, newWaterAvoidingRandomStrollGoal(1))
	ai.Goals.Add(7, newLookAtPlayerGoal(8))
	ai.Goals.Add(8, newRandomLookAroundGoal())
	registerBurrowerTargets(ai)
}

func registerBurrowerTargets(ai *MobAI) {
	hurt := newHurtByTargetGoal()
	hurt.AlertOthers = true
	ai.Targets.Add(1, hurt)
	ai.Targets.Add(2, newNearestAttackableTargetGoal(nil, true))
}

// infestedHost returns the infested block a silverfish turns a block into,
// or nil, as InfestedBlock.infestedStateByHost.
func infestedHost(b world.Block) world.Block {
	switch b := b.(type) {
	case block.Stone:
		if !b.Smooth {
			return block.InfestedStone{}
		}
	case block.Cobblestone:
		if !b.Mossy {
			return block.InfestedCobblestone{}
		}
	case block.StoneBricks:
		return block.InfestedStoneBricks{Type: b.Type}
	case block.Deepslate:
		return block.InfestedDeepslate{Axis: b.Axis}
	}
	return nil
}

// silverfishWakeUpFriendsGoal makes a hurt silverfish wake the silverfish
// in infested blocks around it, ported from Java's
// Silverfish.SilverfishWakeUpFriendsGoal.
type silverfishWakeUpFriendsGoal struct {
	goalFlags
	lookForFriends int
}

func (g *silverfishWakeUpFriendsGoal) notifyHurt() {
	if g.lookForFriends == 0 {
		g.lookForFriends = adjustedTickDelay(g, 20)
	}
}

func (g *silverfishWakeUpFriendsGoal) CanUse(*Mob) bool { return g.lookForFriends > 0 }

func (g *silverfishWakeUpFriendsGoal) Tick(m *Mob) {
	if g.lookForFriends--; g.lookForFriends > 0 {
		return
	}
	base := m.BlockPos()
	r := m.Random()
	next := func(off int) int {
		if off <= 0 {
			return 1 - off
		}
		return -off
	}
	for y := 0; y <= 5 && y >= -5; y = next(y) {
		for x := 0; x <= 10 && x >= -10; x = next(x) {
			for z := 0; z <= 10 && z >= -10; z = next(z) {
				pos := base.Add(cube.Pos{x, y, z})
				host, ok := infestedBlockHost(m.tx.Block(pos))
				if !ok {
					continue
				}
				if mobGriefingDisabled(m.tx) {
					m.tx.SetBlock(pos, host, nil)
				} else {
					breakBlockReleasingSilverfish(m.tx, pos)
				}
				if r.NextBoolean() {
					return
				}
			}
		}
	}
}

// infestedBlockHost returns the block an infested block hides in.
func infestedBlockHost(b world.Block) (world.Block, bool) {
	switch b := b.(type) {
	case block.InfestedStone:
		return block.Stone{}, true
	case block.InfestedCobblestone:
		return block.Cobblestone{}, true
	case block.InfestedStoneBricks:
		return block.StoneBricks{Type: b.Type}, true
	case block.InfestedDeepslate:
		return block.Deepslate{Axis: b.Axis}, true
	}
	return nil, false
}

// breakBlockReleasingSilverfish destroys an infested block, which releases
// its silverfish.
func breakBlockReleasingSilverfish(tx *world.Tx, pos cube.Pos) {
	b := tx.Block(pos)
	tx.SetBlock(pos, nil, nil)
	tx.AddParticle(pos.Vec3Centre(), particle.BlockBreak{Block: b})
	tx.AddEntity(NewSilverfish(world.EntitySpawnOpts{Position: pos.Vec3Middle()}))
}

// silverfishMergeWithStoneGoal makes an idle silverfish hide in stone,
// ported from Java's Silverfish.SilverfishMergeWithStoneGoal.
type silverfishMergeWithStoneGoal struct {
	*randomStrollGoal
	dir     cube.Face
	doMerge bool
}

func newSilverfishMergeWithStoneGoal() *silverfishMergeWithStoneGoal {
	g := newRandomStrollGoal(1)
	g.Interval = 10
	return &silverfishMergeWithStoneGoal{randomStrollGoal: g}
}

func (g *silverfishMergeWithStoneGoal) mergePos(m *Mob) cube.Pos {
	return cube.PosFromVec3(mgl64.Vec3{m.data.Pos[0], m.data.Pos[1] + .5, m.data.Pos[2]}).Side(g.dir)
}

func (g *silverfishMergeWithStoneGoal) CanUse(m *Mob) bool {
	if m.Target() != nil || !m.AI.nav.IsDone() {
		return false
	}
	r := m.Random()
	if !mobGriefingDisabled(m.tx) && r.NextInt(int32(reducedTickDelay(10))) == 0 {
		g.dir = cube.Face(r.NextInt(6))
		if infestedHost(m.tx.Block(g.mergePos(m))) != nil {
			g.doMerge = true
			return true
		}
	}
	g.doMerge = false
	return g.randomStrollGoal.CanUse(m)
}

func (g *silverfishMergeWithStoneGoal) CanContinueToUse(m *Mob) bool {
	return !g.doMerge && g.randomStrollGoal.CanContinueToUse(m)
}

func (g *silverfishMergeWithStoneGoal) Start(m *Mob) {
	if !g.doMerge {
		g.randomStrollGoal.Start(m)
		return
	}
	pos := g.mergePos(m)
	if infested := infestedHost(m.tx.Block(pos)); infested != nil {
		m.tx.SetBlock(pos, infested, nil)
		world.BroadcastEntityAction(m.tx, m.Self, SilverfishMergeAction{})
		_ = m.CloseIn(m.tx)
	}
}

// silverfishAlwaysTriggered reports if damage is in the
// always_triggers_silverfish damage type tag: magic.
func silverfishAlwaysTriggered(src world.DamageSource) bool {
	_, magic := src.(effect.InstantDamageSource)
	return magic
}
