package block

import (
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
)

// Tick runs the trial of the spawner, ported from TrialSpawner.tickServer.
func (s TrialSpawner) Tick(currentTick int64, pos cube.Pos, tx *world.Tx) {
	t := trialSpawnerTick{s: s, pos: pos, tx: tx, tick: currentTick, dirty: s.data == nil}
	t.s = s.withData()
	random := vanilla.NewXoroshiroRandom(rand.Int64())
	t.random = &random
	before := t.s
	d := t.s.data
	if t.untrackMobs() {
		d.nextMobSpawnsAt = currentTick + int64(t.s.config().ticksBetweenSpawn)
		t.dirty = true
	}
	if next := t.nextState(); next != t.s.State {
		t.s.State = next
	}
	switch {
	case t.s.State != before.State || t.s.Ominous != before.Ominous || t.updated:
		tx.SetBlock(pos, t.s, nil)
	case t.dirty:
		tx.SetBlockEntity(pos, t.s)
	}
}

// trialSpawnerTick holds a trial spawner through one tick. updated is set
// where Java marks the spawner updated, which clients are sent, and dirty
// where only its saved data changed.
type trialSpawnerTick struct {
	s              TrialSpawner
	pos            cube.Pos
	tx             *world.Tx
	tick           int64
	random         *vanilla.Random
	dirty, updated bool
}

// nextState ports TrialSpawnerState.tickAndGetNext.
func (t *trialSpawnerTick) nextState() TrialSpawnerState {
	d, config := t.s.data, t.s.config()
	switch state := t.s.State; state {
	case TrialSpawnerInactive:
		if t.hasDisplayEntity() {
			return TrialSpawnerWaitingForPlayers
		}
	case TrialSpawnerWaitingForPlayers:
		if !trialCanSpawnInLevel(t.tx) {
			t.resetStatistics()
			return state
		}
		if !t.hasMobToSpawn() {
			return TrialSpawnerInactive
		}
		t.tryDetectPlayers()
		if len(d.players) != 0 {
			return TrialSpawnerActive
		}
	case TrialSpawnerActive:
		if !trialCanSpawnInLevel(t.tx) {
			t.resetStatistics()
			return TrialSpawnerWaitingForPlayers
		}
		if !t.hasMobToSpawn() {
			return TrialSpawnerInactive
		}
		additional := max(0, len(d.players)-1)
		t.tryDetectPlayers()
		if t.s.Ominous {
			t.spawnOminousItemSpawner()
		}
		if d.totalMobsSpawned >= config.targetTotalMobs(additional) {
			if len(d.mobs) == 0 {
				d.cooldownEndsAt = t.tick + int64(d.targetCooldownLength)
				d.totalMobsSpawned, d.nextMobSpawnsAt = 0, 0
				t.dirty = true
				return TrialSpawnerWaitingForReward
			}
		} else if t.tick >= d.nextMobSpawnsAt && len(d.mobs) < config.targetSimultaneousMobs(additional) {
			if id, ok := t.spawnMob(); ok {
				d.mobs = append(d.mobs, id)
				d.totalMobsSpawned++
				d.nextMobSpawnsAt = t.tick + int64(config.ticksBetweenSpawn)
				t.dirty = true
				if potential, ok := pickTrialSpawnPotential(config.spawnPotentials, t.random); ok {
					d.next, d.nextWeight = potential.data, potential.weight
					t.updated = true
				}
			}
		}
	case TrialSpawnerWaitingForReward:
		if t.tick >= d.cooldownEndsAt-int64(d.targetCooldownLength)+40 {
			t.tx.PlaySound(t.pos.Vec3Centre(), sound.Custom{Name: "block.trial_spawner.open_shutter", Volume: 1, Pitch: 1})
			return TrialSpawnerEjectingReward
		}
	case TrialSpawnerEjectingReward:
		if (t.tick-(d.cooldownEndsAt-int64(d.targetCooldownLength)))%30 != 0 {
			return state
		}
		if len(d.players) == 0 {
			t.tx.PlaySound(t.pos.Vec3Centre(), sound.Custom{Name: "block.trial_spawner.close_shutter", Volume: 1, Pitch: 1})
			d.ejecting = ""
			t.dirty = true
			return TrialSpawnerCooldown
		}
		if d.ejecting == "" {
			d.ejecting, _ = pickTrialLootTable(config.lootTablesToEject, t.random)
		}
		if d.ejecting != "" {
			t.ejectReward(d.ejecting)
		}
		d.players = d.players[1:]
		t.dirty = true
	case TrialSpawnerCooldown:
		t.tryDetectPlayers()
		if len(d.players) != 0 {
			d.totalMobsSpawned, d.nextMobSpawnsAt = 0, 0
			t.dirty = true
			return TrialSpawnerActive
		}
		if t.tick >= d.cooldownEndsAt {
			t.s.Ominous = false
			d.reset()
			t.dirty = true
			return TrialSpawnerWaitingForPlayers
		}
	}
	return t.s.State
}

