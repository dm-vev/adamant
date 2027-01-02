package entity

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb"
)

// binaryNBT marshals and unmarshals the compound. Keep independent copies to
// catch writes through either input, including nested item and state tags.
func loadVehicleDragon(t *testing.T, typ world.EntityType, tags map[string]any) *world.EntityData {
	t.Helper()
	wire := binaryNBT(t, tags)
	want := world.CloneNativeEntityNBT(wire)
	d := &world.EntityData{NativeNBT: world.CloneNativeEntityNBT(wire)}
	world.DecodeEntityNBT(typ, wire, d)
	if !reflect.DeepEqual(wire, want) || !reflect.DeepEqual(d.NativeNBT, want) {
		t.Errorf("%s decode mutated input or NativeNBT", typ.EncodeEntity())
	}
	return d
}

func saveVehicleDragon(t *testing.T, typ world.EntityType, d *world.EntityData) map[string]any {
	t.Helper()
	want := world.CloneNativeEntityNBT(d.NativeNBT)
	tags := typ.EncodeNBT(d)
	if !reflect.DeepEqual(d.NativeNBT, want) {
		t.Errorf("%s encode mutated NativeNBT", typ.EncodeEntity())
	}
	return binaryNBT(t, world.MergeNativeEntityNBT(d.NativeNBT, tags))
}

func TestVehicleBinaryNBTBoats(t *testing.T) {
	for _, typ := range []world.EntityType{entityBoatType, entityChestBoatType} {
		for _, variant := range item.BoatVariants() {
			t.Run(fmt.Sprintf("%s/%d", typ.EncodeEntity(), variant.Int()), func(t *testing.T) {
				want := int32(variant.Int())
				d := new(world.EntityData)
				if typ == entityBoatType {
					boatBehaviourConfig{Variant: int(want), MaxPassengers: 2}.Apply(d)
				} else {
					chestBoatBehaviourConfig{Boat: boatBehaviourConfig{Variant: int(want)}}.Apply(d)
				}
				tags := typ.EncodeNBT(d)
				if tags["Variant"] != want {
					t.Fatalf("saved variant = %v, want %d", tags["Variant"], want)
				}
				if got := boatBaseBehaviour(loadVehicleDragon(t, typ, tags).Data).Variant(); got != want {
					t.Errorf("variant = %d, want %d", got, want)
				}
			})
		}
		d := loadVehicleDragon(t, typ, map[string]any{"Variant": int32(5), "adamant:state": map[string]any{"Variant": int32(0), "Other": "keep"}})
		b := boatBaseBehaviour(d.Data)
		if b.Variant() != 0 {
			t.Errorf("%s ignored zero variant", typ.EncodeEntity())
		}
		b.variant = 7
		saved := saveVehicleDragon(t, typ, d)
		if saved["adamant:state"].(map[string]any)["Other"] != "keep" || boatBaseBehaviour(loadVehicleDragon(t, typ, saved).Data).Variant() != 7 {
			t.Errorf("%s retained state masked updated variant or lost metadata", typ.EncodeEntity())
		}
	}
}

func TestVehicleBinaryNBTInventory(t *testing.T) {
	for _, tc := range []struct {
		typ  world.EntityType
		conf world.EntityConfig
		size int
	}{
		{entityChestBoatType, chestBoatConf, 27},
		{entityChestMinecartType, chestMinecartConf, 27},
		{entityHopperMinecartType, hopperMinecartConf, 5},
		{entityCommandBlockMinecartType, commandBlockMinecartConfig{Command: "say test", CustomName: "cart", TrackOutput: true, SuccessCount: 3}, 1},
	} {
		t.Run(tc.typ.EncodeEntity(), func(t *testing.T) {
			inv := func(d *world.EntityData) *inventory.Inventory {
				if b, ok := d.Data.(*commandBlockMinecartBehaviour); ok {
					return b.inv
				}
				return d.Data.(interface{ Inventory() *inventory.Inventory }).Inventory()
			}
			d := new(world.EntityData)
			tc.conf.Apply(d)
			slot := tc.size - 1
			want := item.NewStack(item.Diamond{}, 13).WithCustomName("Cargo").WithLore("first", "second")
			if err := inv(d).SetItem(slot, want); err != nil {
				t.Fatal(err)
			}
			tags := tc.typ.EncodeNBT(d)
			for _, partial := range []bool{false, true} {
				if partial {
					tags["adamant:state"] = map[string]any{"SpawnReason": "event", "Items": tags["Items"]}
					tags["Items"] = []map[string]any{}
				}
				got := loadVehicleDragon(t, tc.typ, tags)
				stack, err := inv(got).Item(slot)
				if err != nil || inv(got).Size() != tc.size || !stack.Equal(want) || !reflect.DeepEqual(stack.Lore(), want.Lore()) {
					t.Errorf("partial=%t: slot %d lost stack or lore: %v (%v)", partial, slot, stack, err)
				}
				if b, ok := got.Data.(*commandBlockMinecartBehaviour); ok && (b.command != "say test" || b.customName != "cart" || !b.trackOutput || b.successCount != 3) {
					t.Error("command fields changed")
				}
				if err := inv(got).SetItem(slot, item.Stack{}); err != nil {
					t.Fatal(err)
				}
				saved := saveVehicleDragon(t, tc.typ, got)
				if !inv(loadVehicleDragon(t, tc.typ, saved)).Empty() {
					t.Error("retained items reappeared")
				}
			}
		})
	}
}

