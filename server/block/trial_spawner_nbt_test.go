package block

import (
	"math"
	"reflect"
	"testing"

	"github.com/go-gl/mathgl/mgl64"
)

func TestTrialSpawnerNBTBinary(t *testing.T) {
	s := NewTrialSpawner().WithEntity("minecraft:spider").(TrialSpawner)
	s.State, s.Ominous = TrialSpawnerActive, true
	d := s.data
	d.targetCooldownLength, d.requiredPlayerRange = 123, 19
	d.cooldownEndsAt, d.nextMobSpawnsAt = 1<<35+55, 1<<34+33
	d.players, d.mobs, d.totalMobsSpawned = []int64{-1<<54 - 1, 7}, []int64{1<<54 + 3}, 4
	d.ejecting = "minecraft:spawners/ominous/trial_chamber/key"
	d.next = map[string]any{
		"entity":    map[string]any{"id": "minecraft:zombie", "IsBaby": byte(1), "Pos": []any{float64(1.5), float64(70), float64(-2.5)}},
		"equipment": map[string]any{"loot_table": "minecraft:equipment/trial_chamber_melee"},
	}
	d.nextWeight = 5
	c := d.ominous.inline
	c.ticksBetweenSpawn, c.totalMobsAddedPerPlayer = 0, 0
	c.spawnPotentials = []trialSpawnPotential{{data: d.next, weight: 5}, {data: d.normal.inline.spawnPotentials[0].data, weight: 2}}
	c.lootTablesToEject = []trialLootChoice{{table: d.ejecting, weight: 3}, {table: "minecraft:spawners/trial_chamber/consumables", weight: 1}}

	got := roundTripBlockActor(t, s).(TrialSpawner)
	if got.State != s.State || !got.Ominous || !reflect.DeepEqual(got.config(), *c) || !reflect.DeepEqual(got.data, d) {
		t.Fatalf("reloaded trial = %+v, data = %+v", got, got.data)
	}
	if display := got.UpdateNBT()["spawn_data"].(map[string]any); display["TypeId"] != "minecraft:zombie" || display["Weight"] != int32(5) {
		t.Fatalf("displayed spawn = %v", display)
	}
}

func TestTrialSpawnerNBTBinaryCooldown(t *testing.T) {
	for _, tc := range []struct {
		name            string
		normal, ominous string
		cooldown        int
	}{
		{"both inline", "", "", 0},
		{"normal inline", "", "minecraft:trial_chamber/melee/spider/ominous", 543},
		{"normal inline zero", "", "minecraft:trial_chamber/melee/spider/ominous", 0},
		{"ominous inline", "minecraft:trial_chamber/melee/spider/normal", "", 543},
		{"ominous inline zero", "minecraft:trial_chamber/melee/spider/normal", "", 0},
		{"both named", "minecraft:trial_chamber/melee/spider/normal", "minecraft:trial_chamber/melee/spider/ominous", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTrialSpawner()
			s.State, s.Ominous = TrialSpawnerCooldown, true
			s.data.normal.key, s.data.ominous.key = tc.normal, tc.ominous
			s.data.targetCooldownLength = tc.cooldown
			got := roundTripBlockActor(t, s).(TrialSpawner)
			if got.State != s.State || !got.Ominous || got.data.targetCooldownLength != tc.cooldown {
				t.Fatalf("state=%v ominous=%v cooldown=%d, want %d", got.State, got.Ominous, got.data.targetCooldownLength, tc.cooldown)
			}
		})
	}
}

func TestTrialSpawnerNBTBinaryTicks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		end, next int64
	}{
		{"positive", 1<<54 + 3, 1<<53 + 1},
		{"negative", -1<<54 - 3, -1<<53 - 1},
		{"limits", math.MaxInt64, math.MinInt64},
		{"reversed", math.MinInt64, math.MaxInt64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTrialSpawner()
			s.data.cooldownEndsAt, s.data.nextMobSpawnsAt = tc.end, tc.next
			got := roundTripBlockActor(t, s).(TrialSpawner).data
			if got.cooldownEndsAt != tc.end || got.nextMobSpawnsAt != tc.next {
				t.Fatalf("tick values changed to %d, %d", got.cooldownEndsAt, got.nextMobSpawnsAt)
			}
		})
	}
}

