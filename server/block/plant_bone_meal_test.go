package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestBambooGrowthConsumesOneItemAndRespectsCeiling(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos.Side(cube.FaceDown), block.Grass{}, nil)
		tx.SetBlock(pos, block.Bamboo{}, nil)
		var ctx item.UseContext
		if !(block.Bamboo{}).UseOnBlock(pos, cube.FaceUp, mgl64.Vec3{}, tx, nil, &ctx) {
			t.Fatal("expected UseOnBlock on bamboo to grow")
		}
		if ctx.CountSub != 1 {
			t.Fatalf("UseOnBlock CountSub = %d, want 1", ctx.CountSub)
		}

		// Bone meal growth must stop at the stone ceiling.
		ceiling := pos.Add(cube.Pos{0, 3, 0})
		tx.SetBlock(ceiling, block.Stone{}, nil)
		for range 10 {
			(block.Bamboo{}).BoneMeal(pos, tx)
		}
		if _, ok := tx.Block(ceiling).(block.Stone); !ok {
			t.Fatalf("bamboo growth destroyed ceiling block: %T", tx.Block(ceiling))
		}
	})
}

func TestDoubleFlowerBoneMealDropsCleanItem(t *testing.T) {
	var dropped []item.Stack
	cfg := entity.DefaultRegistry.Config()
	origItem := cfg.Item
	cfg.Item = func(opts world.EntitySpawnOpts, it any) *world.EntityHandle {
		if s, ok := it.(item.Stack); ok {
			dropped = append(dropped, s)
		}
		return origItem(opts, it)
	}
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Entities:        cfg.New(entity.DefaultRegistry.Types()),
	}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		upper := block.DoubleFlower{Type: block.Peony(), UpperPart: true}
		upper.BoneMeal(pos, tx)
		if len(dropped) != 1 {
			t.Fatalf("got %d dropped items, want 1", len(dropped))
		}
		if df, ok := dropped[0].Item().(block.DoubleFlower); !ok || df.UpperPart || df.Type != block.Peony() {
			t.Fatalf("bone meal dropped %#v, want clean peony", dropped[0].Item())
		}
	})
}