func TestVehicleBinaryNBTDisplay(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	runtimeBlock, ok := world.BlockByRuntimeID(46)
	if !ok {
		t.Fatal("missing runtime palette entry 46")
	}
	for _, tc := range []struct {
		typ  world.EntityType
		conf world.EntityConfig
		bl   world.Block
	}{
		{entityMinecartType, minecartConf, block.Stone{}},
		{entityMinecartType, minecartConf, runtimeBlock},
		{entityChestMinecartType, chestMinecartConf, block.Chest{Facing: cube.East}},
		{entityHopperMinecartType, hopperMinecartConf, block.Hopper{Facing: cube.FaceDown}},
		{entityTNTMinecartType, tntMinecartConf, block.TNT{}},
		{entityCommandBlockMinecartType, commandBlockMinecartConfig{}, block.Chest{Facing: cube.West}},
	} {
		t.Run(tc.typ.EncodeEntity(), func(t *testing.T) {
			d := new(world.EntityData)
			tc.conf.Apply(d)
			cart := minecartBaseBehaviour(d.Data)
			cart.SetDisplayBlock(tc.bl, true)
			for _, offset := range []int{-11, 0, 9} {
				cart.SetDisplayOffset(offset)
				tags := tc.typ.EncodeNBT(d)
				got := minecartBaseBehaviour(loadVehicleDragon(t, tc.typ, tags).Data)
				if bl, ok := got.DisplayBlock(); !ok || !reflect.DeepEqual(bl, tc.bl) || got.DisplayOffset() != offset {
					t.Errorf("display = %T/%d, want %T/%d", bl, got.DisplayOffset(), tc.bl, offset)
				}
				delete(tags, "DisplayOffset")
				if minecartBaseBehaviour(loadVehicleDragon(t, tc.typ, tags).Data).DisplayOffset() != minecartDisplayOffset {
					t.Error("missing offset did not use default")
				}
				tags["adamant:state"] = map[string]any{"DisplayOffset": int32(-5)}
				if minecartBaseBehaviour(loadVehicleDragon(t, tc.typ, tags).Data).DisplayOffset() != -5 {
					t.Error("partial display offset lost")
				}
			}
			cart.SetDisplayBlock(nil, true)
			if minecartBaseBehaviour(loadVehicleDragon(t, tc.typ, tc.typ.EncodeNBT(d)).Data).CustomDisplay() {
				t.Error("cleared display came back")
			}
		})
	}
}

func TestVehicleBinaryNBTRetainedDisplay(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	d := loadVehicleDragon(t, entityMinecartType, map[string]any{
		"CustomDisplayTile": byte(1), "DisplayTile": int32(46), "adamant:runtime_display": byte(1),
		"adamant:state": map[string]any{"DisplayOffset": int32(-5)},
	})
	cart := minecartBaseBehaviour(d.Data)
	want := block.Chest{Facing: cube.South}
	cart.SetDisplayBlock(want, true)
	cart.SetDisplayOffset(0)
	saved := saveVehicleDragon(t, entityMinecartType, d)
	after := minecartBaseBehaviour(loadVehicleDragon(t, entityMinecartType, saved).Data)
	if got, ok := after.DisplayBlock(); !ok || !reflect.DeepEqual(got, want) || after.DisplayOffset() != 0 {
		t.Errorf("stale display after changing a runtime block to a chest: %T/%d", got, after.DisplayOffset())
	}
}

