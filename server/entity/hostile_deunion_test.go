package entity

import (
	"maps"
	"reflect"
	"testing"
	"unsafe"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

func TestHostileDeunion(t *testing.T) {
	t.Run("Size", testHostileStateSize)
	t.Run("NBT", testHostileNBT)
	t.Run("ConversionTimers", testHostileConversionTimers)
	t.Run("BabyZombieToDrowned", testBabyZombieToDrowned)
}

func testHostileStateSize(t *testing.T) {
	// Inline size of hostileState before the split, measured on linux/amd64.
	const legacySize = 3936
	for name, size := range map[string]uintptr{
		"zombieState":   unsafe.Sizeof(zombieState{}),
		"skeletonState": unsafe.Sizeof(skeletonState{}),
		"illagerState":  unsafe.Sizeof(illagerState{}),
	} {
		if size >= legacySize {
			t.Errorf("%s occupies %d bytes, want less than %d", name, size, legacySize)
		}
	}
	for _, kind := range []hostileType{zombieType, huskType, zombieVillagerType} {
		var data world.EntityData
		kind.Apply(&data)
		got := data.Data.(*zombieState).zombieVillagerData != nil
		if want := kind == zombieVillagerType; got != want {
			t.Errorf("%s allocated zombieVillagerData = %t, want %t", kind.id, got, want)
		}
	}
}

func testHostileNBT(t *testing.T) {
	villager := map[string]any{
		"VillagerData": map[string]any{"profession": "minecraft:farmer", "type": "minecraft:taiga", "level": int32(3)},
		"Xp":           int32(87), "Age": int32(42), "LastGossipDecay": int64(12345),
		"Gossips":         []any{map[string]any{"Target": []int32{1, -2, 3, -4}, "Type": "minor_positive", "Value": int32(12)}},
		"OffersGenerated": byte(1),
		"Offers": map[string]any{"Recipes": []any{map[string]any{
			"buy": item.WriteNBT(item.NewStack(item.Emerald{}, 2)), "sell": item.WriteNBT(item.NewStack(item.Bread{}, 3)),
			"uses": int32(4), "maxUses": int32(12), "xp": int32(5), "rewardExp": byte(1),
			"demand": int32(2), "specialPrice": int32(-1), "priceMultiplier": float32(.05), "tier": int32(1),
		}}},
	}
	for _, tc := range []struct {
		species       string
		native, extra map[string]any
	}{
		{"zombie", map[string]any{"IsBaby": byte(1), "CanBreakDoors": byte(1)},
			map[string]any{"InWaterTime": int32(600), "DrownedConversionTime": int32(137)}},
		{"husk", map[string]any{"CanBreakDoors": byte(1)}, map[string]any{"DrownedConversionTime": int32(-1)}},
		{"zombie_villager", map[string]any{"ConversionTime": int32(1729)},
			map[string]any{"ConversionPlayer": "00000000-0000-4000-8000-000000000001"}},
		{"skeleton", nil, map[string]any{"FreezingTime": int32(140), "StrayConversionTime": int32(73)}},
		{"stray", nil, nil},
		{"parched", nil, nil},
		{"wither_skeleton", nil, nil},
		{"bogged", nil, nil},
		// Opposite leader flags catch a swapped key. Both bools become bytes on disk.
		{"pillager", nil, map[string]any{
			"RaidID": int64(1<<34 + 5), "RaidWave": int32(3), "RaidLeader": true,
			"RaidBannerDrop": true, "PatrolLeader": false,
		}},
		{"vindicator", nil, map[string]any{
			"Johnny": true, "RaidLeader": false, "PatrolLeader": true, "Patrolling": true,
			"patrol_target": []int32{-17, 64, 10},
		}},
		{"evoker", nil, map[string]any{"SpellTicks": int32(29)}},
		{"ravager", nil, map[string]any{"AttackTick": int32(4), "StunTick": int32(19), "RoarTick": int32(7)}},
		{"vex", nil, map[string]any{"life_ticks": int32(311), "bound_pos": []int32{-9, 72, 15}}},
	} {
		t.Run(tc.species, func(t *testing.T) {
			id := "minecraft:" + tc.species
			kind, ok := DefaultRegistry.Lookup(id)
			if !ok {
				t.Fatalf("%s is missing from the entity registry", id)
			}
			source := map[string]any{
				"Health": float32(7), "CanPickUpLoot": byte(1),
				"attributes":    []any{map[string]any{"id": "minecraft:max_health", "base": float64(37)}},
				"equipment":     map[string]any{"mainhand": map[string]any{"id": "minecraft:iron_sword", "count": int32(1)}},
				"drop_chances":  map[string]any{"mainhand": float32(2)},
				"adamant:state": tc.extra,
			}
			maps.Copy(source, tc.native)
			if tc.species == "zombie_villager" {
				// Java templates put these at the root, even with an extended conversion player.
				maps.Copy(source, villager)
			}
			restored := roundTripHostile(t, kind, source)
			b := restored.Data.(hostileBehaviour).base()
			if b.kind != id || b.health.Health() != 7 || b.health.MaxHealth() != 37 {
				t.Errorf("restored %s with health %v/%v, want %s with 7/37", b.kind, b.health.Health(), b.health.MaxHealth(), id)
			}
			if !b.canPickupLoot || b.main.Item() != (item.Sword{Tier: item.ToolTierIron}) || b.dropChance(slotMainhand) != 2 {
				t.Errorf("restored loot pickup %t, weapon %v, drop chance %v", b.canPickupLoot, b.main, b.dropChance(slotMainhand))
			}
			saved := kind.EncodeNBT(restored)
			extra, ok := saved["adamant:state"].(map[string]any)
			if !ok {
				t.Fatal("missing adamant:state after reload")
			}
			checkHostileTags(t, saved, tc.native)
			checkHostileTags(t, extra, tc.extra)
			if tc.species == "zombie_villager" {
				checkHostileTags(t, extra, villager)
			}
		})
	}
}

func checkHostileTags(t *testing.T, got, want map[string]any) {
	t.Helper()
	for key, value := range want {
		if !reflect.DeepEqual(got[key], value) {
			t.Errorf("%s = %#v, want %#v", key, got[key], value)
		}
	}
}

func roundTripHostile(t *testing.T, kind world.EntityType, source map[string]any) *world.EntityData {
	t.Helper()
	// Leave NativeNBT empty so retained tags cannot mask a missing field in the behaviour.
	var initial, restored world.EntityData
	kind.DecodeNBT(source, &initial)
	raw, err := nbt.MarshalEncoding(kind.EncodeNBT(&initial), nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := nbt.UnmarshalEncoding(raw, &saved, nbt.LittleEndian); err != nil {
		t.Fatal(err)
	}
	// Check the first save too. The next decode must read the leader flags
	// as TAG_Byte, even though the original template supplied Go bools.
	want := readNativeMobExtraState(source)
	for key, value := range want {
		if flag, ok := value.(bool); ok {
			want[key] = boolByte(flag)
		}
	}
	checkHostileTags(t, readNativeMobExtraState(saved), want)
	kind.DecodeNBT(saved, &restored)
	return &restored
}

func testHostileConversionTimers(t *testing.T) {
	for _, tc := range []struct {
		kind hostileType
		key  string
	}{
		{zombieType, "DrownedConversionTime"},
		{skeletonType, "StrayConversionTime"},
	} {
		// Zero completes next tick, whereas -1 means no conversion is running.
		for _, ticks := range []int32{-1, 0} {
			source := map[string]any{"adamant:state": map[string]any{tc.key: ticks}}
			data := roundTripHostile(t, tc.kind, source)
			mob := tc.kind.Open(nil, nil, data).(interface{ Shaking() bool })
			if mob.Shaking() != (ticks == 0) {
				t.Errorf("%s = %d after reload, got shaking = %t", tc.key, ticks, mob.Shaking())
			}
		}
	}
}

func testBabyZombieToDrowned(t *testing.T) {
	w := spearTestWorld(t)
	w.SetSpawnMobs(false)
	pos := cube.Pos{8, 64, 8}
	const name = "Minnow"
	sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).Damage(9).WithCustomName("Coral")
	helmet := item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1)
	h := newHostileWithNBT(world.EntitySpawnOpts{Position: pos.Vec3Middle(), NameTag: name}, "minecraft:zombie", map[string]any{
		"IsBaby": byte(1), "CanPickUpLoot": byte(1),
		"equipment":    map[string]any{"head": map[string]any{"id": "minecraft:iron_helmet", "count": int32(1)}},
		"drop_chances": map[string]any{"head": float32(2)},
	})
	<-w.Exec(func(tx *world.Tx) {
		// Seal a water column above the stone floor so the baby stays submerged.
		p := pos
		for range 3 {
			for _, face := range cube.HorizontalFaces() {
				tx.SetBlock(p.Side(face), block.Stone{}, nil)
			}
			tx.SetBlock(p, block.Water{Still: true, Depth: 8}, nil)
			p = p.Side(cube.FaceUp)
		}
		tx.SetBlock(p, block.Stone{}, nil)
		tx.AddEntity(h).(*zombie).SetHeldItems(sword, item.Stack{})
	})

	// The first 600 submerged ticks start a 300-tick conversion.
	stepTicks(t, w, 650)
	<-w.Exec(func(tx *world.Tx) {
		if e, ok := h.Entity(tx); !ok || !e.(*zombie).Baby() || !e.(*zombie).Shaking() {
			t.Error("expected a shaking baby zombie after 650 ticks underwater")
		}
	})
	stepTicks(t, w, 300)
	<-w.Exec(func(tx *world.Tx) {
		if _, ok := h.Entity(tx); ok {
			t.Error("original zombie still present after conversion")
		}
		count := 0
		for e := range tx.Entities() {
			d, ok := e.(*Drowned)
			if !ok {
				continue
			}
			count++
			if !d.Baby() || d.NameTag() != name {
				t.Errorf("drowned baby = %t, name = %q, want true and %q", d.Baby(), d.NameTag(), name)
			}
			main, _ := d.HeldItems()
			head, _, _, _ := d.EquipmentArmour()
			if !main.Equal(sword) || !head.Equal(helmet) {
				t.Errorf("drowned inherited main hand %v and helmet %v, want %v and %v", main, head, sword, helmet)
			}
			if !d.b().canPickUpLoot() || d.b().dropChance(slotHead) != 2 {
				t.Error("drowned lost loot pickup or the guaranteed helmet drop")
			}
		}
		if count != 1 {
			t.Errorf("found %d drowned after conversion, want 1", count)
		}
	})
}

// BenchmarkHostileSpawn measures the constructor, including the handle and behaviour.
// A fixed ID keeps UUID generation out of the measurement.
func BenchmarkHostileSpawn(b *testing.B) {
	opts := world.EntitySpawnOpts{ID: uuid.UUID{15: 1}}
	for _, mob := range []struct {
		name string
		new  func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"Zombie", NewZombie},
		{"ZombieVillager", NewZombieVillager},
		{"Skeleton", NewSkeleton},
		{"Bogged", NewBogged},
		{"Pillager", NewPillager},
		{"Evoker", NewEvoker},
		{"Ravager", NewRavager},
	} {
		b.Run(mob.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				mob.new(opts)
			}
		})
	}
}
