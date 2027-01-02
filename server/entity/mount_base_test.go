package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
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