func TestVehicleBinaryNBTCounters(t *testing.T) {
	for _, tc := range []struct {
		tags           map[string]any
		fuse, cooldown int
		enabled        bool
	}{
		{map[string]any{}, -1, 0, true},
		{map[string]any{"fuse": int32(37), "Enabled": byte(0), "TransferCooldown": int32(8)}, 37, 8, false},
		{map[string]any{"fuse": int32(0), "Enabled": byte(1)}, 0, 0, true},
		{map[string]any{"fuse": int32(37), "Enabled": byte(1), "TransferCooldown": int32(8), "adamant:state": map[string]any{"fuse": int32(0), "Enabled": byte(0)}}, 0, 8, false},
	} {
		tnt := loadVehicleDragon(t, entityTNTMinecartType, tc.tags)
		hopper := loadVehicleDragon(t, entityHopperMinecartType, tc.tags)
		check := func() {
			t.Helper()
			b := hopper.Data.(*hopperMinecartBehaviour)
			if fuse := tnt.Data.(*minecartTNTBehaviour).FuseTicks(); fuse != tc.fuse || b.enabled != tc.enabled || int(b.transferCooldown) != tc.cooldown {
				t.Errorf("fuse=%d enabled=%t cooldown=%d, want %d/%t/%d", fuse, b.enabled, b.transferCooldown, tc.fuse, tc.enabled, tc.cooldown)
			}
		}
		check()
		tnt.Data.(*minecartTNTBehaviour).fuse = 15
		h := hopper.Data.(*hopperMinecartBehaviour)
		h.enabled, h.transferCooldown = true, 2
		reloaded := loadVehicleDragon(t, entityTNTMinecartType, saveVehicleDragon(t, entityTNTMinecartType, tnt))
		reloadedHopper := loadVehicleDragon(t, entityHopperMinecartType, saveVehicleDragon(t, entityHopperMinecartType, hopper)).Data.(*hopperMinecartBehaviour)
		if reloaded.Data.(*minecartTNTBehaviour).fuse != 15 || !reloadedHopper.enabled || reloadedHopper.transferCooldown != 2 {
			t.Error("retained state masked updated fuse or hopper settings")
		}
		tnt = loadVehicleDragon(t, entityTNTMinecartType, tc.tags)
		hopper = loadVehicleDragon(t, entityHopperMinecartType, tc.tags)
		tnt.NativeNBT, hopper.NativeNBT = nil, nil
		tnt = loadVehicleDragon(t, entityTNTMinecartType, entityTNTMinecartType.EncodeNBT(tnt))
		hopper = loadVehicleDragon(t, entityHopperMinecartType, entityHopperMinecartType.EncodeNBT(hopper))
		check()
	}
}

func TestVehicleBinaryNBTPendingLoot(t *testing.T) {
	const table = "loot_tables/chests/abandoned_mineshaft.json"
	const seed = int64(-1<<42 + 37)
	stack := item.WriteNBT(item.NewStack(item.Diamond{}, 2))
	stack["Slot"] = byte(0)
	tags := map[string]any{"LootTable": table, "LootTableSeed": seed, "Items": []map[string]any{stack}}
	d := loadVehicleDragon(t, entityChestMinecartType, tags)
	saved := saveVehicleDragon(t, entityChestMinecartType, d)
	items, _ := saved["Items"].([]any)
	if !d.Data.(*minecartContainerBehaviour).inv.Empty() || len(items) != 0 || saved["LootTable"] != table || saved["LootTableSeed"] != seed {
		t.Error("pending loot lost its table/seed or exposed stale items")
	}
}

