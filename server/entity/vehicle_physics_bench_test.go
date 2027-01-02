package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestVehicleContainerNBTRoundTrip(t *testing.T) {
	const table = "loot_tables/chests/abandoned_mineshaft.json"
	const seed = int64(-1<<42 + 37)
	type container interface{ Inventory() *inventory.Inventory }

	for _, tc := range []struct {
		name string
		typ  world.EntityType
		conf world.EntityConfig
		size int
	}{
		{"ChestBoat", entityChestBoatType, chestBoatConf, 27},
		{"HopperMinecart", entityHopperMinecartType, hopperMinecartConf, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
			defer w.Close()
			want := make([]item.Stack, tc.size)
			want[0] = item.NewStack(item.Diamond{}, 3).WithCustomName("Cargo")
			want[tc.size-1] = item.NewStack(item.Emerald{}, 17)

			var saved map[string]any
			<-w.Exec(func(tx *world.Tx) {
				h := world.NewEntity(tc.typ, tc.conf)
				tx.AddEntity(h)
				// Both types retain loot metadata in the native actor NBT.
				// Populate the live inventory separately so the saved Items
				// must come from the vehicle encoder.
				if err := h.MergeNBT(tx, map[string]any{"LootTable": table, "LootTableSeed": seed}); err != nil {
					t.Error(err)
					return
				}
				e, ok := h.Entity(tx)
				if !ok {
					t.Error("vehicle missing after NBT load")
					return
				}
				beh := e.(interface{ Behaviour() Behaviour }).Behaviour()
				inv := beh.(container).Inventory()
				for _, slot := range []int{0, tc.size - 1} {
					if err := inv.SetItem(slot, want[slot]); err != nil {
						t.Error(err)
						return
					}
				}
				saved = w.EntityNBT(h)
			})
			if t.Failed() {
				return
			}
			if saved["LootTable"] != table || saved["LootTableSeed"] != seed {
				t.Fatalf("saved loot table = %v, seed = %v", saved["LootTable"], saved["LootTableSeed"])
			}
			var decoded world.EntityData
			world.DecodeEntityNBT(tc.typ, saved, &decoded)
			got := decoded.Data.(container).Inventory().Slots()
			if len(got) != len(want) {
				t.Fatalf("inventory size = %d, want %d", len(got), len(want))
			}
			for slot, stack := range want {
				if !got[slot].Equal(stack) {
					t.Errorf("slot %d = %v, want %v", slot, got[slot], stack)
				}
			}
		})
	}
}

func loadChestMinecart(t testing.TB, cart *minecartContainer) {
	t.Helper()
	if err := cart.Inventory().SetItem(0, item.NewStack(item.Diamond{}, 64)); err != nil {
		t.Error(err)
	}
}

func TestChestMinecartLoadedRailDeceleration(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		const speed = 0.25
		spawn := func(z int) *minecartContainer {
			pos := cube.Pos{8, 64, z}
			placeMinecartRailLine(tx, pos, block.RailEastWest, block.Rail{Direction: block.RailEastWest})
			opts := world.EntitySpawnOpts{Position: pos.Vec3Middle(), Velocity: mgl64.Vec3{speed, 0, 0}}
			return tx.AddEntity(opts.New(entityChestMinecartType, chestMinecartConf)).(*minecartContainer)
		}
		// Separate parallel tracks keep both carts outside each other's collision scan.
		empty, loaded := spawn(4), spawn(10)
		loadChestMinecart(t, loaded)
		empty.Tick(tx, 0)
		loaded.Tick(tx, 0)
		slow, fast := loaded.Velocity()[0], empty.Velocity()[0]
		if !(0 < slow && slow < fast && fast < speed) {
			t.Errorf("expected 0 < loaded speed (%g) < empty speed (%g) < initial speed (%g)", slow, fast, speed)
		}
	})
}

func BenchmarkBoatTick(b *testing.B) {
	for _, surface := range []struct {
		name  string
		block world.Block
		y     float64
	}{
		{"Water", block.Water{Still: true, Depth: 8}, 64 - boatNetworkOffset},
		{"Land", block.Stone{}, 64},
	} {
		b.Run(surface.name, func(b *testing.B) {
			benchmarkVehicleTick(b, func(tx *world.Tx) world.TickerEntity {
				for x := 6; x <= 10; x++ {
					for z := 6; z <= 10; z++ {
						tx.SetBlock(cube.Pos{x, 63, z}, surface.block, nil)
					}
				}
				opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8, surface.y, 8}}
				return tx.AddEntity(NewBoat(opts, 0)).(*Boat)
			})
		})
	}
}

func BenchmarkMinecartTick(b *testing.B) {
	for _, cart := range []struct {
		name   string
		typ    world.EntityType
		conf   world.EntityConfig
		loaded bool
	}{
		{"Rail", entityMinecartType, minecartConf, false},
		{"EmptyChestRail", entityChestMinecartType, chestMinecartConf, false},
		{"NonEmptyChestRail", entityChestMinecartType, chestMinecartConf, true},
	} {
		b.Run(cart.name, func(b *testing.B) {
			benchmarkVehicleTick(b, func(tx *world.Tx) world.TickerEntity {
				pos := cube.Pos{8, 64, 8}
				placeMinecartRailLine(tx, pos, block.RailEastWest, block.Rail{Direction: block.RailEastWest})
				opts := world.EntitySpawnOpts{Position: pos.Vec3Middle()}
				e := tx.AddEntity(opts.New(cart.typ, cart.conf)).(world.TickerEntity)
				if cart.loaded {
					loadChestMinecart(b, e.(*minecartContainer))
				}
				return e
			})
		})
	}
}

// Measure one full entity tick without ticking the world. Warm up in the
// same transaction so setup and initial block and entity lookups are untimed.
func benchmarkVehicleTick(b *testing.B, spawn func(*world.Tx) world.TickerEntity) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		e := spawn(tx)
		const warm = 100
		for tick := range int64(warm) {
			e.Tick(tx, tick)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for tick := range b.N {
			e.Tick(tx, int64(warm+tick))
		}
		b.StopTimer()
		if y := e.Position()[1]; e.H().Closed() || y < 63 || y > 65 {
			b.Errorf("vehicle left its surface at %v", e.Position())
		}
	})
}
