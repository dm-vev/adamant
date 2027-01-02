package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func (b *allayBehaviour) mobAI() *MobAI   { return &b.ai }
func (b *allayBehaviour) brain() *brain   { return b.br }
func (b *allayBehaviour) panicking() bool { return b.br.has(memIsPanicking) }

// Tick runs the MobAI of the allay with its brain.
func (b *allayBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	a := &allay{Ent: e}
	// Allay.createAttributes.
	b.ai.MovementSpeed, b.ai.FlyingSpeed = b.speed, float64(float32(.1))
	return b.ai.Tick(e, a, func(m *Mob) {
		m.AI.nav.SetFlying()
		m.AI.nav.SetCanOpenDoors(false)
		m.AI.nav.SetCanFloat(true)
		m.AI.nav.SetRequiredPathLength(m, 48)
		m.AI.moveOverride = flyingMoveControl{maxTurn: 20, hoversInPlace: true}
	})
}

// customServerAiStep ports Allay.customServerAiStep and AllayAi.updateActivity.
func (b *allayBehaviour) customServerAiStep(m *Mob) {
	b.br.tick(m)
	b.br.setActiveToFirstValid(activityIdle)
}

// travel ports Allay.travel: an allay flies at its speed.
func (b *allayBehaviour) travel(m *Mob, input mgl64.Vec3) bool {
	m.AI.travelFlying(m, input, m.AI.speed, m.AI.speed, m.AI.speed)
	return true
}

// afterAiStep ports what Allay.aiStep and Mob.aiStep do after the movement
// of the allay: it picks up the items it wants, heals a point every half
// second, stops dancing once the jukebox is gone and counts down until it
// may duplicate again.
func (b *allayBehaviour) afterAiStep(m *Mob) {
	a := m.Self.(*allay)
	if b.canPickUpLoot() && !b.dead && !mobGriefingDisabled(m.tx) {
		box := m.BBox().Grow(1)
		for e := range m.tx.EntitiesOfTypesWithin(box.Grow(1), itemEntityTypes) {
			stack, ok := pickableItem(e)
			if !ok || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) || !b.wantsToPickUp(m.tx, stack) {
				continue
			}
			b.pickUpItem(m, e, stack)
		}
	}
	if !b.dead && m.AI.tickCount%10 == 0 {
		a.Heal(1, nil)
	}
	if b.dancing && b.shouldStopDancing(m) && m.AI.tickCount%20 == 0 {
		a.SetDancing(false)
		b.jukebox = nil
	}
	if b.duplicationCooldown > 0 {
		if b.duplicationCooldown--; b.duplicationCooldown == 0 {
			a.updateState()
		}
	}
}

// canPickUpLoot ports Allay.canPickUpLoot: an allay holding an item picks up
// more, unless it just gave some away.
func (b *allayBehaviour) canPickUpLoot() bool {
	return !b.br.has(memItemPickupCooldownTicks) && !b.held.Empty()
}

// wantsToPickUp ports Allay.wantsToPickUp: items like the one it holds that
// fit in its inventory.
func (b *allayBehaviour) wantsToPickUp(tx *world.Tx, stack item.Stack) bool {
	// Item already checks for empty stacks. Repeating Empty would encode
	// names such as coloured dyes again for every candidate.
	held := b.held.Item()
	if held == nil || mobGriefingDisabled(tx) || !allayCanAddItem(b.inventory, stack) {
		return false
	}
	candidate := stack.Item()
	if candidate == nil {
		return false
	}
	// Allay.allayConsidersItemEqual also distinguishes potion types.
	name, meta := held.EncodeItem()
	otherName, otherMeta := candidate.EncodeItem()
	return name == otherName && meta == otherMeta
}

// allayCanAddItem ports SimpleContainer.canAddItem for the one slot of an
// allay.
func allayCanAddItem(slot, stack item.Stack) bool {
	return slot.Empty() || slot.Comparable(stack) && slot.Count() < slot.MaxCount()
}

// pickUpItem ports InventoryCarrier.pickUpItem.
func (b *allayBehaviour) pickUpItem(m *Mob, e world.Entity, stack item.Stack) {
	if !allayCanAddItem(b.inventory, stack) {
		return
	}
	taken := stack.Count()
	if b.inventory.Empty() {
		b.inventory = stack
	} else {
		merged, left := b.inventory.AddStack(stack)
		b.inventory, taken = merged, stack.Count()-left.Count()
	}
	if taken == stack.Count() {
		world.BroadcastEntityAction(m.tx, e, PickedUpAction{Collector: m.Self.(Collector)})
	}
	takeItemEntity(m, e, taken)
}