func TestVehicleDragonNBTOwnership(t *testing.T) {
	stack := item.WriteNBT(item.NewStack(item.Diamond{}, 3).WithLore("first", "second"))
	stack["Slot"] = byte(4)
	items := []map[string]any{stack}
	for _, tc := range []struct {
		name string
		typ  world.EntityType
		tags map[string]any
	}{
		{"cargo", entityChestMinecartType, map[string]any{
			"CustomDisplayTile": byte(1), "DisplayOffset": int32(8),
			"adamant:state": map[string]any{"Items": items, "DisplayOffset": int32(0)},
		}},
		{"pending", entityChestMinecartType, map[string]any{
			"Items": items, "LootTableSeed": int64(31),
			"adamant:state": map[string]any{
				"LootTable": "loot_tables/chests/abandoned_mineshaft.json", "LootTableSeed": int64(0),
			},
		}},
		{"dragon", entityEnderDragonType, map[string]any{
			"Attributes": []map[string]any{{
				"Name": "minecraft:health", "Base": float32(312), "Current": float32(219),
				"Extension": []int32{3, 4, 5},
			}},
			"adamant:state": map[string]any{"FightOrigin": []int32{-7, 21, 41}, "Unrelated": "keep"},
		}},
	} {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared=%t", tc.name, shared), func(t *testing.T) {
				// Independently decode the snapshot so even a shared backing
				// array in a clone implementation cannot hide a write.
				wire, original := binaryNBT(t, tc.tags), binaryNBT(t, tc.tags)
				d := &world.EntityData{NativeNBT: wire}
				if !shared {
					d.NativeNBT = binaryNBT(t, tc.tags)
				}
				check := func(stage string) {
					t.Helper()
					if !reflect.DeepEqual(wire, original) || !reflect.DeepEqual(d.NativeNBT, original) {
						t.Fatalf("%s changed the input or retained NBT", stage)
					}
				}
				tc.typ.DecodeNBT(wire, d)
				check("decode")
				raw := tc.typ.EncodeNBT(d)
				check("encode")
				before := binaryNBT(t, raw)
				// Mutate the encoder's own output before a world merge or a
				// second binary round trip can detach shared maps and slices.
				state := raw["adamant:state"].(map[string]any)
				switch tc.name {
				case "cargo":
					entry := raw["Items"].([]map[string]any)[0]
					display := entry["tag"].(map[string]any)["display"].(map[string]any)
					display["Lore"].([]string)[0] = "changed"
					entry["Count"] = byte(1)
				case "pending":
					if before["LootTableSeed"] != int64(0) {
						t.Fatal("retained seed overrode explicit zero")
					}
					state["LootTableSeed"] = int64(99)
				case "dragon":
					raw["Attributes"].([]any)[0].(map[string]any)["Current"] = float32(1)
					state["FightOrigin"].([]int32)[0] = 99
				}
				clear(state)
				clear(raw)
				check("editing encoded output")
				if !reflect.DeepEqual(before, binaryNBT(t, tc.typ.EncodeNBT(d))) {
					t.Fatal("editing encoded output changed live state")
				}
				check("second encode")
			})
		}
	}
}

func TestVehicleDragonNBTZeroAndMissing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tags    map[string]any
		display bool
		offset  int
	}{
		{"defaults", map[string]any{}, true, minecartDisplayOffset},
		{"disabled", map[string]any{"CustomDisplayTile": byte(0)}, false, 0},
		{"offset", map[string]any{"CustomDisplayTile": byte(1), "DisplayOffset": int32(0)}, true, 0},
		{"default_block_offset", map[string]any{"DisplayOffset": int32(0)}, true, 0},
		{"partial_offset", map[string]any{
			"DisplayOffset": int32(9), "adamant:state": map[string]any{"DisplayOffset": int32(0)},
		}, true, 0},
		{"partial_disabled", map[string]any{
			"CustomDisplayTile": byte(1), "adamant:state": map[string]any{"CustomDisplayTile": byte(0)},
		}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := loadVehicleDragon(t, entityChestMinecartType, tc.tags)
			b := minecartBaseBehaviour(d.Data)
			if b.CustomDisplay() != tc.display || (tc.display && b.DisplayOffset() != tc.offset) {
				t.Errorf("display=%v offset=%d, want %v/%d", b.CustomDisplay(), b.DisplayOffset(), tc.display, tc.offset)
			}
			saved := saveVehicleDragon(t, entityChestMinecartType, d)
			if saved["CustomDisplayTile"] != boolByte(tc.display) || (tc.display && saved["DisplayOffset"] != int32(tc.offset)) {
				t.Errorf("saved display=%v offset=%v", saved["CustomDisplayTile"], saved["DisplayOffset"])
			}
		})
	}
	for _, tc := range []struct {
		name  string
		tags  map[string]any
		phase dragonPhase
		death int
	}{
		{"missing", map[string]any{}, dragonHovering, 0},
		{"explicit_zero", map[string]any{"DragonPhase": int32(0), "DragonDeathTime": int32(0)}, dragonHoldingPattern, 0},
		{"partial_zero", map[string]any{
			"DragonPhase": int32(dragonDying), "DragonDeathTime": int32(171),
			"adamant:state": map[string]any{"DragonPhase": int32(0), "DragonDeathTime": int32(0)},
		}, dragonHoldingPattern, 0},
		{"partial_missing", map[string]any{
			"DragonPhase": int32(dragonDying), "DragonDeathTime": int32(171),
			"adamant:state": map[string]any{"Health": float32(0)},
		}, dragonDying, 171},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := loadVehicleDragon(t, entityEnderDragonType, tc.tags)
			b := d.Data.(*enderDragonBehaviour)
			if b.phase != tc.phase || b.deathTime != tc.death {
				t.Errorf("phase=%d death=%d, want %d/%d", b.phase, b.deathTime, tc.phase, tc.death)
			}
			saved := saveVehicleDragon(t, entityEnderDragonType, d)
			if saved["DragonPhase"] != int32(tc.phase) || saved["DragonDeathTime"] != int32(tc.death) {
				t.Errorf("saved phase=%v death=%v", saved["DragonPhase"], saved["DragonDeathTime"])
			}
		})
	}
}

