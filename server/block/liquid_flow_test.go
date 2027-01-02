package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

type hardenCaptureHandler struct {
	world.NopHandler
	positions []cube.Pos
}

func (h *hardenCaptureHandler) HandleLiquidHarden(_ *world.Context, pos cube.Pos, _, _, _ world.Block) {
	h.positions = append(h.positions, pos)
}

func TestWaterHardenChecksFlownIntoByAndReportsHardenedPos(t *testing.T) {
	t.Parallel()
	h := &hardenCaptureHandler{}
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	w.Handle(h)
	t.Cleanup(func() { _ = w.Close() })
	waterPos := cube.Pos{0, 64, 0}
	sideLavaPos := waterPos.Side(cube.FaceEast)
	topLavaPos := waterPos.Side(cube.FaceUp)
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(waterPos, Water{Depth: 8, Still: true}, nil)
		tx.SetBlock(topLavaPos, Lava{Depth: 8, Still: true}, nil)
		tx.SetBlock(sideLavaPos, Lava{Depth: 8, Still: true}, nil)
		if !(Water{Depth: 8, Still: true}).Harden(waterPos, tx, &sideLavaPos) {
			t.Fatal("sideways lava harden returned false")
		}
		// Lava above the water alone cannot turn it into stone.
		if _, isWater := tx.Block(waterPos).(Water); !isWater {
			t.Fatalf("waterPos became %T instead of staying Water", tx.Block(waterPos))
		}
		// The hardening event belongs to the adjacent lava source.
		if _, isObs := tx.Block(sideLavaPos).(Obsidian); !isObs {
			t.Fatalf("sideLavaPos became %T, want Obsidian", tx.Block(sideLavaPos))
		}
	})
	if len(h.positions) != 1 || h.positions[0] != sideLavaPos {
		t.Fatalf("HandleLiquidHarden positions = %v, want [%v]", h.positions, sideLavaPos)
	}
}

func TestWaterConversionGameruleAndFenceAndLavaAndHardenEventPos(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}
	r := rand.New(rand.NewPCG(1, 2))
	<-w.Exec(func(tx *world.Tx) {
		// Disabling source conversion overrides solid support.
		_ = tx.World().SetGameRule("water_source_conversion", false)
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetLiquid(pos.Side(cube.FaceNorth), Water{Depth: 8, Still: true})
		tx.SetLiquid(pos.Side(cube.FaceSouth), Water{Depth: 8, Still: true})
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() == 8 && !l.LiquidFalling() {
			t.Fatal("water converted to source with water_source_conversion=false")
		}
		// A fence cannot support source conversion.
		_ = tx.World().SetGameRule("water_source_conversion", true)
		tx.SetBlock(pos.Side(cube.FaceDown), WoodFence{Wood: OakWood()}, nil)
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() == 8 && !l.LiquidFalling() {
			t.Fatal("infinite water formed over fence")
		}
		// Lava cannot support source conversion.
		tx.SetBlock(pos.Side(cube.FaceDown), Lava{Depth: 8, Still: true}, nil)
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() == 8 && !l.LiquidFalling() {
			t.Fatal("infinite water formed over lava")
		}
		// Stone supports source conversion when the rule is enabled.
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() != 8 || l.LiquidFalling() {
			t.Fatalf("water did not convert over stone: %#v", l)
		}
	})
}

func TestLavaRandomTickIgnitesAboveFlammableBlock(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	lavaPos := cube.Pos{0, 64, 0}
	r := rand.New(rand.NewPCG(42, 99))

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(lavaPos, Lava{Depth: 8, Still: true}, nil)
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dz == 0 {
					continue
				}
				tx.SetBlock(cube.Pos{dx, 64, dz}, Planks{}, nil)
				tx.SetBlock(cube.Pos{dx, 65, dz}, Air{}, nil)
			}
		}
		for range 30 {
			Lava{Depth: 8, Still: true}.RandomTick(lavaPos, tx, r)
		}
		ignited := false
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dz == 0 {
					continue
				}
				if _, ok := tx.Block(cube.Pos{dx, 65, dz}).(Fire); ok {
					ignited = true
				}
				if _, ok := tx.Block(cube.Pos{dx, 64, dz}).(Planks); !ok {
					t.Fatalf("lava overwrote planks block at (%d,64,%d) with %T", dx, dz, tx.Block(cube.Pos{dx, 64, dz}))
				}
			}
		}
		if !ignited {
			t.Fatal("lava RandomTick did not ignite air above adjacent planks")
		}
	})
}

