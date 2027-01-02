package entity

import (
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// This file ports Java's Raider, PatrollingMonster and AbstractIllager: the
// goals raiders share in patrols and raids.

// raiderState is the state Java's PatrollingMonster and Raider keep: the
// patrol of the raider and whether it celebrates a won raid.
type raiderState struct {
	raidID                                    int64
	raidWave                                  int
	raidLeader                                bool
	patrolLeader, patrolling, hasPatrolTarget bool
	celebrating                               bool
	patrolTarget                              cube.Pos
}

type raiderBehaviour interface {
	raider() *raiderState
}

func (r *raiderState) raider() *raiderState { return r }

// raiderOf returns the raider state of a mob.
func raiderOf(m *Mob) *raiderState {
	return m.Behaviour().(raiderBehaviour).raider()
}

// isRaiderEntity reports if an entity is one of Java's Raider.
func isRaiderEntity(e world.Entity) bool {
	return raiderTypes.is(e)
}

// hostileIllager reports if a kind is one of Java's AbstractIllager.
func hostileIllager(kind string) bool {
	switch kind {
	case "minecraft:evoker", "minecraft:vindicator", "minecraft:pillager":
		return true
	}
	return false
}

// raid returns the raid the raider takes part in, if any.
func (r *raiderState) raid(m *Mob) *world.Raid { return m.tx.Raids().ForRaider(m.Self) }

// activeRaid ports Raider.hasActiveRaid with the raid not over.
func (r *raiderState) activeRaid(m *Mob) *world.Raid {
	if raid := r.raid(m); raid != nil && raid.Active() {
		return raid
	}
	return nil
}

// alliedTo ports AbstractIllager.considersEntityAsAlly: raiders and the
// illager_friends stick together.
func (*illagerState) alliedTo(m *Mob, other world.Entity) bool {
	kind := m.H().Type().EncodeEntity()
	if !hostileIllager(kind) && kind != "minecraft:ravager" {
		return false
	}
	if isRaiderEntity(other) || entityTypeInTag(other, "minecraft:illager_friends") {
		return true
	}
	if kind == "minecraft:evoker" {
		if vx, ok := other.(*vex); ok {
			if owner := illagerOf(vx).vexOwner; owner != nil && owner == m.H() {
				return true
			}
		}
	}
	return false
}

// canAttackEntity ports AbstractIllager.canAttack: illagers spare baby
// villagers.
func (*illagerState) canAttackEntity(m *Mob, target world.Entity) bool {
	if hostileIllager(m.H().Type().EncodeEntity()) && isVillagerEntity(target) && mobIsBaby(target) {
		return false
	}
	return true
}

func isVillagerEntity(e world.Entity) bool {
	switch e.H().Type().EncodeEntity() {
	case "minecraft:villager", "minecraft:villager_v2", "minecraft:wandering_trader":
		return true
	}
	return false
}

// raiderTick runs what Raider.aiStep does before the AI of a raider: one
// fighting a player or iron golem in a raid never idles.
func (b *illagerState) raiderTick(m *Mob) {
	// Raider.updateNoActionTime counts twice as fast.
	m.AI.noActionTime++
	if b.activeRaid(m) == nil {
		return
	}
	if t := m.Target(); t != nil {
		switch t.H().Type().EncodeEntity() {
		case "minecraft:player", "minecraft:iron_golem":
			m.AI.noActionTime = 0
		}
	}
}

// registerRaiderGoals ports PatrollingMonster.registerGoals and
// Raider.registerGoals, which every raider runs before its own.
func registerRaiderGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(1, &obtainRaidLeaderBannerGoal{goalFlags: goalFlags{GoalMove}})
	ai.Goals.Add(4, &raiderPatrolGoal{goalFlags: goalFlags{GoalMove}})
	ai.Goals.Add(3, &pathfindToRaidGoal{goalFlags: goalFlags{GoalMove}})
	ai.Goals.Add(4, &raiderMoveThroughVillageGoal{goalFlags: goalFlags{GoalMove}})
	ai.Goals.Add(5, &raiderCelebrationGoal{goalFlags{GoalMove}})
}

