package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestHazardConsumesItems(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		block  world.Block
		liquid world.Liquid
		want   bool
	}{
		{name: "fire block", block: block.Fire{}, want: true},
		{name: "lava block", block: block.Lava{}, want: true},
		{name: "lava liquid", liquid: block.Lava{Depth: 8}, want: true},
		{name: "air", block: block.Air{}, want: false},
		{name: "water", liquid: block.Water{Depth: 8}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hazardConsumesItems(tt.block, tt.liquid); got != tt.want {
				t.Fatalf("hazardConsumesItems(%T, %T) = %v, want %v", tt.block, tt.liquid, got, tt.want)
			}
		})
	}
}

func TestFireproofItemsSurviveFireAndLava(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		firePos := cube.Pos{0, 65, 0}
		lavaPos := cube.Pos{4, 65, 0}
		tx.SetBlock(firePos, block.Fire{}, nil)
		tx.SetLiquid(lavaPos, block.Lava{Still: true, Depth: 8})

		ingot := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: firePos.Vec3Middle()}, item.NewStack(item.NetheriteIngot{}, 1))).(*Ent)
		if ingot.Behaviour().(*ItemBehaviour).burnsInHazard(ingot, tx, firePos, lavaPos) {
			t.Fatal("netherite ingot burned in fire/lava")
		}
		if ingot.H().Closed() {
			t.Fatal("netherite ingot entity was closed by fire/lava")
		}

		debris := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: lavaPos.Vec3Middle()}, item.NewStack(block.AncientDebris{}, 1))).(*Ent)
		if debris.Behaviour().(*ItemBehaviour).burnsInHazard(debris, tx, firePos, lavaPos) {
			t.Fatal("ancient debris burned in fire/lava")
		}
		if debris.H().Closed() {
			t.Fatal("ancient debris entity was closed by fire/lava")
		}

		diamond := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: firePos.Vec3Middle()}, item.NewStack(item.Diamond{}, 1))).(*Ent)
		if !diamond.Behaviour().(*ItemBehaviour).burnsInHazard(diamond, tx, firePos) {
			t.Fatal("non-fireproof diamond did not burn in fire")
		}
	})
}

type rejectCollector struct {
	world.Entity
	calls int
}

func (c *rejectCollector) Collect(item.Stack) (int, bool) {
	c.calls++
	return 0, false
}

type acceptCollector struct {
	world.Entity
	got int
}

func (c *acceptCollector) Collect(s item.Stack) (int, bool) {
	c.got += s.Count()
	return s.Count(), true
}

func TestItemCollectReturnsTrueOnlyWhenConsumed(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		it := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, item.NewStack(block.Stone{}, 4))).(*Ent)
		ib := it.Behaviour().(*ItemBehaviour)
		rej := &rejectCollector{Entity: it}
		if ib.collect(it, rej, tx) {
			t.Fatal("collect returned true when collector rejected item")
		}
		if it.H().Closed() {
			t.Fatal("item closed when collector rejected it")
		}
		acc := &acceptCollector{Entity: it}
		if !ib.collect(it, acc, tx) {
			t.Fatal("collect returned false when item was fully consumed")
		}
		if !it.H().Closed() || acc.got != 4 {
			t.Fatalf("expected item closed and 4 collected, closed=%v got=%d", it.H().Closed(), acc.got)
		}
	})
}
