package world

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// raidState is the raids of the world.
type raidState struct {
	raids        map[int64]*Raid
	raidByRaider map[uuid.UUID]int64
	nextRaidID   int64
}

const (
	raidVillageRadius   = 96
	raidTimeoutTicks    = 48000
	raidWaveCooldown    = 300
	raidIDBossBarPrefix = "raid:"
)

// RaidStatus is the persisted lifecycle status of a raid.
type RaidStatus uint8

const (
	RaidOngoing RaidStatus = iota
	RaidVictory
	RaidDefeat
	RaidStopped
)

// Raid is the world-owned state of a village raid.
type Raid struct {
	mu               sync.RWMutex
	id               int64
	center           cube.Pos
	status           RaidStatus
	active           bool
	started          bool
	ticksActive      int64
	omenLevel        int
	groupsSpawned    int
	groupCount       int
	cooldown         int
	postRaidTicks    int
	celebrationTicks int
	spawnFailures    int
	totalHealth      float64
	members          map[uuid.UUID]struct{}
	heroes           map[uuid.UUID]struct{}
	// leaders are the captains of the waves, as Raid.groupToLeaderMap.
	leaders    map[int]uuid.UUID
	barViewers map[uuid.UUID]*EntityHandle
	barText    string
	barPercent float64
	barShown   bool
}

// Leader returns the captain of a wave of the raid, if it has one in the
// world, as Raid.getLeader.
func (h RaidTransaction) Leader(r *Raid, wave int) (Entity, bool) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	id, ok := r.leaders[wave]
	r.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return tx.EntityByUUID(id)
}

// SetLeader makes a raider the captain of a wave of the raid, as
// Raid.setLeader. The caller gives it the ominous banner.
func (h RaidTransaction) SetLeader(r *Raid, wave int, e Entity) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if r == nil || e == nil {
		return
	}
	id := e.H().UUID()
	r.mu.Lock()
	if r.leaders == nil {
		r.leaders = make(map[int]uuid.UUID)
	}
	r.leaders[wave] = id
	r.mu.Unlock()
}

// ID returns the persistent raid identifier.
func (r *Raid) ID() int64 {
	if r == nil {
		return 0
	}
	return r.id
}

// Center returns the village center currently used by the raid.
func (r *Raid) Center() cube.Pos {
	if r == nil {
		return cube.Pos{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.center
}

// Active reports whether the raid is active and ongoing.
func (r *Raid) Active() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.active && r.status == RaidOngoing
}

// Victory reports if the village won the raid, as Raid.isVictory.
func (r *Raid) Victory() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status == RaidVictory
}

// Loss reports if the village lost the raid, as Raid.isLoss.
func (r *Raid) Loss() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status == RaidDefeat
}

// Stopped reports if the raid was stopped, as Raid.isStopped.
func (r *Raid) Stopped() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status == RaidStopped
}

// FirstWaveSpawned reports if a wave of raiders came, as
// Raid.hasFirstWaveSpawned.
func (r *Raid) FirstWaveSpawned() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.groupsSpawned > 0
}

// BetweenWaves reports if the raid waits for its next wave, as
// Raid.isBetweenWaves.
func (r *Raid) BetweenWaves() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.groupsSpawned > 0 && r.cooldown > 0
}

// Status returns the raid's terminal or ongoing state.
func (r *Raid) Status() RaidStatus {
	if r == nil {
		return RaidStopped
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status
}

// Contains reports whether e is registered as a member of this raid.
func (r *Raid) Contains(e Entity) bool {
	if r == nil || e == nil {
		return false
	}
	id := e.H().UUID()
	r.mu.RLock()
	_, ok := r.members[id]
	r.mu.RUnlock()
	return ok
}

func (r *Raid) snapshotMembers() []uuid.UUID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]uuid.UUID, 0, len(r.members))
	for id := range r.members {
		out = append(out, id)
	}
	return out
}

func (r *Raid) isHero(id uuid.UUID) bool {
	r.mu.RLock()
	_, ok := r.heroes[id]
	r.mu.RUnlock()
	return ok
}

