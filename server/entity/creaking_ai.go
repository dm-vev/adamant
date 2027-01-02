package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func (s *creakingState) mobAI() *MobAI { return &s.ai }
func (s *creakingState) brain() *brain { return s.br }

// Tick ports Creaking.tick and aiStep: a creaking whose heart no longer
// protects it dies, and one a player looks at freezes.
func (s *creakingState) Tick(e *Ent, tx *world.Tx) *Movement {
	c := &creaking{Ent: e}
	if s.lastHurtByPlayerMemoryTime > 0 {
		s.lastHurtByPlayerMemoryTime--
	} else {
		s.lastHurtByPlayer = uuid.Nil
	}
	if s.bound && !s.tearingDown {
		dimensionMatches := true
		if s.homeDimensionSet {
			id, ok := world.DimensionID(tx.World().Dimension())
			dimensionMatches = ok && int32(id) == s.homeDimension
		}
		if !dimensionMatches || !(block.CreakingHeart{}).IsCreakingProtector(s.home, tx, e.H()) {
			s.health.AddHealth(-s.health.Health())
		}
	}
	if s.health.Health() <= 0 && !s.tearingDown {
		// LivingEntity.tickDeath.
		if s.deathTicks == 0 {
			c.viewAction(DeathAction{})
		}
		s.deathTicks++
		if s.deathTicks >= 20 {
			s.dead = true
			_ = e.CloseIn(tx)
			return nil
		}
	} else if s.tearingDown {
		// Creaking.tickDeath.
		s.deathTicks++
		if s.deathTicks > 45 {
			s.tearDown(e, tx)
			return nil
		}
	}
	// Creaking.createAttributes.
	s.ai.MovementSpeed, s.ai.FollowRange, s.ai.StepHeight, s.ai.EyeHeight = s.speed, 32, 1.0625, float64(float32(2.3))
	if s.swayTicks > 0 {
		if s.swayTicks--; s.swayTicks == 0 {
			e.updateState()
		}
	}
	if s.attackTicks > 0 {
		s.attackTicks--
	}
	if s.ai.started && s.health.Health() > 0 {
		s.updateCanMove(s.ai.Mob(e, c))
	}
	return s.ai.Tick(e, c, func(m *Mob) {
		m.AI.nav.SetCanFloat(true)
		m.AI.nav.SetCanPassDoors(true)
		// Creaking.CreakingPathNavigation pauses while the creaking is
		// frozen, and its HomeNodeEvaluator keeps it within 32 blocks of
		// its heart.
		m.AI.nav.Paused = func() bool { return !s.canMove }
		m.AI.nav.SetBlocked(func(m *Mob, pos cube.Pos) bool {
			if !s.bound {
				return false
			}
			d := distSqrPos(s.home, pos)
			return d > 1024 && d >= distSqrPos(s.home, m.BlockPos())
		})
		m.AI.moveOverride, m.AI.lookOverride = creakingMoveControl{s}, creakingLookControl{s}
		if s.bound {
			// Creaking.setTransient.
			m.AI.SetPathfindingMalus(PathDamaging, 8)
			m.AI.SetPathfindingMalus(PathPowderSnow, 8)
			m.AI.SetPathfindingMalus(PathLava, 8)
			m.AI.SetPathfindingMalus(PathFire, 0)
			m.AI.SetPathfindingMalus(PathFireInNeighbour, 0)
		}
	})
}

// updateCanMove ports the part of Creaking.aiStep that freezes a creaking a
// player looks at and lets it move again once nobody does.
func (s *creakingState) updateCanMove(m *Mob) {
	now := s.checkCanMove(m)
	if now == s.canMove {
		return
	}
	m.tx.EmitGameEvent(world.GameEventEntityAction, m.data.Pos, world.GameEventContext{Source: m.Self})
	if now {
		playCreakingSound(m.Ent, m.tx, "unfreeze")
	} else {
		m.StopInPlace()
		playCreakingSound(m.Ent, m.tx, "freeze")
	}
	s.canMove = now
	m.updateState()
}

// checkCanMove ports Creaking.checkCanMove: a creaking stays still while a
// player it may attack looks at it, and wakes up when one looks at it within
// twelve blocks.
func (s *creakingState) checkCanMove(m *Mob) bool {
	players := creakingNearestPlayers(m)
	if len(players) == 0 {
		if s.active {
			s.deactivate(m)
		}
		return true
	}
	potential := false
	for _, p := range players {
		if !m.CanAttack(p) {
			continue
		}
		potential = true
		if (!s.active || !creakingDisguise(p)) && creakingLookingAt(m.Ent, p, m.tx) {
			if s.active {
				return false
			}
			if p.Position().Sub(m.data.Pos).LenSqr() < 144 {
				s.activate(m, p)
				return false
			}
		}
	}
	if !potential && s.active {
		s.deactivate(m)
	}
	return true
}

