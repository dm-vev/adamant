package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// BenchmarkBeeTick keeps the bee searching for flowers on its normal cooldown.
func BenchmarkBeeTick(b *testing.B) {
	inBeeAllayBenchWorld(b, func(tx *world.Tx, opts world.EntitySpawnOpts) {
		bee := tx.AddEntity(NewBee(opts)).(*Bee)
		ticks := benchmarkBeeAllayTicks(b, tx, bee)
		if bee.HasNectar() || bee.state().ticksWithoutNectar != ticks {
			b.Error("bee stopped searching for flowers")
		}
	})
}

// BenchmarkAllayTick keeps four pickable drops in reach. Different colours
// exercise item name comparisons without consuming the drops.
func BenchmarkAllayTick(b *testing.B) {
	inBeeAllayBenchWorld(b, func(tx *world.Tx, opts world.EntitySpawnOpts) {
		a := tx.AddEntity(NewAllay(opts)).(*allay)
		a.SetHeldItems(item.NewStack(item.Dye{Colour: item.ColourRed()}, 1), item.Stack{})
		for i := range 4 {
			drop := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: opts.Position, ID: uuid.UUID{2, byte(i)}},
				item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1))).(*Ent)
			drop.SetItemPickupDelay(0)
		}
		ticks := benchmarkBeeAllayTicks(b, tx, a)
		if !a.b().canPickUpLoot() || !a.b().inventory.Empty() || a.b().ai.tickCount != ticks {
			b.Error("allay stopped scanning items")
		}
	})
}

// Only the mob ticks. A one-block enclosure keeps the same blocks and drops
// in range while the goals, brain and movement run normally.
func inBeeAllayBenchWorld(b *testing.B, run func(*world.Tx, world.EntitySpawnOpts)) {
	world.DefaultBlockRegistry.Finalize()
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Seed:            14,
		Entities:        DefaultRegistry,
		Generator:       generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}}),
	}.New()
	b.Cleanup(func() { _ = w.Close() })
	w.SetTime(6000)
	w.StopTime()
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{8.5, float64(mobTickBenchGround), 8.5}
		cell := cube.PosFromVec3(pos)
		cell.Neighbours(func(p cube.Pos) { tx.SetBlock(p, block.Stone{}, nil) }, tx.Range())
		random := vanilla.NewXoroshiroRandom(14)
		run(tx, world.EntitySpawnOpts{Position: pos, ID: uuid.UUID{1}, EntityRandom: &random})
	})
}

func benchmarkBeeAllayTicks(b *testing.B, tx *world.Tx, mob world.TickerEntity) int {
	cell := cube.PosFromVec3(mob.Position())
	const warm = 120
	for i := range int64(warm) {
		mob.Tick(tx, i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		mob.Tick(tx, int64(warm+i))
	}
	b.StopTimer()
	if mob.H().Closed() || cube.PosFromVec3(mob.Position()) != cell {
		b.Error("mob left the enclosure")
	}
	return warm + b.N
}