// At returns the nearest active raid whose 96-block village radius contains pos.
func (h RaidTransaction) At(pos cube.Pos) *Raid {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	var found *Raid
	best := int64(1<<63 - 1)
	for _, raid := range tx.World().raids {
		if raid == nil {
			continue
		}
		raid.mu.RLock()
		active := raid.active && raid.status == RaidOngoing
		center := raid.center
		raid.mu.RUnlock()
		if !active {
			continue
		}
		dx, dy, dz := int64(pos[0]-center[0]), int64(pos[1]-center[1]), int64(pos[2]-center[2])
		distance := dx*dx + dy*dy + dz*dz
		if distance > raidVillageRadius*raidVillageRadius {
			continue
		}
		if found == nil || distance < best || distance == best && raid.id < found.id {
			found, best = raid, distance
		}
	}
	return found
}

// ForRaider returns the active raid to which e belongs.
func (h RaidTransaction) ForRaider(e Entity) *Raid {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if e == nil {
		return nil
	}
	id, ok := tx.World().raidByRaider[e.H().UUID()]
	if !ok {
		return nil
	}
	return tx.World().raids[id]
}

// RegisterRaider adds a newly published raid member to its raid.
func (h RaidTransaction) RegisterRaider(raidID int64, e Entity) bool {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	r := tx.World().raids[raidID]
	if r == nil || e == nil {
		return false
	}
	id := e.H().UUID()
	var maxHealth float64
	if health, ok := e.(interface{ MaxHealth() float64 }); ok {
		if h := health.MaxHealth(); isFiniteFloat64(h) && h > 0 {
			maxHealth = h
		}
	}
	r.mu.Lock()
	if !r.active || r.status != RaidOngoing {
		r.mu.Unlock()
		return false
	}
	if _, exists := r.members[id]; exists {
		r.mu.Unlock()
		return false
	}
	r.totalHealth += maxHealth
	r.members[id] = struct{}{}
	r.mu.Unlock()
	tx.World().raidByRaider[id] = raidID
	return true
}

// RaiderDied removes a dead or removed raider from its registered raid.
func (h RaidTransaction) RaiderDied(e Entity) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if e == nil {
		return
	}
	id := e.H().UUID()
	raidID, ok := tx.World().raidByRaider[id]
	if !ok {
		return
	}
	delete(tx.World().raidByRaider, id)
	raid := tx.World().raids[raidID]
	if raid == nil {
		return
	}
	var remaining float64
	hasHealth := false
	if health, ok := e.(interface {
		Health() float64
		MaxHealth() float64
	}); ok {
		hasHealth = true
		remaining = health.Health()
		if dead, ok := e.(interface{ Dead() bool }); ok && dead.Dead() {
			remaining = health.MaxHealth()
		}
	}
	raid.mu.Lock()
	if hasHealth && isFiniteFloat64(remaining) && remaining > 0 {
		raid.totalHealth = max(0.0, raid.totalHealth-remaining)
	}
	delete(raid.members, id)
	for wave, leader := range raid.leaders {
		// Raider.die: the raid loses the captain of the wave.
		if leader == id {
			delete(raid.leaders, wave)
		}
	}
	raid.mu.Unlock()
}

// RaiderKilled records a player who killed a raider as a hero of the raid the raider belonged to.
func (h RaidTransaction) RaiderKilled(raider, killer Entity) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if killer == nil || killer.H().Type().EncodeEntity() != "minecraft:player" || raider == nil {
		return
	}
	id, ok := tx.World().raidByRaider[raider.H().UUID()]
	if !ok {
		return
	}
	r := tx.World().raids[id]
	if r == nil {
		return
	}
	heroID := killer.H().UUID()
	r.mu.Lock()
	if r.heroes == nil {
		r.heroes = make(map[uuid.UUID]struct{})
	}
	r.heroes[heroID] = struct{}{}
	r.mu.Unlock()
}

// TryApplyBadOmen reports whether Bad Omen may transition to Raid Omen at pos.
func (h RaidTransaction) TryApplyBadOmen(player Entity, pos cube.Pos, amplifier int) bool {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if !tx.World().GameRuleBool("raids") || player == nil || amplifier < 0 || amplifier >= 5 || tx.World().Difficulty() == DifficultyPeaceful || !tx.POIs().IsVillage(pos) {
		return false
	}
	if p, ok := player.(interface{ IsSpectator() bool }); ok && p.IsSpectator() {
		return false
	}
	_, _, ok := tx.POIs().Nearest(pos, Home, raidVillageRadius, func(p POI) bool { return p.HasOwner })
	return ok
}