// raiderHurtByTarget returns Java's HurtByTargetGoal(this, Raider.class)
// that alerts others: raiders ignore damage from other raiders.
func raiderHurtByTarget() *hurtByTargetGoal {
	g := newHurtByTargetGoal()
	g.IgnoreDamageFrom = isRaiderEntity
	g.AlertOthers = true
	return g
}

// raiderPatrolGoal ports PatrollingMonster.LongDistancePatrolGoal: a
// patrolling raider walks towards its patrol target in legs of ten blocks
// with its companions, the leader picking new far targets.
type raiderPatrolGoal struct {
	goalFlags
	cooldownUntil int64
}

func (g *raiderPatrolGoal) CanUse(m *Mob) bool {
	b := raiderOf(m)
	return b.patrolling && m.Target() == nil && !isVehicle(m.Self) && b.hasPatrolTarget && m.tx.CurrentTick() >= g.cooldownUntil
}

func (g *raiderPatrolGoal) Tick(m *Mob) {
	b := raiderOf(m)
	if !m.AI.nav.IsDone() {
		return
	}
	companions := raiderPatrolCompanions(m)
	switch {
	case len(companions) == 0:
		b.patrolling = false
	case b.patrolLeader && b.patrolTarget.Vec3Centre().Sub(m.data.Pos).LenSqr() < 100:
		b.findPatrolTarget(m.BlockPos(), m.Random())
	default:
		target := b.patrolTarget.Vec3Middle()
		d := m.data.Pos.Sub(target)
		// distance.yRot(90.0F).scale(0.4).add(target): Vec3.yRot takes
		// radians, so the distance turns by 90 radians.
		cos, sin := float64(float32(math.Cos(90))), float64(float32(math.Sin(90)))
		target = target.Add(mgl64.Vec3{d[0]*cos + d[2]*sin, 0, d[2]*cos - d[0]*sin}.Mul(.4))
		dir := target.Sub(m.data.Pos)
		if dir.Len() > 0 {
			dir = dir.Normalize()
		}
		leg := cube.PosFromVec3(m.data.Pos.Add(dir.Mul(10)))
		if !m.tx.ChunkLoaded(world.ChunkPos{int32(leg[0]) >> 4, int32(leg[2]) >> 4}) {
			g.cooldownUntil = m.tx.CurrentTick() + 200
			return
		}
		leg[1] = m.tx.MotionBlockingHeight(leg[0], leg[2], true)
		speed := .7
		if b.patrolLeader {
			speed = .595
		}
		if !m.AI.nav.MoveToPos(m, float64(leg[0]), float64(leg[1]), float64(leg[2]), speed) {
			r := m.Random()
			random := m.BlockPos().Add(cube.Pos{-8 + int(r.NextInt(16)), 0, -8 + int(r.NextInt(16))})
			if m.tx.ChunkLoaded(world.ChunkPos{int32(random[0]) >> 4, int32(random[2]) >> 4}) {
				random[1] = m.tx.MotionBlockingHeight(random[0], random[2], true)
				m.AI.nav.MoveToPos(m, float64(random[0]), float64(random[1]), float64(random[2]), .7)
			}
			g.cooldownUntil = m.tx.CurrentTick() + 200
		} else if b.patrolLeader {
			for _, c := range companions {
				c.patrolTarget, c.hasPatrolTarget, c.patrolling = leg, true, true
			}
		}
	}
}

// findPatrolTarget ports PatrollingMonster.findPatrolTarget: a target up to
// 500 blocks away on each horizontal axis.
func (b *raiderState) findPatrolTarget(pos cube.Pos, r *vanilla.Random) {
	b.patrolTarget = pos.Add(cube.Pos{-500 + int(r.NextInt(1000)), 0, -500 + int(r.NextInt(1000))})
	b.hasPatrolTarget, b.patrolling = true, true
}

// raiderPatrolCompanions ports LongDistancePatrolGoal.findPatrolCompanions:
// the raiders within 16 blocks that may join a patrol.
func raiderPatrolCompanions(m *Mob) []*raiderState {
	var out []*raiderState
	for e := range m.tx.EntitiesWithin(m.BBox().Grow(16)) {
		if e.H() == m.H() || !isRaiderEntity(e) || !entityAlive(e) || m.tx.Raids().ForRaider(e) != nil {
			continue
		}
		if b, ok := e.(interface{ Behaviour() Behaviour }); ok {
			if r, ok := b.Behaviour().(raiderBehaviour); ok {
				out = append(out, r.raider())
			}
		}
	}
	return out
}