// resetStatistics resets the statistics of the trial, which a spawner that
// may not spawn does every tick.
func (t *trialSpawnerTick) resetStatistics() {
	d := t.s.data
	if len(d.players) != 0 || d.totalMobsSpawned != 0 || d.nextMobSpawnsAt != 0 || d.cooldownEndsAt != 0 {
		d.resetStatistics()
		t.dirty = true
	}
}

// untrackMobs stops tracking the mobs that are gone, dead or too far away,
// as TrialSpawner.shouldMobBeUntracked selects them. It reports if any were.
func (t *trialSpawnerTick) untrackMobs() bool {
	d := t.s.data
	before := len(d.mobs)
	d.mobs = slices.DeleteFunc(d.mobs, func(id int64) bool {
		e, ok := t.tx.EntityByUniqueID(id)
		if !ok {
			return true
		}
		if dead, ok := e.(interface{ Dead() bool }); ok && dead.Dead() {
			return true
		}
		return cube.PosFromVec3(e.Position()).Sub(t.pos).Vec3().LenSqr() > trialMobTrackingRange*trialMobTrackingRange
	})
	return len(d.mobs) != before
}

// nextSpawnData ports TrialSpawnerStateData.getOrCreateNextSpawnData.
func (t *trialSpawnerTick) nextSpawnData() map[string]any {
	d := t.s.data
	if d.next != nil {
		return d.next
	}
	if potential, ok := pickTrialSpawnPotential(t.s.config().spawnPotentials, t.random); ok {
		d.next, d.nextWeight = potential.data, potential.weight
	} else {
		d.next, d.nextWeight = map[string]any{"entity": map[string]any{}}, 0
	}
	t.updated = true
	return d.next
}

// hasDisplayEntity reports if the spawner has a mob to show spinning inside
// it, which Java's INACTIVE state waits for.
func (t *trialSpawnerTick) hasDisplayEntity() bool {
	id := trialSpawnEntityID(t.nextSpawnData())
	if id == "" {
		return false
	}
	_, ok := t.tx.World().EntityRegistry().Lookup(id)
	return ok
}

// hasMobToSpawn ports TrialSpawnerStateData.hasMobToSpawn.
func (t *trialSpawnerTick) hasMobToSpawn() bool {
	return trialSpawnEntityID(t.nextSpawnData()) != "" || len(t.s.config().spawnPotentials) != 0
}

