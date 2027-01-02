package block

import (
	"slices"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// TrialSpawnerState is the stage of its trial a trial spawner is in, the
// trial_spawner_state block property.
type TrialSpawnerState uint8

const (
	TrialSpawnerInactive TrialSpawnerState = iota
	TrialSpawnerWaitingForPlayers
	TrialSpawnerActive
	TrialSpawnerWaitingForReward
	TrialSpawnerEjectingReward
	TrialSpawnerCooldown
)

// lightLevel returns the light a trial spawner emits in the state.
func (s TrialSpawnerState) lightLevel() uint8 {
	switch s {
	case TrialSpawnerWaitingForPlayers:
		return 4
	case TrialSpawnerActive, TrialSpawnerWaitingForReward, TrialSpawnerEjectingReward:
		return 8
	}
	return 0
}

// TrialSpawner spawns waves of mobs for the players near it and ejects a
// reward for each of them once the mobs are defeated. Its behaviour is ported
// from Java's TrialSpawner and its block actor is saved as BDS saves it.
type TrialSpawner struct {
	solid
	transparent
	State   TrialSpawnerState
	Ominous bool

	// data is the block actor, shared by the copies of the block.
	data *trialSpawnerData
}

// NewTrialSpawner returns a trial spawner with the default configuration,
// which spawns nothing until a spawn egg is used on it.
func NewTrialSpawner() TrialSpawner {
	return TrialSpawner{data: newTrialSpawnerData()}
}

func (s TrialSpawner) withData() TrialSpawner {
	if s.data == nil {
		s.data = newTrialSpawnerData()
	}
	return s
}

// LightEmissionLevel ...
func (s TrialSpawner) LightEmissionLevel() uint8 {
	return s.State.lightLevel()
}

// BreakInfo ...
func (s TrialSpawner) BreakInfo() BreakInfo {
	return newBreakInfo(50, alwaysHarvestable, pickaxeEffective, simpleDrops())
}

// EncodeItem ...
func (s TrialSpawner) EncodeItem() (string, int16) {
	return "minecraft:trial_spawner", 0
}

// EncodeBlock ...
func (s TrialSpawner) EncodeBlock() (string, map[string]any) {
	return "minecraft:trial_spawner", map[string]any{"trial_spawner_state": int32(s.State), "ominous": boolByte(s.Ominous)}
}

// Hash ...
func (s TrialSpawner) Hash() (uint64, uint64) {
	return hashTrialSpawner, uint64(s.State) | uint64(boolByte(s.Ominous))<<3
}

// WithEntity returns the trial spawner set to spawn the entity with the name
// passed, as a spawn egg sets it: its trial starts over with both of its
// configurations spawning only that entity.
func (s TrialSpawner) WithEntity(entity string) world.Block {
	s = s.withData()
	d := s.data.clone()
	d.reset()
	potentials := []trialSpawnPotential{{data: map[string]any{"entity": map[string]any{"id": entity}}, weight: 1}}
	normal, ominous := d.normal.config(), d.ominous.config()
	normal.spawnPotentials, ominous.spawnPotentials = potentials, potentials
	d.normal, d.ominous = trialConfigRef{inline: &normal}, trialConfigRef{inline: &ominous}
	s.data, s.State = d, TrialSpawnerInactive
	return s
}

const (
	trialDefaultCooldown    = 36000
	trialDefaultPlayerRange = 14
	trialMobTrackingRange   = 47
	trialItemSpawnerDelay   = 160
)

// trialSpawnerData is the block actor of a trial spawner: the FullConfig and
// TrialSpawnerStateData of Java.
type trialSpawnerData struct {
	normal, ominous      trialConfigRef
	targetCooldownLength int
	requiredPlayerRange  int

	// players and mobs are the actor unique IDs of the players detected and
	// the mobs spawned that are still tracked.
	players, mobs   []int64
	cooldownEndsAt  int64
	nextMobSpawnsAt int64
	// totalMobsSpawned counts the mobs of the current trial.
	totalMobsSpawned int
	// next is the Java SpawnData of the mob to spawn next, nil before one is
	// chosen, and nextWeight the weight of the potential it was chosen from.
	next       map[string]any
	nextWeight int
	// ejecting is the loot table rewards are ejected from.
	ejecting string
	// dispensing caches the items an ominous spawner drops on players.
	dispensing []trialDispensedItem
}

type trialDispensedItem struct {
	stack  item.Stack
	weight int
}

func newTrialSpawnerData() *trialSpawnerData {
	return &trialSpawnerData{targetCooldownLength: trialDefaultCooldown, requiredPlayerRange: trialDefaultPlayerRange}
}

func (d *trialSpawnerData) clone() *trialSpawnerData {
	c := *d
	c.players, c.mobs = slices.Clone(d.players), slices.Clone(d.mobs)
	return &c
}

// reset ports TrialSpawnerStateData.reset.
func (d *trialSpawnerData) reset() {
	d.mobs, d.next = nil, nil
	d.resetStatistics()
}

// resetStatistics ports TrialSpawnerStateData.resetStatistics.
func (d *trialSpawnerData) resetStatistics() {
	d.players = nil
	d.totalMobsSpawned, d.nextMobSpawnsAt, d.cooldownEndsAt = 0, 0, 0
}

// trialSpawnEntityID returns the id of the entity of a Java SpawnData.
func trialSpawnEntityID(spawnData map[string]any) string {
	entity, _ := spawnData["entity"].(map[string]any)
	id, _ := entity["id"].(string)
	return id
}

// config returns the configuration the spawner uses now.
func (s TrialSpawner) config() trialSpawnerConfig {
	if s.Ominous {
		return s.data.ominous.config()
	}
	return s.data.normal.config()
}
