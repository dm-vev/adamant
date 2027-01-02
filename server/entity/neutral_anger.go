package entity

import (
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// neutralAnger is the anger of Java's NeutralMob: how long the mob stays
// angry and at whom, or at every player under universal_anger.
type neutralAnger struct {
	angerTicks  int
	angerTarget uuid.UUID
}

// angry ports NeutralMob.isAngry.
func (n *neutralAnger) angry() bool { return n.angerTicks > 0 }

// startAngerTimer ports startPersistentAngerTimer with the
// PERSISTENT_ANGER_TIME of 20 to 39 seconds every neutral mob uses.
func (n *neutralAnger) startAngerTimer(m *Mob) { n.angerTicks = 400 + int(m.Random().NextInt(381)) }

// stopBeingAngry ports NeutralMob.stopBeingAngry.
func (n *neutralAnger) stopBeingAngry(m *Mob) {
	m.AI.SetLastHurtBy(nil)
	n.angerTarget = uuid.Nil
	m.SetTarget(nil)
	n.angerTicks = 0
}

// forgetCurrentTargetAndRefreshUniversalAnger ports the NeutralMob method of
// that name.
func (n *neutralAnger) forgetCurrentTargetAndRefreshUniversalAnger(m *Mob) {
	n.stopBeingAngry(m)
	n.startAngerTimer(m)
}

// angryAt ports NeutralMob.isAngryAt.
func (n *neutralAnger) angryAt(m *Mob, e world.Entity) bool {
	if !m.CanAttack(e) {
		return false
	}
	if validPlayerTarget(m.tx, e) && m.tx.World().GameRuleBool("universal_anger") && n.angry() && n.angerTarget == uuid.Nil {
		return true
	}
	return n.angerTarget != uuid.Nil && n.angerTarget == e.H().UUID()
}

// validPlayerTarget ports NeutralMob.isValidPlayerTarget.
func validPlayerTarget(tx *world.Tx, x world.Entity) bool {
	if !isPlayerEntity(x) || tx.World().Difficulty() == world.DifficultyPeaceful {
		return false
	}
	if m, ok := x.(interface{ GameMode() world.GameMode }); ok {
		mode := m.GameMode()
		return mode != world.GameModeCreative && mode != world.GameModeSpectator
	}
	return true
}
