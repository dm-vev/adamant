package entity

import (
	"maps"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestVillagerSensorRefresh(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 65, 8.5}}
		v := tx.AddEntity(opts.New(entityVillagerType, villagerBehaviourConfig{Profession: "minecraft:farmer"})).(*Villager)
		b := v.behaviour()
		m := b.ai.Mob(v.Ent, v)
		baby := villagerBehaviourConfig{Age: -20}
		first := tx.AddEntity(opts.New(entityVillagerType, baby)).H()
		second := tx.AddEntity(opts.New(entityVillagerType, baby)).H()
		visible := &nearestVisibleLiving{seen: map[*world.EntityHandle]bool{first: true, second: true}}
		b.br.set(memNearestVisibleLivingEntities, visible)
		scan := func(want ...*world.EntityHandle) {
			t.Helper()
			villagerBabiesSensor{}.doTick(m, b.br)
			raw, present := b.br.get(memVisibleVillagerBabies)
			got, _ := raw.([]*world.EntityHandle)
			if present != (len(want) > 0) || !slices.Equal(got, want) {
				t.Error("visible babies did not follow current visibility and nearest-first order")
			}
		}
		visible.entities = []*world.EntityHandle{first, second}
		scan(first, second)
		visible.entities = []*world.EntityHandle{second, first}
		scan(second, first)
		visible.seen[first] = false
		scan(second)
		visible.seen[second] = false
		scan()

		sensor := villagerSecondaryPoiSensor{b}
		for _, pos := range []cube.Pos{{8, 64, 8}, {9, 64, 8}} {
			tx.SetBlock(pos, block.Farmland{Hydration: 7}, nil)
			sensor.doTick(m, b.br)
			raw, _ := b.br.get(memSecondaryJobSite)
			if sites, _ := raw.([]globalPos); len(sites) != 1 || sites[0].pos != pos {
				t.Errorf("expected the single current field at %v, got %v", pos, sites)
			}
			tx.SetBlock(pos, block.Air{}, nil)
		}
		sensor.doTick(m, b.br)
		if b.br.has(memSecondaryJobSite) {
			t.Error("kept a removed field")
		}
	})
}

func TestVillagerFoodThresholds(t *testing.T) {
	b := villagerBehaviourConfig{FoodLevel: 4, Inventory: []villagerInventorySlot{
		{Slot: 0, Stack: item.NewStack(item.Wheat{}, 2)},
		{Slot: 1, Stack: item.NewStack(item.Emerald{}, 16)},
	}}.New()
	v := &Villager{&Ent{data: &world.EntityData{Data: b}}}
	if !v.CanBreed() || !v.WantsMoreFood() || v.HasExcessFood() {
		t.Error("stored food should only count towards breeding")
	}
	for _, n := range []int{1, 3, 4, 30, 31} {
		if err := b.inventory.SetItem(7, item.NewStack(item.Wheat{}, n).WithCustomName("Grain")); err != nil {
			t.Fatal(err)
		}
		if v.WantsMoreFood() || v.HasExcessFood() != (n >= 4) || b.hasItems("minecraft:wheat", 33) != (n >= 31) {
			t.Errorf("wrong threshold for %d wheat across slots", n+2)
		}
	}
	if err := b.inventory.SetItem(7, item.NewStack(item.Bread{}, 1)); err != nil {
		t.Fatal(err)
	}
	if !b.hasFoodPoints(20) || b.hasFoodPoints(21) || b.hasItems("minecraft:bone_meal", 1) {
		t.Error("mixed stacks should give exactly 20 food points and no bone meal")
	}
}

