package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/go-gl/mathgl/mgl64"
)

// tamingMount keeps seat selection, temper and ownership with the mount.
type tamingMount interface {
	mobControlled() bool
	isTamed() bool
	vehicle() bool
	tryTaming(m *Mob)
}

// runAroundLikeCrazyGoal ports RunAroundLikeCrazyGoal: an untamed mount
// carrying a rider runs around and, every two and a half seconds on
// average, either accepts a player with a chance growing with its temper,
// or bucks its rider off and grows more tempered.
type runAroundLikeCrazyGoal struct {
	goalFlags
	mount tamingMount
	pos   mgl64.Vec3
}

func (g *runAroundLikeCrazyGoal) CanUse(m *Mob) bool {
	b := g.mount
	if b.mobControlled() || b.isTamed() || !b.vehicle() {
		return false
	}
	pos, ok := defaultRandomPos(m, 5, 4)
	g.pos = pos
	return ok
}

func (g *runAroundLikeCrazyGoal) Start(m *Mob) {
	m.AI.nav.MoveToPos(m, g.pos[0], g.pos[1], g.pos[2], 1.2)
}

func (g *runAroundLikeCrazyGoal) CanContinueToUse(m *Mob) bool {
	return !g.mount.isTamed() && !m.AI.nav.IsDone() && g.mount.vehicle()
}

func (g *runAroundLikeCrazyGoal) Tick(m *Mob) {
	if g.mount.isTamed() || m.Random().NextInt(int32(adjustedTickDelay(g, 50))) != 0 {
		return
	}
	g.mount.tryTaming(m)
}

// mountJumpPower ports LivingEntity.getJumpPower for the jump of a mount at
// the charge passed.
func mountJumpPower(m *Mob, strength, amount float64) float64 {
	return float64(float32(strength)*float32(amount)*float32(blockJumpFactor(m))) + jumpBoostPower(m)
}

// yawSinCos returns Mth.sin and Mth.cos of a yaw in degrees.
func yawSinCos(yaw float64) (float64, float64) {
	r := float64(float32(yaw) * float32(math.Pi/180))
	return float64(vanilla.Sin(r)), float64(vanilla.Cos(r))
}