// TryApplyRaidOmen starts or extends a raid at the saved Raid Omen position.
func (h RaidTransaction) TryApplyRaidOmen(player Entity) bool {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if player == nil || tx.World().Difficulty() == DifficultyPeaceful || !tx.World().GameRuleBool("raids") {
		return false
	}
	if spectator, ok := player.(interface{ IsSpectator() bool }); ok && spectator.IsSpectator() {
		return false
	}
	positioned, ok := player.(interface {
		RaidOmenPosition() cube.Pos
		RaidOmenLevel() int
	})
	if !ok || positioned.RaidOmenLevel() <= 0 {
		return false
	}
	pos := positioned.RaidOmenPosition()
	if !tx.POIs().IsVillage(pos) {
		return false
	}
	center, _, ok := tx.POIs().Nearest(pos, Home, raidVillageRadius, func(p POI) bool { return p.HasOwner })
	if !ok {
		return false
	}
	r := tx.Raids().At(center)
	if r != nil {
		omen := positioned.RaidOmenLevel()
		r.mu.Lock()
		if r.started && r.omenLevel >= 5 {
			r.mu.Unlock()
			return false
		}
		r.omenLevel = min(5, max(1, r.omenLevel+omen))
		r.postRaidTicks = 0
		r.mu.Unlock()
		return true
	}
	groups := map[Difficulty]int{DifficultyEasy: 3, DifficultyNormal: 5, DifficultyHard: 7}[tx.World().Difficulty()]
	if groups == 0 {
		return false
	}
	id := tx.World().nextRaidID + 1
	tx.World().nextRaidID = id
	tx.World().raids[id] = &Raid{id: id, center: center, status: RaidOngoing, active: true, omenLevel: min(5, max(1, positioned.RaidOmenLevel())), groupCount: groups, cooldown: 300, members: make(map[uuid.UUID]struct{}), heroes: make(map[uuid.UUID]struct{})}
	return true
}

// Tick advances raid timers, spawns due waves, updates bars and resolves outcomes.
func (h RaidTransaction) Tick() {
	h.tx.tickRaids()
}

// tickRaids is the body of RaidTransaction.Tick.
func (tx *Tx) tickRaids() {
	if tx.region != nil {
		tx.deferToOwner(func(tx *Tx) { tx.tickRaids() })
		return
	}
	w := tx.World()
	ids := make([]int64, 0, len(w.raids))
	for id := range w.raids {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		r := w.raids[id]
		if r == nil {
			continue
		}
		if r.Stopped() {
			for _, member := range r.snapshotMembers() {
				if w.raidByRaider[member] == id {
					delete(w.raidByRaider, member)
				}
			}
			delete(w.raids, id)
			continue
		}
		tx.tickRaid(r)
	}
}

func (tx *Tx) tickRaid(r *Raid) {
	status := r.Status()
	if status == RaidVictory || status == RaidDefeat {
		r.mu.Lock()
		r.celebrationTicks++
		done := r.celebrationTicks >= 600
		if done {
			r.status, r.active = RaidStopped, false
		}
		r.mu.Unlock()
		tx.updateRaidBar(r)
		if done {
			tx.hideRaidBar(r)
		}
		return
	}
	if status != RaidOngoing {
		return
	}
	centerPos := r.Center()
	active := tx.ChunkLoaded(chunkPosFromBlockPos(centerPos))
	r.mu.Lock()
	r.active = active
	r.mu.Unlock()
	if !active {
		tx.hideRaidBar(r)
		return
	}
	if !tx.relocateRaidCenter(r, centerPos) {
		return
	}
	tx.pruneDistantRaiders(r)
	r.mu.Lock()
	r.ticksActive++
	timedOut := r.ticksActive >= raidTimeoutTicks
	if timedOut {
		r.status, r.active = RaidStopped, false
	}
	r.mu.Unlock()
	if timedOut {
		tx.hideRaidBar(r)
		return
	}
	tx.advanceRaidWaves(r)
	if r.Status() == RaidOngoing {
		tx.updateRaidBar(r)
	}
}