func TestTrialSpawnerNBTBinaryDefaults(t *testing.T) {
	data := map[string]any{"cooldown_ends_at": int64(567), "normal_config": map[string]any{}}
	missing := TrialSpawner{}.DecodeNBT(binaryBlockNBT(t, data)).(TrialSpawner).data
	if missing.cooldownEndsAt != 567 || missing.targetCooldownLength != trialDefaultCooldown || missing.normal.config().ticksBetweenSpawn != 40 {
		t.Fatalf("missing tags = %+v", missing)
	}
	data["cooldown_end_at"] = int64(0)
	data["normal_config"] = map[string]any{"target_cooldown_length": int32(0), "ticks_between_spawn": int32(0), "loot_tables_to_eject": []any{}}
	zero := TrialSpawner{}.DecodeNBT(binaryBlockNBT(t, data)).(TrialSpawner).data
	if zero.cooldownEndsAt != 0 || zero.targetCooldownLength != 0 || zero.normal.config().ticksBetweenSpawn != 0 || len(zero.normal.config().lootTablesToEject) != 0 {
		t.Fatalf("explicit zeros = %+v", zero)
	}
}

func TestTrialSpawnerNBTBinarySpawnPosition(t *testing.T) {
	for name, pos := range map[string]any{"ints": []int32{3, 70, -8}, "longs": []int64{3, 70, -8}} {
		t.Run(name, func(t *testing.T) {
			wire := binaryBlockNBT(t, map[string]any{"spawn_data": map[string]any{"entity": map[string]any{"id": "minecraft:zombie", "Pos": pos}}})
			s := TrialSpawner{}.DecodeNBT(wire).(TrialSpawner)
			entity := s.data.next["entity"].(map[string]any)
			if got, ok := trialVec3(entity["Pos"]); !ok || got != (mgl64.Vec3{3, 70, -8}) {
				t.Fatalf("spawn position %T decoded as %v, %v", entity["Pos"], got, ok)
			}
		})
	}
}

func TestTrialSpawnerNBTBinaryCallerMaps(t *testing.T) {
	s := NewTrialSpawner().WithEntity("minecraft:spider").(TrialSpawner)
	s.data.next = map[string]any{"entity": map[string]any{"id": "minecraft:zombie", "Pos": []int32{3, 70, -8}}}
	s.data.nextWeight = 2
	before := binaryBlockNBT(t, s.EncodeNBT())
	edit := func(m map[string]any) {
		state := m["adamant:state"].(map[string]any)
		state["spawn_data"].(map[string]any)["entity"].(map[string]any)["Pos"].([]int32)[0]++
		for _, key := range []string{"normal_config", "ominous_config"} {
			entry := state[key].(map[string]any)["spawn_potentials"].([]any)[0].(map[string]any)
			entry["data"].(map[string]any)["entity"].(map[string]any)["id"] = "minecraft:slime"
		}
	}
	t.Run("encode", func(t *testing.T) {
		edit(s.EncodeNBT())
		if !reflect.DeepEqual(binaryBlockNBT(t, s.EncodeNBT()), before) {
			t.Fatal("editing encoded spawn data changed the retained actor")
		}
	})
	t.Run("decode", func(t *testing.T) {
		wire := binaryBlockNBT(t, before)
		got := TrialSpawner{}.DecodeNBT(wire).(TrialSpawner)
		if !reflect.DeepEqual(wire, before) {
			t.Fatal("decoding changed the caller's map")
		}
		edit(wire)
		if !reflect.DeepEqual(binaryBlockNBT(t, got.EncodeNBT()), before) {
			t.Fatal("editing the input changed the loaded actor")
		}
	})
}