// creakingNearestPlayers returns the players of the NEAREST_PLAYERS memory.
func creakingNearestPlayers(m *Mob) []world.Entity {
	v, _ := m.brain().get(memNearestPlayers)
	handles, _ := v.([]*world.EntityHandle)
	players := make([]world.Entity, 0, len(handles))
	for _, h := range handles {
		if p, ok := h.Entity(m.tx); ok {
			players = append(players, p)
		}
	}
	return players
}

// activate ports Creaking.activate: the creaking attacks the player that
// looked at it.
func (s *creakingState) activate(m *Mob, p world.Entity) {
	m.brain().setEntity(memAttackTarget, p)
	m.tx.EmitGameEvent(world.GameEventEntityAction, m.data.Pos, world.GameEventContext{Source: m.Self})
	playCreakingSoundAt(m.Ent, m.tx, "mob.warning", m.data.Pos.Add(mgl64.Vec3{0, 2.295, 0}))
	playCreakingSoundAt(m.Ent, m.tx, "stare", m.data.Pos.Add(mgl64.Vec3{0, 2.295, 0}))
	playCreakingSound(m.Ent, m.tx, "activate")
	s.setActive(m, true)
}

// deactivate ports Creaking.deactivate.
func (s *creakingState) deactivate(m *Mob) {
	m.brain().erase(memAttackTarget)
	m.tx.EmitGameEvent(world.GameEventEntityAction, m.data.Pos, world.GameEventContext{Source: m.Self})
	playCreakingSound(m.Ent, m.tx, "deactivate")
	s.setActive(m, false)
}

func (s *creakingState) setActive(m *Mob, active bool) {
	if s.active != active {
		s.active = active
		m.updateState()
	}
}

// customServerAiStep ports Creaking.customServerAiStep and
// CreakingAi.updateActivity: a frozen creaking idles.
func (s *creakingState) customServerAiStep(m *Mob) {
	s.br.tick(m)
	if !s.canMove {
		s.br.useDefaultActivity()
		return
	}
	s.br.setActiveToFirstValid(activityFight, activityIdle)
}

// doHurtTarget ports Creaking.doHurtTarget.
func (s *creakingState) doHurtTarget(m *Mob, target world.Entity) bool {
	l, ok := target.(Living)
	if !ok {
		return false
	}
	s.attackTicks = 15
	playCreakingSound(m.Ent, m.tx, "attack")
	_, hurt := l.Hurt(3, AttackDamageSource{Attacker: m.Self})
	return hurt
}

// walkTargetValue ports Creaking.getWalkTargetValue: a creaking cares not
// where it walks.
func (s *creakingState) walkTargetValue(*Mob, cube.Pos) float64 { return 0 }

// tickJumpControl ports Creaking.CreakingJumpControl: a frozen creaking does
// not jump.
func (s *creakingState) tickJumpControl(m *Mob) {
	if s.canMove {
		m.AI.jump.tick(m)
		return
	}
	m.AI.jumping = false
}

// creakingMoveControl ports Creaking.CreakingMoveControl.
type creakingMoveControl struct{ s *creakingState }

func (c creakingMoveControl) tick(m *Mob) {
	if c.s.canMove {
		m.AI.move.tick(m)
	}
}

// creakingLookControl ports Creaking.CreakingLookControl.
type creakingLookControl struct{ s *creakingState }

func (c creakingLookControl) tick(m *Mob) {
	if c.s.canMove {
		m.AI.look.tick(m)
	}
}

// newCreakingBrain ports CreakingAi and the brain provider of Creaking.
func newCreakingBrain(s *creakingState) *brain {
	br := newBrain(nearestLivingEntitySensor{}, playerSensor{})
	swim := newSwim(.8)
	swimExtra := swim.checkExtra
	swim.checkExtra = func(m *Mob) bool { return s.canMove && (swimExtra == nil || swimExtra(m)) }
	br.addActivity(activityCore, 0, swim, newLookAtTargetSink(45, 90), newMoveToTargetSink(150, 250, nil))
	br.addActivity(activityIdle, 10,
		newStartAttacking(func(*Mob) bool { return s.active }, func(m *Mob) world.Entity {
			return m.brain().entity(m, memNearestVisibleAttackablePlayer)
		}),
		newSetEntityLookTargetSometimes(nil, 8, uniformInt{30, 60}),
		newRunOne(nil,
			weightedBehavior{newRandomStroll(float64(float32(.3)), true), 2},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(float64(float32(.3))), 3), 2},
			weightedBehavior{newDoNothing(30, 60), 1},
		),
	)
	br.addActivityWith(activityFight, []prioritizedBehavior{
		{10, newSetWalkTargetFromAttackTargetIfTargetOutOfReach(constSpeed(1))},
		{10, newTriggerIf(func(*Mob) bool { return s.canMove }, newMeleeAttack(40))},
		{10, newStopAttackingIfTargetInvalid(func(m *Mob, t world.Entity) bool { return !creakingTargetReachable(m, t) }, nil, false)},
	}, []memoryCondition{{memAttackTarget, memPresent}}, nil)
	return br
}