func (tx *Tx) relocateRaidCenter(r *Raid, centerPos cube.Pos) bool {
	if tx.POIs().IsVillage(centerPos) {
		return true
	}
	sections := tx.POIs().VillageSections(centerPos, 2)
	if len(sections) > 0 {
		r.mu.Lock()
		r.center = cube.Pos{sections[0][0] + 8, sections[0][1] + 8, sections[0][2] + 8}
		r.mu.Unlock()
		return true
	}
	r.mu.Lock()
	firstSpawned := r.groupsSpawned > 0
	if !firstSpawned {
		r.status, r.active = RaidStopped, false
	} else {
		r.status, r.active = RaidDefeat, false
		r.celebrationTicks = 1
	}
	r.mu.Unlock()
	if !firstSpawned {
		tx.hideRaidBar(r)
	} else {
		tx.updateRaidBar(r)
	}
	return false
}

func (tx *Tx) pruneDistantRaiders(r *Raid) {
	centerPos := r.Center()
	center := mgl64.Vec3{float64(centerPos[0]), float64(centerPos[1]), float64(centerPos[2])}
	for _, memberID := range r.snapshotMembers() {
		if entity, ok := tx.EntityByUUID(memberID); ok && entity.Position().Sub(center).LenSqr() >= 12544 {
			tx.Raids().RaiderDied(entity)
		}
	}
}

func (tx *Tx) advanceRaidWaves(r *Raid) {
	r.mu.Lock()
	alive := len(r.members)
	totalWaves := r.groupCount + canonicalStateBoolInt(r.omenLevel > 1)
	shouldSpawn := false
	if alive == 0 && r.groupsSpawned < totalWaves {
		if r.cooldown == -1 && r.groupsSpawned > 0 {
			r.cooldown = raidWaveCooldown
		}
		if r.cooldown <= 0 {
			shouldSpawn = true
		} else {
			r.cooldown--
		}
	}
	r.mu.Unlock()
	if shouldSpawn && !tx.spawnRaidWave(r) {
		r.mu.Lock()
		r.spawnFailures++
		stop := r.spawnFailures > 5
		if stop {
			r.status, r.active = RaidStopped, false
		} else {
			r.cooldown = 1
		}
		r.mu.Unlock()
		if stop {
			tx.hideRaidBar(r)
		}
	}
	r.mu.Lock()
	victory := false
	if r.started && r.groupsSpawned >= r.groupCount+canonicalStateBoolInt(r.omenLevel > 1) && len(r.members) == 0 {
		if r.postRaidTicks < 40 {
			r.postRaidTicks++
		} else {
			r.status, r.active = RaidVictory, false
			victory = true
		}
	}
	r.mu.Unlock()
	if victory {
		tx.rewardRaidHeroes(r)
	}
}

// rewardRaidHeroes gives the heroes of the raid r in the world Hero of the
// Village. Rewarding a player is its own: a panic of it is blamed on it.
func (tx *Tx) rewardRaidHeroes(r *Raid) {
	for player := range tx.Players() {
		if !r.isHero(player.H().UUID()) {
			continue
		}
		if reward, ok := player.(interface{ GrantHeroOfTheVillage(*Tx, int) }); ok {
			tx.ActOn(player, func() { reward.GrantHeroOfTheVillage(tx, 48000) })
		}
	}
}

func (tx *Tx) spawnRaidWave(r *Raid) bool {
	factory := tx.World().EntityRegistry().Config().RaidSpawner
	if factory == nil {
		return false
	}
	spawn, ok := tx.raidSpawnPosition(r)
	if !ok {
		return false
	}
	r.mu.RLock()
	wave := r.groupsSpawned + 1
	groupCount, omenLevel := r.groupCount, r.omenLevel
	r.mu.RUnlock()
	members := raidWaveComposition(tx, wave, groupCount, omenLevel, tx.World().Difficulty(), tx.LocalDifficulty(spawn).Effective)
	spawned, ravagers := 0, 0
	for _, member := range members {
		for range member.count {
			pos := mgl64.Vec3{float64(spawn[0]) + .5, float64(spawn[1]), float64(spawn[2]) + .5}
			handle := factory(EntitySpawnOpts{Position: pos, SpawnReason: "event", SpawnSeed: tx.World().r.Int64()}, member.id, r.id, wave, member.leader && spawned == 0)
			if handle == nil {
				continue
			}
			leader := member.leader && spawned == 0
			entity := tx.AddEntity(handle)
			if tx.Raids().RegisterRaider(r.id, entity) {
				spawned++
			}
			if leader {
				tx.Raids().SetLeader(r, wave, entity)
			}
			if member.id == "minecraft:ravager" {
				tx.spawnRavagerRider(r, wave, ravagers, entity, pos, factory)
				ravagers++
			}
		}
	}
	if spawned == 0 {
		return false
	}
	r.mu.Lock()
	r.started = true
	r.groupsSpawned++
	r.cooldown = -1
	r.postRaidTicks = 0
	r.mu.Unlock()
	return true
}