// Collect is never used by item entities: an allay picks up items itself.
func (a *allay) Collect(item.Stack) (int, bool) { return 0, false }

// shouldStopDancing ports Allay.shouldStopDancing: the jukebox is gone or
// out of earshot.
func (b *allayBehaviour) shouldStopDancing(m *Mob) bool {
	if b.jukebox == nil {
		return true
	}
	bl, loaded := m.tx.BlockLoaded(*b.jukebox)
	if !loaded {
		return true
	}
	if _, ok := bl.(block.Jukebox); !ok {
		return true
	}
	return b.jukebox.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 10*10
}

// likedPlayer ports AllayAi.getLikedPlayer: the player the allay likes, in
// survival or creative and within 64 blocks.
func (b *allayBehaviour) likedPlayer(m *Mob) world.Entity {
	v, ok := b.br.get(memLikedPlayer)
	if !ok {
		return nil
	}
	p, ok := m.tx.EntityByUUID(v.(uuid.UUID))
	if !ok || !isPlayerEntity(p) {
		return nil
	}
	if g, ok := p.(interface{ GameMode() world.GameMode }); ok {
		if mode := g.GameMode(); mode != world.GameModeSurvival && mode != world.GameModeCreative {
			return nil
		}
	}
	if p.Position().Sub(m.data.Pos).LenSqr() >= 64*64 {
		return nil
	}
	return p
}

// depositPosition ports AllayAi.getItemDepositPosition: the note block the
// allay likes while it plays, or else the player it likes.
func (b *allayBehaviour) depositPosition(m *Mob) (positionTracker, bool) {
	if b.likedPos != nil {
		if b.shouldDepositAtNoteblock(m) {
			return newBlockPosTracker(b.likedPos.pos.Side(cube.FaceUp)), true
		}
		b.likedPos = nil
		m.brain().erase(memLikedNoteblockPosition)
	}
	if p := b.likedPlayer(m); p != nil {
		return newEntityTracker(p, true), true
	}
	return nil, false
}

// shouldDepositAtNoteblock ports AllayAi.shouldDepositItemsAtLikedNoteblock.
func (b *allayBehaviour) shouldDepositAtNoteblock(m *Mob) bool {
	l := b.likedPos
	if l.dim != m.tx.World().Dimension() || distSqrPos(l.pos, m.BlockPos()) >= 1024*1024 {
		return false
	}
	bl, loaded := m.tx.BlockLoaded(l.pos)
	if !loaded {
		return false
	}
	if _, ok := bl.(block.Note); !ok {
		return false
	}
	return m.brain().has(memLikedNoteblockCooldownTicks)
}

// hearNoteblock ports AllayAi.hearNoteblock: an allay likes the first note
// block it hears for 30 seconds after each note.
func (b *allayBehaviour) hearNoteblock(m *Mob, pos cube.Pos) {
	br := m.brain()
	dim := m.tx.World().Dimension()
	switch {
	case b.likedPos == nil:
		b.likedPos = &likedNoteblock{dim: dim, pos: pos}
		br.set(memLikedNoteblockPosition, pos)
		br.set(memLikedNoteblockCooldownTicks, 600)
	case *b.likedPos == (likedNoteblock{dim: dim, pos: pos}):
		br.set(memLikedNoteblockCooldownTicks, 600)
	}
}

// throwItem ports AllayAi.throwItem: an allay throws one of the items it
// gathered at where it delivers them.
func (b *allayBehaviour) throwItem(m *Mob, target mgl64.Vec3) {
	if b.inventory.Empty() {
		return
	}
	stack := b.inventory.Grow(1 - b.inventory.Count())
	b.inventory = b.inventory.Grow(-1)
	throwItemTowards(m, stack, target.Add(mgl64.Vec3{0, 1, 0}), mgl64.Vec3{float64(float32(.2)), float64(float32(.3)), float64(float32(.2))}, float64(float32(.2)))
	if m.tx.CurrentTick()%7 == 0 && m.Random().NextDouble() < .9 {
		pitches := [...]float64{.5625, .625, .75, .9375, 1, 1, 1.125, 1.25, 1.5, 1.875, 2, 2.25, 2.5, 3, 3.75, 4}
		m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.allay.item_thrown", Volume: 1, Pitch: pitches[m.Random().NextInt(int32(len(pitches)))]})
	}
}

