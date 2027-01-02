package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestZombieVillagerCureAndNoDrowning(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		zv := tx.AddEntity(NewZombieVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*ZombieVillager)
		s := zv.state()
		s.villagerType = "desert"
		s.profession = "farmer"
		s.villagerLevel = 2
		s.offers = []MerchantOffer{{Input: item.NewStack(item.Emerald{}, 1), Output: item.NewStack(item.Bread{}, 6)}}
		zv.finishCure(tx)
		var found *Villager
		for e := range tx.Entities() {
			if v, ok := e.(*Villager); ok {
				found = v
				break
			}
		}
		if found == nil {
			t.Fatal("expected cured zombie villager to spawn a Villager")
		}
		vb := found.Behaviour().(*villagerBehaviour)
		if !vb.finalized {
			t.Fatal("expected cured villager finalized=true to preserve biome variant")
		}
		if !vb.offersGenerated {
			t.Fatal("expected cured villager offersGenerated=true to prevent duplicate trades")
		}
		if vb.villagerType != "desert" || len(vb.offers) != 1 {
			t.Fatalf("unexpected cured villager state: type=%q offers=%d", vb.villagerType, len(vb.offers))
		}

		// Zombie villagers do not convert to drowned underwater.
		tx.SetLiquid(cube.Pos{5, 65, 0}, block.Water{Still: true, Depth: 8})
		tx.SetLiquid(cube.Pos{5, 66, 0}, block.Water{Still: true, Depth: 8})
		zv2 := tx.AddEntity(NewZombieVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 0.5}})).(*ZombieVillager)
		zv2.state().ai.started = true
		zv2.state().drownedConverting = true
		zv2.state().conversionTime = 1
		zv2.state().Tick(zv2.Ent, tx)
		if zv2.H().Closed() {
			t.Fatal("zombie villager converted into drowned underwater")
		}
	})
}

func TestPiglinAndBruteZombifyInEnd(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, Dim: world.End}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		p := tx.AddEntity(NewPiglin(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Piglin)
		p.data.Data.(*piglinState).conversion = 300
		p.Tick(tx, 1)
		if !p.H().Closed() {
			t.Fatal("piglin did not zombify in The End")
		}

		b := tx.AddEntity(NewPiglinBrute(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, 65, 0.5}})).(*PiglinBrute)
		b.data.Data.(*piglinState).conversion = 300
		b.Tick(tx, 1)
		if !b.H().Closed() {
			t.Fatal("piglin brute did not zombify in The End")
		}
	})
}

func TestHoglinConvertsInEnd(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, Dim: world.End}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		h := tx.AddEntity(NewHoglin(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*hoglin)
		s := h.beast()
		m := &Mob{Ent: h.Ent, AI: &s.ai, Self: h}
		if !s.converting(m) {
			t.Fatal("expected hoglin in the End to report converting=true")
		}
	})
}