// spawnRavagerRider ports the riders Raid.spawnGroup puts on ravagers: a
// pillager on those of the fifth wave, and from the seventh an evoker on the
// first ravager and vindicators on the rest.
func (tx *Tx) spawnRavagerRider(r *Raid, wave, ravagers int, ravager Entity, pos mgl64.Vec3, factory func(EntitySpawnOpts, string, int64, int, bool) *EntityHandle) {
	var id string
	switch {
	case wave == 5:
		id = "minecraft:pillager"
	case wave >= 7 && ravagers == 0:
		id = "minecraft:evoker"
	case wave >= 7:
		id = "minecraft:vindicator"
	default:
		return
	}
	handle := factory(EntitySpawnOpts{Position: pos, SpawnReason: "event", SpawnSeed: tx.World().r.Int64()}, id, r.id, wave, false)
	if handle == nil {
		return
	}
	rider := tx.AddEntity(handle)
	tx.Raids().RegisterRaider(r.id, rider)
	if mount := tx.World().EntityRegistry().Config().StartRiding; mount != nil {
		mount(tx, rider, ravager)
	}
}

type raidWaveMember struct {
	id     string
	count  int
	leader bool
}

func raidWaveComposition(tx *Tx, wave, groups, omen int, difficulty Difficulty, regional float32) []raidWaveMember {
	index := min(wave, groups)
	counts := [][]int{{0, 4, 3, 3, 4, 4, 4, 2}, {0, 0, 2, 0, 1, 4, 2, 5}, {0, 0, 0, 0, 0, 1, 1, 2}, {0, 0, 0, 0, 3, 0, 0, 1}, {0, 0, 0, 1, 0, 1, 0, 2}}
	ids := []string{"minecraft:pillager", "minecraft:vindicator", "minecraft:evoker", "minecraft:witch", "minecraft:ravager"}
	out := make([]raidWaveMember, 0, len(ids))
	for i, id := range ids {
		count := counts[i][min(index, 7)]
		bonus := 0
		switch i {
		case 0, 1:
			limit := 1
			if difficulty == DifficultyHard {
				limit = 2
			}
			if difficulty == DifficultyEasy || difficulty == DifficultyNormal || difficulty == DifficultyHard {
				bonus = tx.World().r.IntN(limit + 1)
			}
		case 3:
			if difficulty != DifficultyEasy && wave > 2 && wave != 4 {
				bonus = tx.World().r.IntN(2)
			}
		case 4:
			if difficulty != DifficultyEasy && wave > groups {
				bonus = tx.World().r.IntN(2)
			}
		}
		_ = regional
		count += bonus
		if count > 0 {
			out = append(out, raidWaveMember{id: id, count: count, leader: i == 0})
		}
	}
	if omen > 1 && wave > groups {
		for i := range out {
			if out[i].id == "minecraft:pillager" {
				out[i].leader = true
			}
		}
	}
	return out
}

func (tx *Tx) raidSpawnPosition(r *Raid) (cube.Pos, bool) {
	r.mu.RLock()
	cooldown, center := r.cooldown, r.center
	r.mu.RUnlock()
	seconds := min(max(cooldown/20, 0), 15)
	distanceScale := max(0.0, 0.22*float64(seconds)-0.24)
	angle := tx.World().r.Float64() * 2 * math.Pi
	for attempt := range 8 {
		a := angle + math.Pi*float64(attempt)/8
		x := center[0] + int(math.Floor(math.Cos(a)*32*distanceScale)) + tx.World().r.IntN(3)*int(distanceScale)
		z := center[2] + int(math.Floor(math.Sin(a)*32*distanceScale)) + tx.World().r.IntN(3)*int(distanceScale)
		if !tx.ChunkLoaded(ChunkPos{int32(x >> 4), int32(z >> 4)}) {
			// Not generated yet: the owner does not wait for it.
			continue
		}
		y := tx.HighestBlock(x, z)
		candidate := cube.Pos{x, y, z}
		airPos := candidate.Side(cube.FaceUp)
		headPos := airPos.Side(cube.FaceUp)
		if absInt(y-center[1]) <= raidVillageRadius && (!tx.POIs().IsVillage(candidate) || seconds <= 7) && tx.Block(candidate).Model().FaceSolid(candidate, cube.FaceUp, tx) && len(tx.Block(airPos).Model().BBox(airPos, tx)) == 0 && len(tx.Block(headPos).Model().BBox(headPos, tx)) == 0 {
			return airPos, true
		}
	}
	return cube.Pos{}, false
}