// creakingTargetReachable ports CreakingAi.isAttackTargetStillReachable: the
// target is one of the players the creaking sees and may attack.
func creakingTargetReachable(m *Mob, t world.Entity) bool {
	v, ok := m.brain().get(memNearestVisibleAttackablePlayers)
	if !ok || !isPlayerEntity(t) {
		return false
	}
	for _, h := range v.([]*world.EntityHandle) {
		if h == t.H() {
			return true
		}
	}
	return false
}

func creakingDisguise(p world.Entity) bool {
	if disguise, ok := p.(interface{ WearingCreakingDisguise() bool }); ok {
		return disguise.WearingCreakingDisguise()
	}
	return false
}

// creakingLookingAt ports LivingEntity.isLookingAtMe for Creaking.checkCanMove:
// the player looks at the eyes, the feet or the middle of the creaking and
// sees it.
func creakingLookingAt(e *Ent, p world.Entity, tx *world.Tx) bool {
	view, ok := p.(interface {
		Rotation() cube.Rotation
		EyeHeight() float64
	})
	if !ok {
		return false
	}
	direction := view.Rotation().Vec3()
	playerPos := p.Position()
	eyeY := playerPos[1] + view.EyeHeight()
	origin := mgl64.Vec3{playerPos[0], eyeY, playerPos[2]}
	creakingY := e.Position()[1]
	creakingEyeY := creakingY + float64(float32(2.3))
	for _, y := range []float64{creakingEyeY, creakingY + .5, (creakingEyeY + creakingY) * .5} {
		target := mgl64.Vec3{e.Position()[0], y, e.Position()[2]}
		to := target.Sub(origin)
		if to.Len() == 0 || direction.Dot(to.Normalize()) <= .5 {
			continue
		}
		if creakingSightClear(tx, origin, target) {
			return true
		}
	}
	return false
}

// creakingSightClear treats an unloaded block as opaque and never loads
// chunks while checking a player's view.
func creakingSightClear(tx *world.Tx, from, to mgl64.Vec3) bool {
	clear := true
	trace.TraverseBlocks(from, to, func(pos cube.Pos) bool {
		b, loaded := tx.BlockLoaded(pos)
		clear = loaded && !trace.BlockIntersects(pos, tx, b, from, to)
		return clear
	})
	return clear
}

// stuckInPlayer ports Creaking.playerIsStuckInYou: the eyes of a player
// stayed inside the creaking for more than four checks.
func (s *creakingState) stuckInPlayer(e *Ent, tx *world.Tx) bool {
	v, _ := s.br.get(memNearestPlayers)
	handles, _ := v.([]*world.EntityHandle)
	if len(handles) == 0 {
		s.stuckCounter = 0
		return false
	}
	box := entityCreakingType.BBox(e).Translate(e.Position())
	for _, handle := range handles {
		player, ok := handle.Entity(tx)
		if ok && box.Vec3Within(player.Position().Add(mgl64.Vec3{0, playerEyeHeight(player), 0})) {
			s.stuckCounter++
			return s.stuckCounter > 4
		}
	}
	s.stuckCounter = 0
	return false
}
func playerEyeHeight(p world.Entity) float64 {
	if eye, ok := p.(interface{ EyeHeight() float64 }); ok {
		return eye.EyeHeight()
	}
	return 1.62
}

func (c *creaking) PlayerIsStuck() bool {
	return c.state().stuckInPlayer(c.Ent, c.tx)
}
func (c *creaking) CreakingState() (int32, int32) {
	state, _ := c.state().nativeState()
	return state, int32(min(6, c.state().swayTicks))
}
func (s *creakingState) nativeState() (int32, int) {
	switch {
	case s.tearingDown:
		return 4, s.swayTicks
	case s.swayTicks > 0:
		return 3, s.swayTicks
	case s.active && s.canMove:
		return 2, s.swayTicks
	case s.active:
		return 1, s.swayTicks
	default:
		return 0, s.swayTicks
	}
}
func creakingNativeStateName(state int32) string {
	switch state {
	case 1:
		return "hostile_observed"
	case 2:
		return "hostile_unobserved"
	case 3:
		return "twitching"
	case 4:
		return "crumbling"
	default:
		return "neutral"
	}
}
func (s *creakingState) spawnDefinition() string {
	if s.bound {
		return "+minecraft:spawned_by_creaking_heart"
	}
	return "+minecraft:spawned_by_player"
}
