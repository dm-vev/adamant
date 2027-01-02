package block

import (
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
)

// EncodeNBT ...
func (s TrialSpawner) EncodeNBT() map[string]any {
	d := s.withData().data
	stateMap := map[string]any{}
	m := map[string]any{
		"id":                    "TrialSpawner",
		"normal_config":         d.normal.encode("normal_config", d.targetCooldownLength, stateMap),
		"ominous_config":        d.ominous.encode("ominous_config", d.targetCooldownLength, stateMap),
		"required_player_range": int32(d.requiredPlayerRange),
		"registered_players":    uniqueIDCompoundsNBT(d.players),
		"current_mobs":          uniqueIDCompoundsNBT(d.mobs),
		"total_mobs_spawned":    int32(d.totalMobsSpawned),
		"next_mob_spawns_at":    d.nextMobSpawnsAt,
		"cooldown_end_at":       d.cooldownEndsAt,
	}
	if spawnData := d.bedrockSpawnData(); spawnData != nil {
		m["spawn_data"] = spawnData
	}
	if d.next != nil {
		stateMap["spawn_data"] = world.CloneNativeEntityNBT(d.next)
	}
	if d.ejecting != "" {
		m["selected_loot_table"] = loot.BedrockTablePath(d.ejecting)
	}
	if d.normal.key != "" && d.ominous.key != "" && d.targetCooldownLength != trialDefaultCooldown {
		stateMap["target_cooldown_length"] = int32(d.targetCooldownLength)
	}
	if len(stateMap) != 0 {
		m["adamant:state"] = stateMap
	}
	return m
}

// UpdateNBT returns what BDS updates trial spawners on clients with: the mob
// it spins inside, if it has one.
func (s TrialSpawner) UpdateNBT() map[string]any {
	if spawnData := s.withData().data.bedrockSpawnData(); spawnData != nil {
		return map[string]any{"spawn_data": spawnData}
	}
	return nil
}

// DecodeNBT reads a trial spawner saved by BDS, placed from a structure
// template, or saved by earlier Adamant versions.
func (s TrialSpawner) DecodeNBT(m map[string]any) any {
	d := newTrialSpawnerData()
	stateMap, ok := m["adamant:state"].(map[string]any)
	if !ok {
		stateMap, _ = m["adamant:java"].(map[string]any)
	}
	d.normal = decodeTrialConfigRef(m["normal_config"], stateMap["normal_config"])
	d.ominous = decodeTrialConfigRef(m["ominous_config"], stateMap["ominous_config"])
	if r, ok := trialInteger(m["required_player_range"]); ok && r >= 1 && r <= 128 {
		d.requiredPlayerRange = int(r)
	}
	// Either configuration may be the only one saved inline.
	normal, _ := m["normal_config"].(map[string]any)
	ominous, _ := m["ominous_config"].(map[string]any)
	for _, source := range []map[string]any{stateMap, normal, m, ominous} {
		if n, ok := trialInteger(source["target_cooldown_length"]); ok && n >= 0 {
			d.targetCooldownLength = int(n)
			break
		}
	}
	const trialMaxTrackedIDs = 128
	d.players = readUniqueIDs(m["registered_players"], trialMaxTrackedIDs)
	d.mobs = readUniqueIDs(m["current_mobs"], trialMaxTrackedIDs)
	if n, ok := trialInteger(m["total_mobs_spawned"]); ok && n > 0 {
		d.totalMobsSpawned = int(n)
	}
	d.nextMobSpawnsAt, _ = trialInteger(m["next_mob_spawns_at"])
	if n, ok := trialInteger(m["cooldown_end_at"]); ok {
		d.cooldownEndsAt = n
	} else {
		d.cooldownEndsAt, _ = trialInteger(m["cooldown_ends_at"])
	}
	spawnData, _ := m["spawn_data"].(map[string]any)
	if w, ok := trialInteger(spawnData["Weight"]); ok {
		d.nextWeight = int(w)
	}
	if next, ok := stateMap["spawn_data"].(map[string]any); ok {
		d.next = world.CloneNativeEntityNBT(next)
	} else if typeID, _ := spawnData["TypeId"].(string); typeID != "" {
		d.next = map[string]any{"entity": map[string]any{"id": typeID}}
	} else if _, ok := spawnData["entity"]; ok {
		d.next = world.CloneNativeEntityNBT(spawnData)
	}
	for _, key := range []string{"selected_loot_table", "ejecting_loot_table"} {
		if table, _ := m[key].(string); table != "" {
			d.ejecting = loot.TableKey(table)
			break
		}
	}
	s.data = d
	return s
}

// bedrockSpawnData returns the spawn_data compound BDS saves and clients show
// the spinning mob from, or nil if no mob is chosen.
func (d *trialSpawnerData) bedrockSpawnData() map[string]any {
	id := trialSpawnEntityID(d.next)
	if id == "" {
		return nil
	}
	return map[string]any{"TypeId": world.BedrockEntityIdentifier(id), "Weight": int32(max(d.nextWeight, 1))}
}
