package block

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
)

func TestBeehiveBinaryNBT(t *testing.T) {
	for _, count := range []int{0, 1, 3} {
		h := Beehive{Facing: cube.East, HoneyLevel: 5}
		for i := range count {
			h.FlowerPos = map[string]any{"X": int32(-12), "Y": int32(70), "Z": int32(34)}
			h.Occupants = append(h.Occupants, map[string]any{
				"ActorIdentifier": "minecraft:bee", "TicksLeftToStay": int32(600 - i),
				"TicksInHive": int32(i), "MinOccupationTicks": int32(600),
				"adamant:state": map[string]any{"ticks_in_hive": int32(i), "min_ticks_in_hive": int32(600)},
				"SaveData": map[string]any{
					"UniqueID": int64(100 + i), "adamant:state": map[string]any{"HasNectar": byte(i % 2)},
					"Attributes": []any{map[string]any{"Name": "minecraft:health", "Current": float32(10)}},
					"CustomData": [3]int32{1, -2, 3},
				},
			})
		}
		// The block permutation holds honey and direction independently of the actor.
		hive := roundTripBlockActor(t, h).(Beehive)
		nest := roundTripBlockActor(t, BeeNest{h}).(BeeNest)
		for _, got := range []Beehive{hive, nest.Beehive} {
			if !reflect.DeepEqual(got, h) {
				t.Errorf("%d occupants: reloaded hive = %#v, want %#v", count, got, h)
			}
			if m := got.EncodeNBT(); m["HoneyLevel"] != nil || m["ShouldSpawnBees"] != byte(0) || m["id"] != "Beehive" {
				t.Errorf("unexpected block actor: %v", m)
			}
		}
	}
}

func TestBeehiveDecodeLegacyAndBounds(t *testing.T) {
	legacy := map[string]any{"ticks_in_hive": int32(12), "min_ticks_in_hive": int32(600)}
	bee := map[string]any{"ActorIdentifier": "minecraft:bee", "adamant:java": legacy, "SaveData": map[string]any{}}
	wire := binaryBlockNBT(t, map[string]any{
		"HoneyLevel": int64(1 << 40), "Occupants": []any{map[string]any{"ActorIdentifier": "minecraft:pig"}, bee, bee, bee, bee},
	})
	before := binaryBlockNBT(t, wire)
	h := (Beehive{FlowerPos: map[string]any{"X": int32(2)}}).DecodeNBT(wire).(Beehive)
	if !reflect.DeepEqual(wire, before) {
		t.Error("migrating the legacy timer modified the input")
	}
	if h.HoneyLevel != 5 || h.FlowerPos != nil || len(h.Occupants) != 3 || !h.IsFull() {
		t.Errorf("decoded honey=%d flower=%v occupants=%d", h.HoneyLevel, h.FlowerPos, len(h.Occupants))
	}
	for _, raw := range h.Occupants {
		o := raw.(map[string]any)
		if o["ActorIdentifier"] != "minecraft:bee" || !reflect.DeepEqual(o["adamant:state"], legacy) || o["adamant:java"] != nil {
			t.Errorf("unexpected migrated occupant %v", o)
		}
	}
	if _, ok := h.AddBeeOccupant(map[string]any{}); ok {
		t.Error("added a bee to a full hive")
	}
	if got := h.DecodeNBT(binaryBlockNBT(t, map[string]any{"HoneyLevel": int16(-1)})).(Beehive); got.HoneyLevel != 0 || got.HasBees() {
		t.Errorf("empty hive with negative legacy honey decoded as %#v", got)
	}
}

func TestBeehiveOccupantIsolation(t *testing.T) {
	flower := map[string]any{"X": int32(2)}
	data := map[string]any{
		"adamant:state": map[string]any{"HasNectar": byte(1), "flower_pos": flower},
		"Attributes":    []map[string]any{{"Current": float32(10)}},
		"Nested":        []any{map[string]any{"List": []int32{3}, "Array": nbt.ByteArray{4}}},
	}
	b, ok := (Beehive{}).AddBeeOccupant(data)
	if !ok {
		t.Fatal("empty hive rejected a bee")
	}
	h := b.(Beehive)
	if h.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(2400) {
		t.Error("unexpected nectar residence")
	}
	mutate := func(data map[string]any) {
		data["Attributes"].([]map[string]any)[0]["Current"] = float32(1)
		nested := data["Nested"].([]any)[0].(map[string]any)
		nested["List"].([]int32)[0] = 0
		nested["Array"].(nbt.ByteArray)[0] = 0
		hiveBeeState(data)["flower_pos"].(map[string]any)["X"] = int32(0)
	}
	save := func(list []any) map[string]any { return list[0].(map[string]any)["SaveData"].(map[string]any) }
	check := func(stage string) {
		t.Helper()
		bee := save(h.Occupants)
		nested := bee["Nested"].([]any)[0].(map[string]any)
		if bee["Attributes"].([]map[string]any)[0]["Current"] != float32(10) || nested["List"].([]int32)[0] != 3 ||
			nested["Array"].(nbt.ByteArray)[0] != 4 || hiveBeeState(bee)["flower_pos"].(map[string]any)["X"] != int32(2) || h.FlowerPos["X"] != int32(2) {
			t.Errorf("%s shares mutable data with the hive", stage)
		}
	}
	mutate(data)
	check("added bee")
	second, ok := h.AddBeeOccupant(map[string]any{})
	if !ok || second.(Beehive).Occupants[1].(map[string]any)["TicksLeftToStay"] != int32(600) {
		t.Fatal("unexpected residence for a bee without nectar")
	}
	mutate(save(second.(Beehive).Occupants))
	check("second bee entry")
	mutate(save(h.withContents().Occupants))
	check("item drop")
	encoded := h.EncodeNBT()
	mutate(save(encoded["Occupants"].([]any)))
	encoded["FlowerPos"].(map[string]any)["X"] = int32(0)
	check("encoded actor")
	wire := h.EncodeNBT()
	decoded := (Beehive{}).DecodeNBT(wire).(Beehive)
	mutate(save(decoded.Occupants))
	decoded.FlowerPos["X"] = int32(0)
	if wire["FlowerPos"].(map[string]any)["X"] != int32(2) || save(wire["Occupants"].([]any))["Attributes"].([]map[string]any)[0]["Current"] != float32(10) {
		t.Error("decoded hive shared data with its input")
	}
}