// throwItemTowards ports BehaviorUtils.throwItem: the mob throws an item
// from its hand towards a target.
func throwItemTowards(m *Mob, stack item.Stack, target, velocity mgl64.Vec3, handBelowEye float64) {
	dir := target.Sub(m.data.Pos)
	if dir.LenSqr() > 0 {
		dir = dir.Normalize()
	}
	vel := mgl64.Vec3{dir[0] * velocity[0], dir[1] * velocity[1], dir[2] * velocity[2]}
	m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{m.data.Pos[0], m.EyeY() - handBelowEye, m.data.Pos[2]}, Velocity: vel}, stack))
}

// newAllayBrain ports AllayAi and the brain provider of Allay.
func newAllayBrain(b *allayBehaviour) *brain {
	br := newBrain(nearestLivingEntitySensor{}, playerSensor{}, hurtBySensor{}, nearestItemSensor{wants: func(m *Mob, s item.Stack) bool { return b.wantsToPickUp(m.tx, s) }})
	br.register(memLikedPlayer)
	br.register(memLikedNoteblockPosition)
	br.register(memLikedNoteblockCooldownTicks)
	br.addActivity(activityCore, 0,
		newSwim(.8),
		newAnimalPanic(2.5, nil, nil, nil),
		newLookAtTargetSink(45, 90),
		newMoveToTargetSink(150, 250, nil),
		newCountDownCooldownTicks(memLikedNoteblockCooldownTicks),
		newCountDownCooldownTicks(memItemPickupCooldownTicks),
	)
	hasWantedItem := func(m *Mob) bool { return m.brain().has(memNearestVisibleWantedItem) }
	br.addActivity(activityIdle, 0,
		newGoToWantedItem(nil, 1.75, true, 32, b.canPickUpLoot),
		newGoAndGiveItemsToTarget(b.depositPosition, 2.25, 20, b.throwItem, memItemPickupCooldownTicks, 60, func(*Mob) bool { return !b.inventory.Empty() }),
		newStayCloseToTarget(b.depositPosition, func(m *Mob) bool { return !hasWantedItem(m) }, 4, 16, 2.25),
		newSetEntityLookTargetSometimes(nil, 6, uniformInt{30, 60}),
		newRunOne(nil,
			weightedBehavior{newRandomFly(1), 2},
			weightedBehavior{newSetWalkTargetFromLookTarget(nil, constSpeed(1), 3), 2},
			weightedBehavior{newDoNothing(30, 60), 1},
		),
	)
	return br
}

// VibrationUser returns the allay as the user of its vibration listener.
func (a *allay) VibrationUser() world.VibrationUser { return allayVibrationUser{a} }

// VibrationData returns the vibration listener data of the allay.
func (a *allay) VibrationData() *world.VibrationData { return a.b().vibrations }

// VibrationListenerPosition returns the eyes of the allay, where its
// EntityPositionSource is.
func (a *allay) VibrationListenerPosition() mgl64.Vec3 {
	return a.Position().Add(mgl64.Vec3{0, a.H().Type().BBox(a).Height() * .85})
}

// allayVibrationUser ports Allay.VibrationUser: an allay hears note blocks
// within 16 blocks, the one it likes only once it likes one.
type allayVibrationUser struct{ a *allay }

func (allayVibrationUser) VibrationRadius() int { return 16 }
func (allayVibrationUser) ListensToGameEvent(e world.GameEvent) bool {
	return e == world.GameEventNoteBlockPlay
}
func (u allayVibrationUser) CanReceiveVibration(tx *world.Tx, _ cube.Pos, eventPos cube.Pos, _ world.GameEvent, _ world.GameEventContext) bool {
	b := u.a.b()
	if b.ai.NoAI {
		return false
	}
	if b.likedPos == nil {
		return true
	}
	return b.likedPos.dim == tx.World().Dimension() && distSqrPos(b.likedPos.pos, cube.PosFromVec3(u.a.Position())) < 1024*1024 && b.likedPos.pos == eventPos
}
func (u allayVibrationUser) ReceiveVibration(tx *world.Tx, _, eventPos cube.Pos, info world.VibrationInfo, _ float32) {
	if info.Event != world.GameEventNoteBlockPlay {
		return
	}
	b := u.a.b()
	b.hearNoteblock(b.ai.Mob(u.a.Ent, u.a), eventPos)
}
func (u allayVibrationUser) VibrationParticle(destination mgl64.Vec3, travelTicks int) world.Particle {
	return particle.VibrationSignal{Destination: destination, TravelTicks: travelTicks}
}