// pathfindToRaidGoal ports Java's PathfindToRaidGoal: a raider in a raid
// heads for the village and recruits the raiders it passes.
type pathfindToRaidGoal struct {
	goalFlags
	recruitmentTick int
}

func (g *pathfindToRaidGoal) CanUse(m *Mob) bool {
	return m.Target() == nil && !isVehicle(m.Self) && g.CanContinueToUse(m)
}

func (g *pathfindToRaidGoal) CanContinueToUse(m *Mob) bool {
	return raiderOf(m).activeRaid(m) != nil && !m.tx.POIs().IsVillage(m.BlockPos())
}

func (g *pathfindToRaidGoal) Tick(m *Mob) {
	raid := raiderOf(m).activeRaid(m)
	if raid == nil {
		return
	}
	if m.AI.tickCount > g.recruitmentTick {
		g.recruitmentTick = m.AI.tickCount + 20
		for e := range m.tx.EntitiesWithin(m.BBox().Grow(16)) {
			if isRaiderEntity(e) && e.H() != m.H() && m.tx.Raids().ForRaider(e) == nil {
				m.tx.Raids().RegisterRaider(raid.ID(), e)
			}
		}
	}
	if m.AI.nav.IsDone() {
		center := raid.Center()
		if pos, ok := defaultRandomPosTowards(m, 15, 4, mgl64.Vec3{float64(center[0]) + .5, float64(center[1]), float64(center[2]) + .5}, math.Pi/2); ok {
			m.AI.nav.MoveToPos(m, pos[0], pos[1], pos[2], 1)
		}
	}
}

// raiderMoveThroughVillageGoal ports Raider.RaiderMoveThroughVillageGoal: a
// raider walks from home to home through the village it raids.
type raiderMoveThroughVillageGoal struct {
	goalFlags
	poi     cube.Pos
	visited []cube.Pos
	stuck   bool
}

func (g *raiderMoveThroughVillageGoal) CanUse(m *Mob) bool {
	if len(g.visited) > 2 {
		g.visited = g.visited[1:]
	}
	return raiderOf(m).activeRaid(m) != nil && g.findHome(m) && m.Target() == nil
}

// findHome ports hasSuitablePoi: a random bed within 48 blocks the raider
// did not visit lately.
func (g *raiderMoveThroughVillageGoal) findHome(m *Mob) bool {
	origin := m.BlockPos()
	var homes []cube.Pos
	for pos, poi := range m.tx.POIs().InSquare(origin, 48, "minecraft:bed") {
		if poi.Kind != world.Home || g.wasVisited(pos) {
			continue
		}
		if d := pos.Sub(origin); d.X()*d.X()+d.Y()*d.Y()+d.Z()*d.Z() <= 48*48 {
			homes = append(homes, pos)
		}
	}
	if len(homes) == 0 {
		return false
	}
	g.poi = homes[m.Random().NextInt(int32(len(homes)))]
	return true
}

func (g *raiderMoveThroughVillageGoal) wasVisited(pos cube.Pos) bool {
	for _, v := range g.visited {
		if v == pos {
			return true
		}
	}
	return false
}

func (g *raiderMoveThroughVillageGoal) CanContinueToUse(m *Mob) bool {
	reach := m.Width() + 1
	return !m.AI.nav.IsDone() && m.Target() == nil && g.poi.Vec3Centre().Sub(m.data.Pos).LenSqr() >= reach*reach && !g.stuck
}

func (g *raiderMoveThroughVillageGoal) Stop(m *Mob) {
	if g.poi.Vec3Centre().Sub(m.data.Pos).LenSqr() < 1 {
		g.visited = append(g.visited, g.poi)
	}
}

func (g *raiderMoveThroughVillageGoal) Start(m *Mob) {
	m.AI.noActionTime = 0
	m.AI.nav.MoveToPos(m, float64(g.poi[0]), float64(g.poi[1]), float64(g.poi[2]), 1.05)
	g.stuck = false
}