func TestDragonBinaryNBT(t *testing.T) {
	origin := cube.Pos{-41000, 70, 123}
	for phase := dragonHoldingPattern; phase <= dragonHovering; phase++ {
		b := enderDragonBehaviourConfig{Phase: phase, FightOrigin: origin, DeathTime: 77, SittingDamage: 4.5}.New()
		b.health.SetMaxHealth(365.5)
		b.health.AddHealth(43.25)
		tags := entityEnderDragonType.EncodeNBT(&world.EntityData{Data: b})
		d := loadVehicleDragon(t, entityEnderDragonType, tags)
		got := d.Data.(*enderDragonBehaviour)
		if got.health.Health() != 243.25 || got.health.MaxHealth() != 365.5 || got.phase != phase || got.origin != origin || got.deathTime != 77 || got.sittingDamage != 4.5 {
			t.Errorf("phase %d: got %g/%g phase=%d origin=%v death=%d damage=%g", phase, got.health.Health(), got.health.MaxHealth(), got.phase, got.origin, got.deathTime, got.sittingDamage)
		}
	}
}

func TestDragonBinaryNBTPartial(t *testing.T) {
	for _, tc := range []struct {
		name            string
		tags            map[string]any
		health, maximum float64
		phase           dragonPhase
		death           int
	}{
		{"missing", map[string]any{}, 200, 200, dragonHovering, 0},
		{"max_only", map[string]any{"MaxHealth": float32(275)}, 275, 275, dragonHovering, 0},
		{"dead", map[string]any{"Health": float32(0), "DragonPhase": int32(dragonDying), "DragonDeathTime": int32(172)}, 0, 200, dragonDying, 172},
		{"zero", map[string]any{"Health": float32(84), "MaxHealth": float32(250), "DragonPhase": int32(5), "DragonDeathTime": int32(13), "adamant:state": map[string]any{"Health": float32(0), "DragonPhase": int32(0), "Other": "keep"}}, 0, 250, dragonHoldingPattern, 13},
		{"partial", map[string]any{"Health": float32(150), "DragonPhase": int32(7), "adamant:state": map[string]any{"MaxHealth": float32(300), "DragonDeathTime": int32(31)}}, 150, 300, dragonSittingAttacking, 31},
		{"native", map[string]any{"Attributes": []map[string]any{{"Name": "minecraft:health", "Base": float32(315), "Current": float32(257), "Other": "keep"}}, "adamant:state": map[string]any{"SpawnReason": "event"}}, 257, 315, dragonHovering, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := loadVehicleDragon(t, entityEnderDragonType, tc.tags)
			b := d.Data.(*enderDragonBehaviour)
			if b.health.Health() != tc.health || b.health.MaxHealth() != tc.maximum || b.phase != tc.phase || b.deathTime != tc.death {
				t.Errorf("health=%g/%g phase=%d death=%d", b.health.Health(), b.health.MaxHealth(), b.phase, b.deathTime)
			}
			b.health.SetMaxHealth(33)
			b.health.AddHealth(33)
			b.setPhase(nil, nil, dragonLanding)
			b.deathTime = 0
			saved := saveVehicleDragon(t, entityEnderDragonType, d)
			if tc.name == "native" {
				a, ok := nativeMobAttribute(saved, "minecraft:health")
				if !ok || a.Base != 33 || a.Current != 33 || a.Raw["Other"] != "keep" {
					t.Error("stale or overwritten native health")
				}
			}
			after := loadVehicleDragon(t, entityEnderDragonType, saved).Data.(*enderDragonBehaviour)
			if after.health.Health() != 33 || after.health.MaxHealth() != 33 || after.phase != dragonLanding || after.deathTime != 0 {
				t.Error("stale retained fields masked live changes")
			}
		})
	}
}

