package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestMountTickSelf(t *testing.T) {
	b := defaultMountConfig(mountHorse).New().base()
	e := &Ent{}
	first := b.tickSelf(e)
	mob := b.ai.Mob(e, first)
	if next := b.tickSelf(e); next != first || b.ai.Mob(e, next) != mob {
		t.Fatal("a second tick of the same Ent lost its mount or mob")
	}

	// The same behaviour may be opened on a new Ent. The old wrapper
	// must stay bound to the original Ent.
	reopened := &Ent{}
	if next := b.tickSelf(reopened); next.Ent != reopened || first.Ent != e {
		t.Fatal("reopening a mount mixed the two entity views")
	}

	// A caller may have populated MobAI with the concrete species first.
	other := defaultMountConfig(mountHorse).New().base()
	species := &horse{Mount: &Mount{Ent: e}}
	other.ai.Mob(e, species)
	if next := other.tickSelf(e); next.Ent != e || other.ai.mob.Self != species {
		t.Fatal("ticking a mount replaced the cached species")
	}
}

// BenchmarkHorseTick runs the full tick of a stationary horse with its AI
// active. Keep the horse on the loaded grass and warm up its goals first.
func BenchmarkHorseTick(b *testing.B) {
	world.DefaultBlockRegistry.Finalize()
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Entities:        DefaultRegistry,
		Generator:       generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}}),
	}.New()
	b.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{.5, float64(mobTickBenchGround), .5}
		loader := world.NewLoader(3, w, world.NopViewer{})
		defer loader.Close(tx)
		loader.Move(tx, pos)
		loader.Load(tx, 49)
		random := vanilla.NewXoroshiroRandom(16)
		h := tx.AddEntity(NewHorse(world.EntitySpawnOpts{Position: pos, ID: uuid.UUID{1}, EntityRandom: &random})).(*horse)
		h.SetSpeed(0)
		const warm = 100
		for tick := range int64(warm) {
			h.Tick(tx, tick)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for tick := range b.N {
			h.Tick(tx, int64(warm+tick))
		}
		b.StopTimer()
		if h.H().Closed() || h.b().ai.tickCount != warm+b.N || h.Position() != pos {
			b.Errorf("horse left the steady state at %v after %d ticks", h.Position(), h.b().ai.tickCount)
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

func TestMountDismountsDeadPassenger(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		h := tx.AddEntity(NewHorse(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*horse)
		rider := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Villager)
		if !h.Mount.Mount(tx, rider) {
			t.Fatal("failed to mount villager on horse")
		}
		rider.behaviour().health.AddHealth(-rider.MaxHealth())
		if !rider.Dead() {
			t.Fatal("expected rider to be dead")
		}
		h.b().updatePassengers(h.Ent, tx)
		if h.b().passengers[0] != nil {
			t.Fatal("mount did not clear dead passenger slot")
		}
		if rider.Riding() != nil {
			t.Fatal("dead passenger still holds Riding handle")
		}
	})
}

func TestHappyGhastDismountsOnDeathAndDeadRider(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	v := &entityEventViewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		loader.Move(tx, pos)
		loader.Load(tx, 9)

		ghast := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(entityHappyGhastType, happyGhastConfig{harness: true, harnessName: "minecraft:white_harness"})).(*HappyGhast)
		rider := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if !ghast.Mount(tx, rider) {
			t.Fatal("failed to mount cow on harnessed happy ghast")
		}
		if rider.Riding() != ghast.H() {
			t.Fatal("rider not linked to happy ghast after Mount")
		}
		// Kill rider; updateRiders should dismount it.
		rider.behaviour().health.AddHealth(-rider.MaxHealth())
		ghast.state().updateRiders(ghast.Ent, tx)
		if rider.Riding() != nil {
			t.Fatal("dead rider was not dismounted by updateRiders")
		}

		// Remount a living rider, then kill ghast; DismountAll should run with LinkRider unlink for slot 0.
		rider2 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if !ghast.Mount(tx, rider2) {
			t.Fatal("failed to mount second cow")
		}
		v.links = nil
		ghast.Hurt(100, VoidDamageSource{})
		if rider2.Riding() != nil {
			t.Fatal("happy ghast death did not dismount rider")
		}
		sawUnlinkRider := false
		for _, ev := range v.links {
			if ev.vehicle == ghast.H() && ev.rider == rider2.H() && !ev.on && ev.linkType == LinkRider {
				sawUnlinkRider = true
			}
		}
		if !sawUnlinkRider {
			t.Fatalf("expected LinkRider unlink for slot 0 on death, got %+v", v.links)
		}
		// Dead ghast rejects Mount and Interact.
		rider3 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if ghast.Mount(tx, rider3) {
			t.Fatal("dead happy ghast accepted Mount")
		}
	})
}