func (g *raiderMoveThroughVillageGoal) Tick(m *Mob) {
	if !m.AI.nav.IsDone() {
		return
	}
	poi := mgl64.Vec3{float64(g.poi[0]) + .5, float64(g.poi[1]), float64(g.poi[2]) + .5}
	pos, ok := defaultRandomPosTowards(m, 16, 7, poi, math.Pi/10)
	if !ok {
		pos, ok = defaultRandomPosTowards(m, 8, 7, poi, math.Pi/2)
	}
	if !ok {
		g.stuck = true
		return
	}
	m.AI.nav.MoveToPos(m, pos[0], pos[1], pos[2], 1.05)
}

// raiderCelebrationGoal ports Raider.RaiderCelebration: raiders that won a
// raid cheer and jump.
type raiderCelebrationGoal struct{ goalFlags }

func (g *raiderCelebrationGoal) CanUse(m *Mob) bool {
	raid := raiderOf(m).raid(m)
	return m.Alive() && m.Target() == nil && raid != nil && raid.Status() == world.RaidDefeat
}

func (g *raiderCelebrationGoal) Start(m *Mob) { raiderOf(m).setCelebrating(m, true) }

func (g *raiderCelebrationGoal) Stop(m *Mob) { raiderOf(m).setCelebrating(m, false) }

func (g *raiderCelebrationGoal) Tick(m *Mob) {
	r := m.Random()
	if r.NextInt(int32(adjustedTickDelay(g, 100))) == 0 {
		m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity." + strings.TrimPrefix(m.H().Type().EncodeEntity(), "minecraft:") + ".celebrate", Volume: 1, Pitch: 1})
	}
	if !isPassenger(m.Self) && r.NextInt(int32(adjustedTickDelay(g, 50))) == 0 {
		m.AI.jump.Jump()
	}
}

func (b *raiderState) setCelebrating(m *Mob, celebrating bool) {
	if b.celebrating != celebrating {
		b.celebrating = celebrating
		m.updateState()
	}
}

// customServerAiStep runs the custom AI steps of hostile mobs: vindicators
// open doors only where a raid goes on, and spellcasters count their spell
// down.
func (b *illagerState) customServerAiStep(m *Mob) {
	switch m.H().Type().EncodeEntity() {
	case "minecraft:vindicator":
		m.AI.nav.SetCanOpenDoors(m.tx.Raids().At(m.BlockPos()) != nil)
	case "minecraft:evoker":
		if b.spellTicks > 0 {
			b.spellTicks--
		}
	}
}

func illagerOf(e interface{ Behaviour() Behaviour }) *illagerState {
	return e.Behaviour().(*illagerState)
}

// raiderRemoveWhenFarAway ports Raider.removeWhenFarAway and
// PatrollingMonster's: a raider in a raid stays, and a patrol unless it is
// beyond 128 blocks.
func raiderRemoveWhenFarAway(m *Mob, r *raiderState, distSqr float64) bool {
	if m.tx.Raids().ForRaider(m.Self) != nil {
		return false
	}
	return !r.patrolling || distSqr > 16384
}

// Raid membership is also queried on the living wrapper during death
// drops. Only raider behaviours carry the membership data.
func (m *hostileLiving) RaidID() int64 {
	if b, ok := m.Behaviour().(raiderBehaviour); ok {
		return b.raider().raidID
	}
	return 0
}

func (m *hostileLiving) RaidWave() int {
	if b, ok := m.Behaviour().(raiderBehaviour); ok {
		return b.raider().raidWave
	}
	return 0
}

func (m *hostileLiving) IsRaidLeader() bool {
	b, ok := m.Behaviour().(raiderBehaviour)
	return ok && b.raider().raidLeader
}

// IsCaptain reports whether a raid or patrol leader wears the ominous banner.
func (m *hostileLiving) IsCaptain() bool {
	b, ok := m.Behaviour().(raiderBehaviour)
	if !ok || !(b.raider().raidLeader || b.raider().patrolLeader) {
		return false
	}
	head, _, _, _ := m.EquipmentArmour()
	return ominousBanner(head)
}