// tryDetectPlayers ports TrialSpawnerStateData.tryDetectPlayers.
func (t *trialSpawnerTick) tryDetectPlayers() {
	d := t.s.data
	if (blockPosLong(t.pos)+t.tick)%20 != 0 || (t.s.State == TrialSpawnerCooldown && t.s.Ominous) {
		return
	}
	r := float64(d.requiredPlayerRange)
	inSight := trialPlayersNear(t.tx, t.pos, r, false, true)
	becameOminous := false
	if !t.s.Ominous && len(inSight) != 0 {
		if player, ok := findOminousPlayer(inSight); ok {
			t.tx.AddParticle(trialEyePosition(player), particle.TrialSpawnerBecomeOminous{})
			t.applyOminous()
			becameOminous = true
		}
	}
	if t.s.State == TrialSpawnerCooldown && !becameOminous {
		return
	}
	found := inSight
	if len(d.players) != 0 {
		found = trialPlayersNear(t.tx, t.pos, r, false, false)
	}
	added := false
	for _, p := range found {
		if id := p.H().UniqueID(); !containsID(d.players, id) {
			d.players, added = append(d.players, id), true
		}
	}
	if added {
		d.nextMobSpawnsAt = max(t.tick+40, d.nextMobSpawnsAt)
		t.dirty = true
		if !becameOminous {
			t.tx.AddParticle(t.pos.Vec3(), particle.TrialSpawnerDetection{Players: len(d.players), Ominous: t.s.Ominous})
		}
	}
}

// findOminousPlayer returns the first player with Trial Omen, or else the
// last with Bad Omen, which it turns into Trial Omen.
func findOminousPlayer(players []world.Entity) (world.Entity, bool) {
	var badOmen world.Entity
	for _, p := range players {
		holder, ok := p.(trialOmenHolder)
		if !ok {
			continue
		}
		if _, ok := holder.Effect(effect.TrialOmen); ok {
			return p, true
		}
		if _, ok := holder.Effect(effect.BadOmen); ok {
			badOmen = p
		}
	}
	if badOmen == nil {
		return nil, false
	}
	holder := badOmen.(trialOmenHolder)
	omen, _ := holder.Effect(effect.BadOmen)
	holder.RemoveEffect(effect.BadOmen)
	holder.AddEffect(effect.New(effect.TrialOmen, 1, time.Duration(18000*omen.Level())*time.Second/20))
	return badOmen, true
}

type trialOmenHolder interface {
	Effect(effect.Type) (effect.Effect, bool)
	AddEffect(effect.Effect)
	RemoveEffect(effect.Type)
}

// applyOminous turns the spawner ominous, ported from TrialSpawner.applyOminous
// and TrialSpawnerStateData.resetAfterBecomingOminous. Its mobs are removed.
func (t *trialSpawnerTick) applyOminous() {
	d := t.s.data
	t.s.Ominous = true
	t.tx.AddParticle(t.pos.Vec3(), particle.TrialSpawnerBecomeOminous{})
	t.tx.PlaySound(t.pos.Vec3Centre(), sound.Custom{Name: "block.trial_spawner.ominous_activate", Volume: 1, Pitch: 1})
	for _, id := range d.mobs {
		if e, ok := t.tx.EntityByUniqueID(id); ok {
			t.tx.AddParticle(cube.PosFromVec3(e.Position()).Vec3(), particle.TrialSpawnerSpawning{})
			t.tx.RemoveEntity(e)
		}
	}
	ominous := d.ominous.config()
	if len(ominous.spawnPotentials) != 0 {
		d.next = nil
	}
	d.totalMobsSpawned, d.mobs = 0, nil
	d.nextMobSpawnsAt = t.tick + int64(ominous.ticksBetweenSpawn)
	d.cooldownEndsAt = t.tick + trialItemSpawnerDelay
	t.updated = true
}

// trialCanSpawnInLevel ports TrialSpawner.canSpawnInLevel: spawning needs
// spawner_blocks_work, a difficulty other than peaceful and spawn_mobs.
func trialCanSpawnInLevel(tx *world.Tx) bool {
	w := tx.World()
	return w.GameRuleBool("spawner_blocks_work") && w.Difficulty() != world.DifficultyPeaceful && w.SpawnMobsEnabled()
}

// blockPosLong packs a block position as Java's BlockPos.asLong does.
func blockPosLong(p cube.Pos) int64 {
	return int64(p.X()&0x3ffffff)<<38 | int64(p.Z()&0x3ffffff)<<12 | int64(p.Y()&0xfff)
}