func (tx *Tx) updateRaidBar(r *Raid) {
	currentHealth := 0.0
	for _, memberID := range r.snapshotMembers() {
		entity, ok := tx.EntityByUUID(memberID)
		if !ok {
			continue
		}
		if health, ok := entity.(interface{ Health() float64 }); ok {
			if h := health.Health(); isFiniteFloat64(h) && h > 0 {
				currentHealth += h
			}
		}
	}
	r.mu.RLock()
	totalHealth, status, center := r.totalHealth, r.status, r.center
	r.mu.RUnlock()
	percentage := 1.0
	if totalHealth > 0 && isFiniteFloat64(totalHealth) {
		percentage = currentHealth / totalHealth
	}
	if !isFiniteFloat64(percentage) {
		percentage = 0
	}
	percentage = max(0.0, min(1.0, percentage))
	text := "Raid"
	if status == RaidVictory {
		text = "Raid Victory"
	}
	if status == RaidDefeat {
		text = "Raid Defeat"
	}
	barChanged := !r.barShown || text != r.barText || percentage != r.barPercent
	r.barShown, r.barText, r.barPercent = true, text, percentage
	id := fmt.Sprintf("%s%d", raidIDBossBarPrefix, r.id)
	var bar bossbar.BossBar
	barReady := false
	nextViewers := make(map[uuid.UUID]*EntityHandle, len(r.barViewers))
	for player := range tx.Players() {
		pid := player.H().UUID()
		_, wasShown := r.barViewers[pid]
		distance := player.Position().Sub(mgl64.Vec3{float64(center[0]), float64(center[1]), float64(center[2])}).LenSqr()
		inRange := distance <= float64(raidVillageRadius*raidVillageRadius)
		if inRange {
			nextViewers[pid] = player.H()
		}
		viewer, ok := player.(interface {
			SendBossBar(bossbar.BossBar)
			RemoveBossBarID(string)
		})
		if !ok {
			continue
		}
		// Showing a player the bar is its own: a panic of it is blamed on it.
		if inRange && (!wasShown || barChanged) {
			if !barReady {
				bar = bossbar.New(text).WithID(id).WithColour(bossbar.Red()).WithHealthPercentage(percentage)
				barReady = true
			}
			sent := false
			tx.ActOn(player, func() {
				viewer.SendBossBar(bar)
				sent = true
			})
			if !sent {
				delete(nextViewers, pid)
			}
		} else if !inRange && wasShown {
			tx.ActOn(player, func() { viewer.RemoveBossBarID(id) })
		}
	}
	for pid, handle := range r.barViewers {
		if _, ok := nextViewers[pid]; !ok {
			if _, stillInWorld := tx.EntityByUUID(pid); !stillInWorld {
				removeRaidBarViaHandle(handle, id)
			}
		}
	}
	r.barViewers = nextViewers
}

func (tx *Tx) hideRaidBar(r *Raid) {
	if !r.barShown && len(r.barViewers) == 0 {
		return
	}
	id := fmt.Sprintf("%s%d", raidIDBossBarPrefix, r.id)
	for pid, handle := range r.barViewers {
		if player, ok := tx.EntityByUUID(pid); ok {
			if viewer, ok := player.(interface{ RemoveBossBarID(string) }); ok {
				tx.ActOn(player, func() { viewer.RemoveBossBarID(id) })
			}
		} else {
			removeRaidBarViaHandle(handle, id)
		}
	}
	clear(r.barViewers)
	r.barShown = false
}

func removeRaidBarViaHandle(handle *EntityHandle, id string) {
	if handle == nil || handle.Closed() {
		return
	}
	handle.Do(func(_ *Tx, e Entity) {
		if viewer, ok := e.(interface{ RemoveBossBarID(string) }); ok {
			viewer.RemoveBossBarID(id)
		}
	})
}

