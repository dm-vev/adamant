package block

import (
	"log/slog"
	"math"
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
)

// trialSpawnerConfig is a TrialSpawnerConfig of Java: how a trial spawner
// spawns mobs and what it rewards. Loot tables are Java keys.
type trialSpawnerConfig struct {
	spawnRange                     int
	totalMobs                      float64
	simultaneousMobs               float64
	totalMobsAddedPerPlayer        float64
	simultaneousMobsAddedPerPlayer float64
	ticksBetweenSpawn              int
	spawnPotentials                []trialSpawnPotential
	lootTablesToEject              []trialLootChoice
	itemsToDropWhenOminous         string
}

// trialSpawnPotential is a weighted Java SpawnData.
type trialSpawnPotential struct {
	data   map[string]any
	weight int
}

type trialLootChoice struct {
	table  string
	weight int
}

// defaultTrialSpawnerConfig returns TrialSpawnerConfig.DEFAULT.
func defaultTrialSpawnerConfig() trialSpawnerConfig {
	return trialSpawnerConfig{
		spawnRange: 4, totalMobs: 6, simultaneousMobs: 2, totalMobsAddedPerPlayer: 2, simultaneousMobsAddedPerPlayer: 1,
		ticksBetweenSpawn: 40,
		lootTablesToEject: []trialLootChoice{
			{table: "minecraft:spawners/trial_chamber/consumables", weight: 1},
			{table: "minecraft:spawners/trial_chamber/key", weight: 1},
		},
		itemsToDropWhenOminous: "minecraft:spawners/trial_chamber/items_to_drop_when_ominous",
	}
}

func (c trialSpawnerConfig) targetTotalMobs(additionalPlayers int) int {
	return int(math.Floor(c.totalMobs + c.totalMobsAddedPerPlayer*float64(additionalPlayers)))
}

func (c trialSpawnerConfig) targetSimultaneousMobs(additionalPlayers int) int {
	return int(math.Floor(c.simultaneousMobs + c.simultaneousMobsAddedPerPlayer*float64(additionalPlayers)))
}

// decodeTrialConfig reads the keys of a configuration set in m over c. Java
// and BDS name them alike; BDS names loot tables by path.
func decodeTrialConfig(c *trialSpawnerConfig, m map[string]any) {
	if n, ok := trialInteger(m["spawn_range"]); ok && n >= 1 && n <= 128 {
		c.spawnRange = int(n)
	}
	for key, field := range map[string]*float64{
		"total_mobs": &c.totalMobs, "simultaneous_mobs": &c.simultaneousMobs,
		"total_mobs_added_per_player": &c.totalMobsAddedPerPlayer, "simultaneous_mobs_added_per_player": &c.simultaneousMobsAddedPerPlayer,
	} {
		if n, ok := trialNumber(m[key]); ok && n >= 0 {
			*field = n
		}
	}
	if n, ok := trialInteger(m["ticks_between_spawn"]); ok && n >= 0 {
		c.ticksBetweenSpawn = int(n)
	}
	const maxTrialConfigEntries = 64
	if raw, ok := m["spawn_potentials"].([]any); ok {
		c.spawnPotentials = make([]trialSpawnPotential, 0, min(len(raw), maxTrialConfigEntries))
		for _, value := range raw {
			if len(c.spawnPotentials) >= maxTrialConfigEntries {
				break
			}
			entry, _ := value.(map[string]any)
			data, _ := entry["data"].(map[string]any)
			if data == nil {
				continue
			}
			weight, _ := trialInteger(entry["weight"])
			c.spawnPotentials = append(c.spawnPotentials, trialSpawnPotential{data: world.CloneNativeEntityNBT(data), weight: max(int(weight), 1)})
		}
	}
	if raw, ok := m["loot_tables_to_eject"].([]any); ok {
		c.lootTablesToEject = make([]trialLootChoice, 0, min(len(raw), maxTrialConfigEntries))
		for _, value := range raw {
			if len(c.lootTablesToEject) >= maxTrialConfigEntries {
				break
			}
			entry, _ := value.(map[string]any)
			table, _ := entry["data"].(string)
			if table == "" {
				continue
			}
			weight, _ := trialInteger(entry["weight"])
			c.lootTablesToEject = append(c.lootTablesToEject, trialLootChoice{table: loot.TableKey(table), weight: max(int(weight), 1)})
		}
	}
	if table, _ := m["items_to_drop_when_ominous"].(string); table != "" {
		c.itemsToDropWhenOminous = loot.TableKey(table)
	}
}

// bedrockNBT encodes the configuration inline as BDS saves it, which keeps
// the target cooldown length in each configuration. BDS saves no spawn
// potentials.
func (c trialSpawnerConfig) bedrockNBT(targetCooldownLength int) map[string]any {
	tables := make([]any, len(c.lootTablesToEject))
	for i, choice := range c.lootTablesToEject {
		tables[i] = map[string]any{"data": loot.BedrockTablePath(choice.table), "weight": int32(choice.weight)}
	}
	return map[string]any{
		"spawn_range":                        int32(c.spawnRange),
		"total_mobs":                         float32(c.totalMobs),
		"simultaneous_mobs":                  float32(c.simultaneousMobs),
		"total_mobs_added_per_player":        float32(c.totalMobsAddedPerPlayer),
		"simultaneous_mobs_added_per_player": float32(c.simultaneousMobsAddedPerPlayer),
		"ticks_between_spawn":                int32(c.ticksBetweenSpawn),
		"target_cooldown_length":             int32(targetCooldownLength),
		"loot_tables_to_eject":               tables,
		"items_to_drop_when_ominous":         loot.BedrockTablePath(c.itemsToDropWhenOminous),
	}
}