func TestDragonBinaryNBTFight(t *testing.T) {
	db, err := mcdb.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, portal := range []*cube.Pos{nil, {}, {-45000, 75, 17}} {
		want := world.DragonFightData{DragonSpawned: true, DragonUniqueID: 1<<45 + 11, PreviouslyKilled: true, ExitPortal: portal, Gateways: []int32{17, 0, 8}, IsRespawning: true, RespawnStage: "start", RespawnTime: 11, RespawnCrystalIDs: []int64{1 << 39, -3}}
		f := newDragonFight(19, want)
		if err := db.SaveDragonFightData(f.Data()); err != nil {
			t.Fatal(err)
		}
		got, ok, err := db.LoadDragonFightData()
		if err != nil || !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("fight=%+v, present=%t err=%v", got, ok, err)
		}
	}
}

func TestVehicleDragonBinaryNBTWorld(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	for _, tc := range []struct {
		typ  world.EntityType
		conf world.EntityConfig
	}{
		{entityBoatType, boatConf}, {entityChestBoatType, chestBoatConf}, {entityMinecartType, minecartConf},
		{entityChestMinecartType, chestMinecartConf}, {entityHopperMinecartType, hopperMinecartConf}, {entityTNTMinecartType, tntMinecartConf},
		{entityCommandBlockMinecartType, commandBlockMinecartConfig{}}, {entityEnderDragonType, enderDragonBehaviourConfig{}}, {entityDragonFireballType, dragonFireballConf},
	} {
		t.Run(tc.typ.EncodeEntity(), func(t *testing.T) {
			patch := binaryNBT(t, map[string]any{"CustomName": "Courier", "CustomNameVisible": byte(1), "Other": int32(7), "adamant:state": map[string]any{"SpawnReason": "event", "Extra": "keep"}})
			// Furnace and spawner carts have no registered behaviour in this
			// tree. Check only opaque tag retention through the generic cart.
			if tc.typ == entityMinecartType {
				patch["Fuel"], patch["PushX"], patch["PushZ"] = int16(121), -0.75, 0.25
				patch["Delay"] = int16(0)
				patch["SpawnData"] = map[string]any{"entity": map[string]any{"id": "minecraft:pig"}}
			}
			var saved map[string]any
			mustDo(t, w, func(tx *world.Tx) {
				h := world.NewEntity(tc.typ, tc.conf)
				tx.AddEntity(h)
				if err := h.MergeNBT(tx, patch); err != nil {
					t.Error(err)
					return
				}
				saved = w.EntityNBT(h)
			})
			got := binaryNBT(t, saved)
			state, _ := got["adamant:state"].(map[string]any)
			if got["CustomName"] != "Courier" || got["NameTag"] != "Courier" || got["CustomNameVisible"] != byte(1) || got["Other"] != int32(7) || state["Extra"] != "keep" || state["SpawnReason"] != "event" {
				t.Errorf("lost shared name or retained metadata: name=%v tag=%v", got["CustomName"], got["NameTag"])
			}
			if tc.typ == entityMinecartType {
				for _, key := range []string{"Fuel", "PushX", "PushZ", "Delay", "SpawnData"} {
					if !reflect.DeepEqual(got[key], patch[key]) {
						t.Errorf("lost retained %s", key)
					}
				}
			}
			if loadVehicleDragon(t, tc.typ, got).Data == nil {
				t.Fatal("missing behaviour")
			}
		})
	}
}

func TestMinecartInventorySignalSnapshot(t *testing.T) {
	for _, size := range []int{1, 5, 27, 32} {
		inv := inventory.New(size, nil)
		check := func() {
			t.Helper()
			var sum float32
			for _, stack := range inv.Slots() {
				if !stack.Empty() {
					sum += float32(stack.Count()) / float32(max(1, stack.MaxCount()))
				}
			}
			want := 0
			if sum > 0 {
				want = int(sum/float32(size)*14) + 1
			}
			if got := minecartInventorySignal(inv); got != want {
				t.Fatalf("size %d: signal %d, want %d", size, got, want)
			}
		}
		check()
		for i := range size {
			stack := item.NewStack(item.Diamond{}, 1+i%64)
			if i%2 == 0 {
				stack = item.NewStack(item.EnderPearl{}, 16)
			}
			if err := inv.SetItem(size-1-i, stack); err != nil {
				t.Fatal(err)
			}
			check()
		}
		inv.Clear()
		check()
	}
}