type raidSave struct {
	ID               int64       `json:"id"`
	Center           cube.Pos    `json:"center"`
	Status           RaidStatus  `json:"status"`
	Active           bool        `json:"active"`
	Started          bool        `json:"started"`
	TicksActive      int64       `json:"ticks_active"`
	OmenLevel        int         `json:"omen_level"`
	GroupsSpawned    int         `json:"groups_spawned"`
	GroupCount       int         `json:"group_count"`
	Cooldown         int         `json:"cooldown"`
	PostRaidTicks    int         `json:"post_raid_ticks"`
	CelebrationTicks int         `json:"celebration_ticks"`
	SpawnFailures    int         `json:"spawn_failures"`
	TotalHealth      float64     `json:"total_health"`
	Members          []uuid.UUID `json:"members"`
	Heroes           []uuid.UUID `json:"heroes"`
}

func (w *World) raidDataNamespace() string {
	return fmt.Sprintf("raids:%s", dimensionStorageKey(w.Dimension()))
}

func (w *World) loadRaids() {
	provider, ok := w.conf.Provider.(worldDataProvider)
	if !ok {
		return
	}
	data, err := provider.LoadWorldData(w.raidDataNamespace())
	if err != nil {
		if err != leveldb.ErrNotFound {
			w.log.Error("load raid data: " + err.Error())
		}
		return
	}
	var records []raidSave
	if err := json.Unmarshal(data, &records); err != nil {
		w.log.Error("decode raid data: " + err.Error())
		return
	}
	for _, saved := range records {
		if saved.ID <= 0 {
			continue
		}
		totalHealth := saved.TotalHealth
		if !isFiniteFloat64(totalHealth) || totalHealth < 0 {
			totalHealth = 0
		}
		raid := &Raid{
			id: saved.ID, center: saved.Center, status: saved.Status, active: saved.Active,
			started: saved.Started, ticksActive: saved.TicksActive, omenLevel: min(5, max(0, saved.OmenLevel)),
			groupsSpawned: saved.GroupsSpawned, groupCount: saved.GroupCount, cooldown: min(max(saved.Cooldown, -1), raidWaveCooldown),
			postRaidTicks: saved.PostRaidTicks, celebrationTicks: saved.CelebrationTicks, spawnFailures: saved.SpawnFailures, totalHealth: totalHealth,
			members: make(map[uuid.UUID]struct{}, len(saved.Members)), heroes: make(map[uuid.UUID]struct{}, len(saved.Heroes)),
		}
		for _, member := range saved.Members {
			raid.members[member] = struct{}{}
			w.raidByRaider[member] = raid.id
		}
		for _, hero := range saved.Heroes {
			raid.heroes[hero] = struct{}{}
		}
		w.raids[raid.id] = raid
		if raid.id > w.nextRaidID {
			w.nextRaidID = raid.id
		}
	}
}

// encodeRaids encodes the raids of the world for a save.
func (w *World) encodeRaids() ([]byte, error) {
	ids := make([]int64, 0, len(w.raids))
	for id := range w.raids {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	records := make([]raidSave, 0, len(ids))
	for _, id := range ids {
		raid := w.raids[id]
		if raid == nil {
			continue
		}
		raid.mu.RLock()
		members := make([]uuid.UUID, 0, len(raid.members))
		for member := range raid.members {
			members = append(members, member)
		}
		heroes := make([]uuid.UUID, 0, len(raid.heroes))
		for hero := range raid.heroes {
			heroes = append(heroes, hero)
		}
		rec := raidSave{
			ID: raid.id, Center: raid.center, Status: raid.status, Active: raid.active,
			Started: raid.started, TicksActive: raid.ticksActive, OmenLevel: raid.omenLevel,
			GroupsSpawned: raid.groupsSpawned, GroupCount: raid.groupCount, Cooldown: raid.cooldown,
			PostRaidTicks: raid.postRaidTicks, CelebrationTicks: raid.celebrationTicks, SpawnFailures: raid.spawnFailures, TotalHealth: raid.totalHealth,
		}
		raid.mu.RUnlock()
		sort.Slice(members, func(i, j int) bool { return members[i].String() < members[j].String() })
		sort.Slice(heroes, func(i, j int) bool { return heroes[i].String() < heroes[j].String() })
		rec.Members, rec.Heroes = members, heroes
		records = append(records, rec)
	}
	return json.Marshal(records)
}