func TestVillagerGossipDecay(t *testing.T) {
	b := villagerBehaviourConfig{LastGossipDecay: 30}.New()
	maxima := map[string]int{"major_negative": 100, "minor_negative": 200, "minor_positive": 25, "major_positive": 20, "trading": 25}
	for kind := range maxima {
		b.addGossip("one", kind, 500)
	}
	b.addGossip("two", "trading", 3)
	b.addGossip("three", "minor_negative", 22)
	b.tickGossip(24029)
	if !maps.Equal(b.gossips["one"], maxima) || b.lastGossipDecay != 30 {
		t.Error("incorrect gossip caps or early decay")
	}
	b.tickGossip(24030)
	want := map[string]int{"major_negative": 90, "minor_negative": 180, "minor_positive": 24, "major_positive": 20, "trading": 23}
	if !maps.Equal(b.gossips["one"], want) || b.lastGossipDecay != 24030 || len(b.gossips) != 2 || b.gossips["three"]["minor_negative"] != 2 {
		t.Errorf("wrong decay or cleanup at the two-point threshold: %v", b.gossips)
	}
}

func TestVillagerGossipTransfer(t *testing.T) {
	// The sorted entries have weights 5*12, 5*20, 40, 20 and 25.
	// Check individual draws, including the major positive entry which
	// participates in selection but decays completely on transfer.
	source := villagerBehaviour{gossips: map[string]map[string]int{
		"one": {"major_negative": 12, "major_positive": 20, "minor_negative": 40, "minor_positive": 20, "trading": 25},
	}}
	dest := villagerBehaviour{gossips: make(map[string]map[string]int)}
	rng := vanilla.NewXoroshiroRandom(17)
	expected := rng
	m := &Mob{Ent: &Ent{}, AI: &MobAI{random: &rng}}
	for range 64 {
		clear(dest.gossips)
		dest.transferGossip(m, &source, 1)
		var want map[string]int
		switch draw := expected.NextInt(245); {
		case draw < 60:
			want = map[string]int{"major_negative": 2}
		case draw < 160:
			// Nothing survives the 20-point transfer penalty.
		case draw < 200:
			want = map[string]int{"minor_negative": 20}
		case draw < 220:
			want = map[string]int{"minor_positive": 15}
		default:
			want = map[string]int{"trading": 5}
		}
		if !maps.Equal(dest.gossips["one"], want) {
			t.Fatalf("transferred %v, want %v", dest.gossips["one"], want)
		}
	}
}

func TestVillagerPickUpItemsNoDupe(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := mgl64.Vec3{0.5, 65, 0.5}
	var vh, dropped *world.EntityHandle
	mustDo(t, w, func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Stone{}, nil)
		vh = tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: pos})).H()
		de := tx.AddEntity(NewItemPickupDelay(world.EntitySpawnOpts{Position: pos}, item.NewStack(item.Bread{}, 5), 0))
		de.(*Ent).Behaviour().(*ItemBehaviour).pickupDelay = 0
		dropped = de.H()
	})
	mustDo(t, w, func(tx *world.Tx) {
		ve, _ := vh.Entity(tx)
		v := ve.(*Villager)
		b := v.behaviour()
		m := b.ai.Mob(v.Ent, v)
		b.pickUpItems(m)
		var total int
		for _, s := range b.inventory.Slots() {
			if !s.Empty() {
				total += s.Count()
			}
		}
		if total != 5 {
			var seen int
			for range tx.EntitiesWithin(m.BBox().Grow(2)) {
				seen++
			}
			var seenItems int
			for range tx.EntitiesOfTypesWithin(m.BBox().Grow(2), itemEntityTypes) {
				seenItems++
			}
			t.Fatalf("villager picked up %d bread from stack of 5 (seen=%d seenItems=%d mobGriefingDisabled=%v alive=%v wants=%v)", total, seen, seenItems, mobGriefingDisabled(m.tx), m.Alive(), b.wantsToPickUp(m, item.NewStack(item.Bread{}, 5)))
		}
		if !dropped.Closed() {
			t.Fatalf("expected picked-up bread entity to be closed")
		}
	})
}

