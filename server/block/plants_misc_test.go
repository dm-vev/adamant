package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPlantSeaGrassRequiresSourceAndSupport(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	w.Do(func(tx *world.Tx) {
		pos := cube.Pos{8, 64, 8}
		floor := pos.Side(cube.FaceDown)
		user := &placingUser{tx: tx}
		tx.SetBlock(floor, Stone{}, nil)
		for _, water := range []Water{{Depth: 4}, {Depth: 8, Falling: true}, {Depth: 8, Still: true}} {
			tx.SetBlock(pos, water, nil)
			before := tx.Block(pos)
			ctx := &item.UseContext{}
			placed := (SeaGrass{}).UseOnBlock(floor, cube.FaceUp, mgl64.Vec3{}, tx, user, ctx)
			if placed != isSourceWater(water) || !placed && (tx.Block(pos) != before || ctx.CountSub != 0) {
				t.Errorf("water %#v: placed=%v, block=%#v", water, placed, tx.Block(pos))
			}
		}
		tx.SetBlock(floor, nil, nil)
		SeaGrass{}.NeighbourUpdateTick(pos, floor, tx)
		if !isSourceWater(tx.Block(pos)) {
			t.Errorf("seagrass without floor left %#v, want water", tx.Block(pos))
		}
	})
}

func TestPlantTallSeaGrassBreakRestoresWater(t *testing.T) {
	t.Parallel()
	for _, breakTop := range []bool{false, true} {
		w := newMultifaceTestWorld(t)
		w.Do(func(tx *world.Tx) {
			bottom := cube.Pos{8, 64, 8}
			top := bottom.Side(cube.FaceUp)
			tx.SetBlock(bottom.Side(cube.FaceDown), Stone{}, nil)
			tx.SetBlock(bottom, Water{Depth: 8, Still: true}, nil)
			tx.SetBlock(bottom, SeaGrass{}, nil)
			if (SeaGrass{}).BoneMeal(bottom, tx) != item.BoneMealResultNone {
				t.Error("seagrass grew without water above it")
			}
			tx.SetBlock(top, Water{Depth: 8, Still: true}, nil)
			if (SeaGrass{}).BoneMeal(bottom, tx) != item.BoneMealResultSmall {
				t.Error("seagrass did not grow in water")
				return
			}
			broken, other := bottom, top
			if breakTop {
				broken, other = top, bottom
			}
			tx.SetBlock(broken, nil, nil)
			tx.Block(other).(SeaGrass).NeighbourUpdateTick(other, broken, tx)
			if !isSourceWater(tx.Block(bottom)) || !isSourceWater(tx.Block(top)) {
				t.Errorf("break top=%v: left %#v and %#v, want two water sources", breakTop, tx.Block(bottom), tx.Block(top))
			}
		})
	}
}

func TestPlantWildflowersStackingRequiresSoil(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	w.Do(func(tx *world.Tx) {
		pos := cube.Pos{8, 64, 8}
		floor := pos.Side(cube.FaceDown)
		flowers := Wildflowers{AdditionalCount: 6, Facing: cube.West}
		tx.SetBlock(pos, flowers, nil)
		user := &placingUser{tx: tx}
		stack := func() bool {
			return (Wildflowers{}).UseOnBlock(pos, cube.FaceUp, mgl64.Vec3{}, tx, user, &item.UseContext{})
		}
		if stack() || tx.Block(pos) != flowers {
			t.Error("stacked wildflowers without soil")
		}
		tx.SetBlock(floor, Dirt{}, nil)
		tx.SetBlock(pos, flowers, nil)
		if !stack() || stack() || tx.Block(pos) != (Wildflowers{AdditionalCount: 7, Facing: cube.West}) {
			t.Errorf("stacking failed to preserve facing or stop at eight: %#v", tx.Block(pos))
		}
	})
}

func TestPlantCactusFlowerStopsRandomGrowth(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	w.Do(func(tx *world.Tx) {
		pos := cube.Pos{8, 64, 8}
		c := Cactus{Age: 15}
		tx.SetBlock(pos.Side(cube.FaceDown), Sand{}, nil)
		tx.SetBlock(pos, c, nil)
		if !(CactusFlower{}).UseOnBlock(pos, cube.FaceUp, mgl64.Vec3{}, tx, &placingUser{tx: tx}, &item.UseContext{}) {
			t.Error("could not place flower on mature cactus")
		}
		c.RandomTick(pos, tx, rand.New(rand.NewPCG(1, 2)))
		if tx.Block(pos.Side(cube.FaceUp)) != (CactusFlower{}) || tx.Block(pos) != (Cactus{}) {
			t.Error("mature cactus failed to reset or replaced its flower")
		}
	})
}

func TestPlantHangingMossExtendsAtTip(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	w.Do(func(tx *world.Tx) {
		top := cube.Pos{8, 64, 8}
		tip := top.Side(cube.FaceDown)
		tx.SetBlock(top.Side(cube.FaceUp), Stone{}, nil)
		tx.SetBlock(top, PaleHangingMoss{Tip: true}, nil)
		user := &placingUser{tx: tx}
		use := func() bool {
			return (PaleHangingMoss{}).UseOnBlock(top, cube.FaceDown, mgl64.Vec3{}, tx, user, &item.UseContext{})
		}
		if !use() || tx.Block(tip) != (PaleHangingMoss{Tip: true}) {
			t.Error("placing on a hanging tip did not extend the strand")
			return
		}
		tx.Block(top).(PaleHangingMoss).NeighbourUpdateTick(top, tip, tx)
		if tx.Block(top) != (PaleHangingMoss{}) || use() {
			t.Error("existing strand was replaced")
		}
		tx.SetBlock(tip.Side(cube.FaceDown), Stone{}, nil)
		if (PaleHangingMoss{}).BoneMeal(top, tx) != item.BoneMealResultNone {
			t.Error("bone meal grew through a solid block")
		}
	})
}
