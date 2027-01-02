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
