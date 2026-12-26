package entity

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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

func TestDeathRegistryConcurrentRace(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	var entities []world.Entity
	mustDo(t, w, func(tx *world.Tx) {
		for range 8 {
			entities = append(entities, tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})))
		}
	})
	var baseTx *world.Tx
	<-w.Exec(func(tx *world.Tx) {
		baseTx = tx
		// Exercise concurrent lookup/init directly against World.Components() under -race.
		var wg sync.WaitGroup
		for i, e := range entities {
			wg.Add(2)
			id := e.H().UUID()
			go func(ent world.Entity) {
				defer wg.Done()
				for range 50 {
					recordDeath(baseTx, ent)
				}
			}(e)
			go func(idx int) {
				defer wg.Done()
				for range 50 {
					recentDeath(baseTx, id)
				}
			}(i)
		}
		wg.Wait()
	})
}

func TestEncodeNativeMobItemsDamageInt16(t *testing.T) {
	t.Parallel()
	slot := int32(2)
	encoded := encodeNativeMobItems([]nativeMobItem{
		{Name: "minecraft:potion", Count: 1, Damage: 17, WasPickedUp: 0, Slot: &slot},
		{Name: "minecraft:custom", Count: 1, Damage: 40000, WasPickedUp: 1},
	}, "ChestItems")
	first := encoded[0].(map[string]any)
	dmg, ok := first["Damage"].(int16)
	if !ok || dmg != 17 {
		t.Fatalf("Damage = %#v (%T), want int16(17)", first["Damage"], first["Damage"])
	}
	second := encoded[1].(map[string]any)
	dmg32, ok := second["Damage"].(int32)
	if !ok || dmg32 != 40000 {
		t.Fatalf("out-of-range Damage = %#v (%T), want int32(40000)", second["Damage"], second["Damage"])
	}
}

type stubPlayerType struct{ world.EntityType }

func (stubPlayerType) EncodeEntity() string { return "minecraft:player" }

func TestWardenEvictionUsesSortOrder(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		var a angerManagement
		for range maxWardenSuspects {
			c := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}))
			a.increaseAnger(c, 50)
		}
		// A player with lower non-angry anger (10) outranks a non-player mob (50) in sort order.
		playerHandle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(stubPlayerType{}, stubEmptyConfig{})
		// Directly test compareAngerSuspect and eviction semantics.
		last := a.suspects[len(a.suspects)-1]
		cand := &angerSuspect{h: playerHandle, anger: 10}
		if compareAngerSuspect(cand, last) >= 0 {
			t.Fatalf("expected player(10) to outrank cow(50) in compareAngerSuspect")
		}
		_ = playerHandle.Close()
	})
}

type stubEmptyConfig struct{}

func (stubEmptyConfig) Apply(*world.EntityData) {}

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

func TestMountRestorePassengersRetriesAfterEmptyTick(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := mgl64.Vec3{0.5, 65, 0.5}
	var horseH, riderH *world.EntityHandle
	mustDo(t, w, func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Stone{}, nil)
		horse := tx.AddEntity(NewHorse(world.EntitySpawnOpts{Position: pos})).(*horse).Mount
		horseH = horse.H()
		b := horse.b()
		// First tick with no passenger present sets nextPassengerRestore = now + 20.
		b.Tick(horse.Ent, tx)
		if b.passengers[0] != nil {
			t.Fatalf("expected no passenger on first tick, got %v", b.passengers[0])
		}
		if b.nextPassengerRestore != tx.CurrentTick()+20 {
			t.Fatalf("nextPassengerRestore = %d, want %d", b.nextPassengerRestore, tx.CurrentTick()+20)
		}
		// A passenger loaded on a later tick is re-attached on the periodic retry.
		rider := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		rider.SetRiding(horse.H())
		riderH = rider.H()
	})
	mustDo(t, w, func(tx *world.Tx) {
		he, _ := horseH.Entity(tx)
		horse := he.(*horse).Mount
		b := horse.b()
		b.nextPassengerRestore = tx.CurrentTick()
		b.Tick(horse.Ent, tx)
		if b.passengers[0] != riderH {
			var found int
			var matched bool
			box := cube.Box(-2, 0, -2, 2, 3, 2).Translate(horse.Position())
			for r := range tx.EntitiesWithin(box) {
				found++
				if rr, ok := r.(Rider); ok && rr.Riding() == horse.H() {
					matched = true
				}
			}
			re, rok := riderH.Entity(tx)
			var rpos mgl64.Vec3
			var rride *world.EntityHandle
			if rok {
				rpos = re.Position()
				rride = re.(*Cow).Riding()
			}
			t.Fatalf("expected passenger %v to be restored on retry, got %v (found=%d matched=%v hpos=%v rpos=%v rok=%v rride=%v)", riderH, b.passengers[0], found, matched, horse.Position(), rpos, rok, rride)
		}
	})
}