func TestWaterDrainSourceConversionAndHarden(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	r := rand.New(rand.NewPCG(1, 2))

	<-w.Exec(func(tx *world.Tx) {
		// Draining lowers the depth by one SpreadDecay step.
		drainPos := cube.Pos{0, 64, 0}
		tx.SetLiquid(drainPos, Water{Depth: 3, Still: true})
		tickLiquid(Water{Depth: 3, Still: true}, drainPos, tx)
		got, ok := tx.Liquid(drainPos)
		if !ok || got.LiquidDepth() != 2 {
			t.Fatalf("water depth 3 drained to %#v (ok=%v), want depth 2", got, ok)
		}

		// Any non-falling water below full depth can become a source.
		mid := cube.Pos{10, 64, 0}
		tx.SetBlock(mid.Side(cube.FaceDown), Stone{}, nil)
		tx.SetLiquid(mid.Side(cube.FaceWest), Water{Depth: 8, Still: true})
		tx.SetLiquid(mid.Side(cube.FaceEast), Water{Depth: 8, Still: true})
		tx.SetLiquid(mid, Water{Depth: 5, Still: true})
		Water{Depth: 5, Still: true}.ScheduledTick(mid, tx, r)
		gotMid, ok := tx.Liquid(mid)
		if !ok || gotMid.LiquidDepth() != 8 || gotMid.LiquidFalling() {
			t.Fatalf("depth 5 water between 2 sources became %#v, want source block", gotMid)
		}

		// Water.Harden turns lava source into Obsidian and flowing lava into Cobblestone.
		waterPos := cube.Pos{20, 64, 0}
		srcLavaPos := cube.Pos{21, 64, 0}
		flowLavaPos := cube.Pos{22, 64, 0}
		tx.SetBlock(waterPos, Water{Depth: 8, Still: true}, nil)
		tx.SetBlock(srcLavaPos, Lava{Depth: 8, Still: true}, nil)
		tx.SetBlock(flowLavaPos, Lava{Depth: 4, Still: true}, nil)
		Water{Depth: 8, Still: true}.Harden(waterPos, tx, &srcLavaPos)
		if got := tx.Block(srcLavaPos); got != (Obsidian{}) {
			t.Fatalf("water hardened lava source into %T, want Obsidian", got)
		}
		Water{Depth: 8, Still: true}.Harden(waterPos, tx, &flowLavaPos)
		if got := tx.Block(flowLavaPos); got != (Cobblestone{}) {
			t.Fatalf("water hardened flowing lava into %T, want Cobblestone", got)
		}
	})
}

func TestWaterSlopeSearchStepAndLimit(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)

	<-w.Exec(func(tx *world.Tx) {
		origin := cube.Pos{0, 64, 0}
		for x := -6; x <= 6; x++ {
			for z := -6; z <= 6; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, Stone{}, nil)
			}
		}
		tx.SetLiquid(origin, Water{Depth: 8, Still: true})
		// A drop five blocks away is outside the search radius.
		tx.SetBlock(cube.Pos{5, 63, 0}, Air{}, nil)
		if paths := calculateLiquidPaths(Water{Depth: 8, Still: true}, origin, tx, nil); len(paths) != 0 {
			t.Fatalf("slope search found path to hole at distance 5: %v", paths)
		}
		// A drop on the boundary is reachable.
		tx.SetBlock(cube.Pos{4, 63, 0}, Air{}, nil)
		paths := calculateLiquidPaths(Water{Depth: 8, Still: true}, origin, tx, nil)
		if len(paths) == 0 || len(paths[0]) != 4 {
			t.Fatalf("slope search to hole at distance 4 = %v, want path length 4", paths)
		}
	})
}