func TestVillagerPoiCheckHandlesTickReset(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: pos})).(*Villager)
		b := v.behaviour()
		m := b.ai.Mob(v.Ent, v)
		b.br.set(memHome, globalPos{dim: tx.World().Dimension(), pos: cube.Pos{2, 65, 0}})
		task := newValidateNearbyPoi(b, func(world.POI) bool { return false }, memHome)
		// Run once at tick 100 so nextCheck becomes 120.
		if !task.trigger(m, 100) {
			t.Fatal("expected initial POI check at tick 100 to run")
		}
		// Within 20 ticks (tick 105) it should throttle.
		b.br.set(memHome, globalPos{dim: tx.World().Dimension(), pos: cube.Pos{2, 65, 0}})
		if task.trigger(m, 105) {
			t.Fatal("expected POI check at tick 105 to be throttled")
		}
		// After world tick reset backwards > 20 (tick 5), it should run immediately.
		if !task.trigger(m, 5) {
			t.Fatal("expected POI check after tick reset (120 -> 5) to run immediately")
		}
	})
}

func TestFarmerCompostItemsNoPanic(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		comp := block.Composter{Level: 0}
		tx.SetBlock(pos, comp, nil)
		v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 1.5}})).(*Villager)
		b := v.behaviour()
		if _, err := b.inventory.AddItem(item.NewStack(block.WheatSeeds{}, 12)); err != nil {
			t.Fatalf("failed to add wheat seeds: %v", err)
		}
		m := &Mob{Ent: v.Ent, AI: &b.ai, Self: v}
		b.compostItems(m, pos, comp)
		if got := tx.Block(pos).(block.Composter).Level; got < 1 {
			t.Fatalf("expected composter to fill from farmer seeds, got level %d", got)
		}
		if rem := villagerItemCount(b.inventory.Slots(), "minecraft:wheat_seeds"); rem != 10 {
			t.Fatalf("expected 10 wheat seeds remaining, got %d", rem)
		}
	})
}

func TestVillagerMakeBreadPartialAddNoDupe(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Villager)
		b := v.behaviour()
		// Fill all 8 slots: 7 full stone stacks, 1 slot with 6 wheat (enough for 2 loaves, 0 empty slots).
		for i := range 7 {
			_ = b.inventory.SetItem(i, item.NewStack(block.Stone{}, 64))
		}
		_ = b.inventory.SetItem(7, item.NewStack(item.Wheat{}, 6))
		m := &Mob{Ent: v.Ent, AI: &b.ai, Self: v}
		b.makeBread(m)
		inInv := villagerItemCount(b.inventory.Slots(), "minecraft:bread")
		dropped := 0
		for e := range tx.EntitiesWithin(cube.Box(-2, 62, -2, 3, 67, 3)) {
			if ent, ok := e.(*Ent); ok {
				if ib, ok := ent.Behaviour().(*ItemBehaviour); ok {
					if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:bread" {
						dropped += ib.Item().Count()
					}
				}
			}
		}
		if inInv+dropped != 2 {
			t.Fatalf("expected 2 total loaves (inv=%d, dropped=%d), got %d", inInv, dropped, inInv+dropped)
		}
	})
}

func TestVillagerTryToGiveBirthReturnsFalseWhenNoBed(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		v1 := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Villager)
		v2 := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 64, 0.5}})).(*Villager)
		b1, b2 := v1.behaviour(), v2.behaviour()
		b1.foodLevel, b2.foodLevel = 12, 12
		m := &Mob{Ent: v1.Ent, AI: &b1.ai, Self: v1}
		if villagerTryToGiveBirth(m, v1, v2) {
			t.Fatal("expected villagerTryToGiveBirth to return false without a vacant bed")
		}
		if v1.FoodLevel() != 12 || v2.FoodLevel() != 12 {
			t.Fatalf("food consumed on failed birth: v1=%d v2=%d", v1.FoodLevel(), v2.FoodLevel())
		}
	})
}