// trialConfigRef is a configuration of a trial spawner: a key of the trial
// spawner configurations of Java, which BDS saves by the same name, or one
// held inline.
type trialConfigRef struct {
	key    string
	inline *trialSpawnerConfig
}

// config returns the configuration referred to. An unknown key falls back to
// the default configuration, as Java does when it can't decode one.
func (r trialConfigRef) config() trialSpawnerConfig {
	if r.key != "" {
		if c, ok := trialSpawnerConfigs()[r.key]; ok {
			return c
		}
	} else if r.inline != nil {
		return *r.inline
	}
	return defaultTrialSpawnerConfig()
}

// encode returns the value saved for the configuration under name. The spawn
// potentials of an inline configuration, which BDS has no field for, are kept
// in adamant:state.
func (r trialConfigRef) encode(name string, targetCooldownLength int, stateMap map[string]any) any {
	if r.key != "" {
		return r.key
	}
	c := r.config()
	if len(c.spawnPotentials) != 0 {
		potentials := make([]any, len(c.spawnPotentials))
		for i, potential := range c.spawnPotentials {
			potentials[i] = map[string]any{"data": world.CloneNativeEntityNBT(potential.data), "weight": int32(potential.weight)}
		}
		stateMap[name] = map[string]any{"spawn_potentials": potentials}
	}
	return c.bedrockNBT(targetCooldownLength)
}

// decodeTrialConfigRef reads a configuration saved as a key or inline, with
// the Java fields kept beside an inline one.
func decodeTrialConfigRef(v, stateMap any) trialConfigRef {
	if key, ok := v.(string); ok && key != "" {
		if _, known := trialSpawnerConfigs()[key]; known || stateMap == nil {
			return trialConfigRef{key: key}
		}
	}
	m, _ := v.(map[string]any)
	extra, _ := stateMap.(map[string]any)
	if m == nil && extra == nil {
		return trialConfigRef{}
	}
	c := defaultTrialSpawnerConfig()
	decodeTrialConfig(&c, m)
	decodeTrialConfig(&c, extra)
	return trialConfigRef{inline: &c}
}

// trialSpawnerConfigs returns the trial spawner configurations of Java by key.
var trialSpawnerConfigs = sync.OnceValue(func() map[string]trialSpawnerConfig {
	names, err := gamedata.ResourceNames("trial_spawner")
	if err != nil {
		slog.Warn("trial_spawner: failed to list configurations", "err", err)
		return nil
	}
	configs := make(map[string]trialSpawnerConfig, len(names))
	for _, name := range names {
		data, err := gamedata.LoadJSON("trial_spawner", name)
		if err != nil {
			slog.Warn("trial_spawner: failed to load configuration", "name", name, "err", err)
			continue
		}
		converted, ok := trialJSONToNBT("", data).(map[string]any)
		if !ok {
			slog.Warn("trial_spawner: invalid configuration root", "name", name)
			continue
		}
		c := defaultTrialSpawnerConfig()
		decodeTrialConfig(&c, converted)
		configs["minecraft:"+name] = c
	}
	return configs
})

// trialJSONToNBT converts a decoded JSON configuration to the NBT Java loads
// it as: whole numbers are ints, or bytes for the booleans of entities.
func trialJSONToNBT(key string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, value := range v {
			out[k] = trialJSONToNBT(k, value)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = trialJSONToNBT("", value)
		}
		return out
	case float64:
		switch {
		case key == "IsBaby":
			return byte(v)
		case v == math.Trunc(v) && math.Abs(v) <= math.MaxInt32:
			return int32(v)
		}
		return float32(v)
	}
	return v
}

// pickTrialSpawnPotential picks a weighted spawn potential as Java's
// WeightedList.getRandom does.
func pickTrialSpawnPotential(potentials []trialSpawnPotential, r *vanilla.Random) (trialSpawnPotential, bool) {
	var total int64
	for _, p := range potentials {
		if p.weight <= 0 {
			continue
		}
		if p.weight > 0 && total > math.MaxInt64-int64(p.weight) {
			return trialSpawnPotential{}, false
		}
		total += int64(p.weight)
	}
	if total <= 0 {
		return trialSpawnPotential{}, false
	}
	selection := trialWeightedIndex(total, r)
	for _, p := range potentials {
		if p.weight <= 0 {
			continue
		}
		if selection -= int64(p.weight); selection < 0 {
			return p, true
		}
	}
	return trialSpawnPotential{}, false
}

// pickTrialLootTable picks a weighted loot table as Java's
// WeightedList.getRandom does.
func pickTrialLootTable(choices []trialLootChoice, r *vanilla.Random) (string, bool) {
	var total int64
	for _, c := range choices {
		if c.weight <= 0 {
			continue
		}
		if total > math.MaxInt64-int64(c.weight) {
			return "", false
		}
		total += int64(c.weight)
	}
	if total <= 0 {
		return "", false
	}
	selection := trialWeightedIndex(total, r)
	for _, c := range choices {
		if c.weight <= 0 {
			continue
		}
		if selection -= int64(c.weight); selection < 0 {
			return c.table, true
		}
	}
	return "", false
}

func trialWeightedIndex(total int64, r *vanilla.Random) int64 {
	if total <= math.MaxInt32 {
		return int64(r.NextInt(int32(total)))
	}
	v := uint64(r.NextLong()) % uint64(total)
	return int64(v)
}

// trialNumber reads a finite number of any NBT or JSON type.
func trialNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case uint8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// trialInteger reads a whole number of any NBT or JSON type.
func trialInteger(v any) (int64, bool) {
	// Preserve all 64 bits of absolute tick counts.
	if n, ok := v.(int64); ok {
		return n, true
	}
	n, ok := trialNumber(v)
	return int64(n), ok
}
