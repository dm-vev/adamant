package entity

import (
	"math"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestWanderingTraderBinaryNBT(t *testing.T) {
	want := wanderingTraderConfig{
		DespawnDelay: 48123, HasWanderTarget: true, WanderTarget: cube.Pos{-12, 70, -90},
		Home: mobHome{pos: cube.Pos{9, 61, -4}, radius: 16}, OffersGenerated: true,
		Offers: []MerchantOffer{
			{Input: item.NewStack(item.Emerald{}, 4), Output: item.NewStack(item.Bread{}, 3).WithLore("One", "Two"),
				Uses: 1, MaxUses: 7, XP: 3, RewardXP: true, SpecialPrice: -3, Demand: 8, PriceMultiplier: .125, Tier: 2},
			{Input: item.NewStack(item.Wheat{}, 12), SecondaryInput: item.NewStack(item.Bread{}, 1),
				Output: item.NewStack(item.Emerald{}, 2), Uses: 5, MaxUses: 5},
		},
	}
	b := want.New()
	b.health.SetMaxHealth(32)
	b.health.AddHealth(4)
	tags := entityWanderingTraderType.EncodeNBT(&world.EntityData{Data: b})
	var saved world.EntityData
	entityWanderingTraderType.DecodeNBT(villagerArchNBT(t, tags), &saved)
	got := saved.Data.(*wanderingTraderBehaviour)
	if got.health.Health() != 24 || got.health.MaxHealth() != 32 {
		t.Errorf("health %v/%v, want 24/32", got.health.Health(), got.health.MaxHealth())
	}
	if got.despawnDelay != want.DespawnDelay || !got.hasWanderTarget || got.wanderTarget != want.WanderTarget || got.ai.home != want.Home {
		t.Error("despawn delay, target or home changed on load")
	}
	if !got.offersGenerated || len(got.offers) != len(want.Offers) {
		t.Fatalf("restored %d offers, generated %t", len(got.offers), got.offersGenerated)
	}
	for i := range want.Offers {
		checkMerchantOfferNBT(t, got.offers[i], want.Offers[i])
	}

	// Both the origin and a zero radius are valid. A fresh trader has neither.
	got.ai.home, got.wanderTarget = mobHome{}, cube.Pos{}
	origin := villagerArchNBT(t, entityWanderingTraderType.EncodeNBT(&saved))
	w := world.Config{Synchronous: true, Entities: DefaultRegistry, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		cfg := canonicalNBTConfig{typeOf: entityWanderingTraderType, data: origin}
		trader := tx.AddEntity(world.EntitySpawnOpts{}.New(entityWanderingTraderType, cfg)).(*wanderingTrader)
		if pos, ok := trader.WanderTarget(); !ok || pos != (cube.Pos{}) {
			t.Error("lost wander target at the origin")
		}
		trader.Tick(tx, 1)
		if pos, radius, ok := trader.Home(); !ok || pos != (cube.Pos{}) || radius != 0 {
			t.Errorf("home after AI startup %v, radius %d, present %t", pos, radius, ok)
		}
	})
}

func TestVillagerPartialExtraStateNBT(t *testing.T) {
	tags := villagerArchNBT(t, map[string]any{
		"Xp": int32(1), "FoodLevel": byte(9), "VillagerHome": []int32{0, 0, 0},
		"VillagerData":  map[string]any{"type": "minecraft:snow", "profession": "minecraft:librarian", "level": int32(2)},
		"adamant:state": map[string]any{"Xp": int32(77), "VillagerData": map[string]any{"level": int32(3)}, "custom": "kept"},
	})
	data := world.EntityData{NativeNBT: tags}
	entityVillagerType.DecodeNBT(tags, &data)
	b := data.Data.(*villagerBehaviour)
	if b.xp != 77 || b.level != 3 || b.profession != "minecraft:librarian" || b.villagerType != "minecraft:snow" || !b.finalized || b.foodLevel != 9 || !b.pending.hasHome {
		t.Error("partial villager state lost root fields or ignored overrides")
	}
	b.pending.hasHome = false
	resaved := villagerArchNBT(t, entityVillagerType.EncodeNBT(&data))
	entityVillagerType.DecodeNBT(resaved, &data)
	if data.Data.(*villagerBehaviour).pending.hasHome || readNativeMobExtraState(resaved)["custom"] != "kept" {
		t.Error("resave restored a released home or dropped an unknown tag")
	}
}

func TestWanderingTraderPartialExtraStateNBT(t *testing.T) {
	tags := villagerArchNBT(t, map[string]any{
		"Health": float32(11), "DespawnDelay": int32(5), "wander_target": []int32{2, 64, 3},
		"home_pos": []int32{-1, 65, -9}, "home_radius": int32(8),
		"Offers": writeMerchantOffers(nil), "adamant:java": map[string]any{"DespawnDelay": int32(45), "custom": "kept"},
	})
	data := world.EntityData{NativeNBT: tags}
	entityWanderingTraderType.DecodeNBT(tags, &data)
	b := data.Data.(*wanderingTraderBehaviour)
	if b.health.Health() != 11 || b.despawnDelay != 45 || !b.hasWanderTarget || b.wanderTarget != (cube.Pos{2, 64, 3}) ||
		b.ai.home != (mobHome{pos: cube.Pos{-1, 65, -9}, radius: 8}) || !b.offersGenerated || len(b.offers) != 0 {
		t.Error("partial trader state lost root fields or ignored overrides")
	}
	b.hasWanderTarget, b.ai.home, b.offersGenerated = false, noHome, false
	resaved := villagerArchNBT(t, entityWanderingTraderType.EncodeNBT(&data))
	entityWanderingTraderType.DecodeNBT(resaved, &data)
	if got := data.Data.(*wanderingTraderBehaviour); got.hasWanderTarget || got.ai.home.set() || got.offersGenerated || readNativeMobExtraState(resaved)["custom"] != "kept" {
		t.Error("resave restored cleared trader state or dropped an unknown tag")
	}
}

func TestMerchantHealthNBT(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	health := func(current, base float32) []any {
		return []any{map[string]any{"Name": "minecraft:health", "Current": current, "Base": base}}
	}
	for _, typ := range []world.EntityType{entityVillagerType, entityWanderingTraderType} {
		for _, tc := range []struct {
			name             string
			tags             map[string]any
			current, maximum float64
		}{
			{"staleRoot", map[string]any{"Health": float32(3), "Attributes": health(27, 36)}, 27, 36},
			{"partialState", map[string]any{"Health": float32(3), "Attributes": health(27, 36), "adamant:state": map[string]any{"Age": int32(10)}}, 27, 36},
			{"staleState", map[string]any{"Health": float32(3), "Attributes": health(27, 36), "adamant:state": map[string]any{"Health": float32(7)}}, 27, 36},
			{"badScalar", map[string]any{"Health": nan, "Attributes": health(17, 36)}, 17, 36},
			{"badCurrent", map[string]any{"Health": float32(11), "Attributes": health(inf, 36)}, 11, 36},
			{"badBase", map[string]any{"Health": float32(3), "Attributes": health(13, nan)}, 13, 20},
			{"badState", map[string]any{"Health": float32(8), "adamant:state": map[string]any{"Health": -inf}}, 8, 20},
			{"legacy", map[string]any{"Health": float32(3), "adamant:state": map[string]any{"Health": float32(21), "MaxHealth": float32(30)}}, 21, 30},
			{"noFiniteHealth", map[string]any{"Health": inf, "MaxHealth": -inf, "Attributes": health(nan, inf)}, 20, 20},
			{"missingCurrent", map[string]any{"Health": float32(9), "Attributes": []any{map[string]any{"Name": "minecraft:health", "Base": float32(32)}}}, 9, 32},
		} {
			t.Run(typ.EncodeEntity()+"/"+tc.name, func(t *testing.T) {
				tags := villagerArchNBT(t, tc.tags)
				data := world.EntityData{NativeNBT: tags}
				typ.DecodeNBT(tags, &data)
				var h *HealthManager
				switch b := data.Data.(type) {
				case *villagerBehaviour:
					h = b.health
				case *wanderingTraderBehaviour:
					h = b.health
				}
				if h.Health() != tc.current || h.MaxHealth() != tc.maximum {
					t.Errorf("loaded %v/%v, want %v/%v", h.Health(), h.MaxHealth(), tc.current, tc.maximum)
				}
				// Change both values after load. The retained attribute and
				// either scalar must be overwritten by the live values.
				h.SetMaxHealth(41)
				h.AddHealth(29 - h.Health())
				saved := villagerArchNBT(t, typ.EncodeNBT(&data))
				a, ok := nativeMobAttribute(saved, "minecraft:health")
				if !ok || a.Current != 29 || a.Base != 41 || a.Max != 41 || a.DefaultMax != 41 ||
					saved["Health"] != float32(29) || readNativeMobExtraState(saved)["Health"] != float32(29) {
					t.Errorf("stale health on save, attribute %+v", a)
				}
			})
		}
	}
}

func TestMerchantStateOwnership(t *testing.T) {
	for _, key := range []string{"root", "adamant:state", "adamant:java"} {
		t.Run(key, func(t *testing.T) {
			input := map[string]any{
				"Health": float32(9), "VillagerHome": []int32{2, 64, 5},
				"VillagerData": map[string]any{"type": "minecraft:snow", "level": int32(2)},
				"Inventory":    []any{map[string]any{"Slot": byte(4)}},
			}
			if key != "root" {
				input[key] = map[string]any{"VillagerData": map[string]any{"level": int32(3)}, "custom": []int32{1, 2}}
			}
			tags := villagerArchNBT(t, input)
			want := cloneNativeMobNBT(tags)
			for _, typ := range []world.EntityType{entityVillagerType, entityWanderingTraderType} {
				data := world.EntityData{NativeNBT: tags}
				typ.DecodeNBT(tags, &data)
				typ.EncodeNBT(&data)
				if !reflect.DeepEqual(tags, want) || !reflect.DeepEqual(data.NativeNBT, want) {
					t.Fatalf("%s changed caller or retained tags", typ.EncodeEntity())
				}
			}
			state := merchantState(tags)
			state["Health"] = float32(5)
			state["VillagerData"].(map[string]any)["level"] = int32(4)
			state["VillagerHome"].([]int32)[0] = 99
			state["Inventory"].([]any)[0].(map[string]any)["Slot"] = byte(0)
			if key != "root" {
				state["custom"].([]int32)[0] = 3
			}
			if !reflect.DeepEqual(tags, want) {
				t.Fatal("merged state aliases caller-owned tags")
			}
		})
	}
}
