package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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
		// Drain steps down by SpreadDecay (1) instead of jumping down by 2.
		drainPos := cube.Pos{0, 64, 0}
		tx.SetLiquid(drainPos, Water{Depth: 3, Still: true})
		tickLiquid(Water{Depth: 3, Still: true}, drainPos, tx)
		got, ok := tx.Liquid(drainPos)
		if !ok || got.LiquidDepth() != 2 {
			t.Fatalf("water depth 3 drained to %#v (ok=%v), want depth 2", got, ok)
		}

		// Infinite source conversion works for any non-falling water with Depth < 8 (not just 7).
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
		// Carve a hole at distance 5 east (beyond limit 4): should return no paths.
		tx.SetBlock(cube.Pos{5, 63, 0}, Air{}, nil)
		if paths := calculateLiquidPaths(Water{Depth: 8, Still: true}, origin, tx, nil); len(paths) != 0 {
			t.Fatalf("slope search found path to hole at distance 5: %v", paths)
		}
		// Carve a hole at distance 4 east (at limit 4): should find path of length 4.
		tx.SetBlock(cube.Pos{4, 63, 0}, Air{}, nil)
		paths := calculateLiquidPaths(Water{Depth: 8, Still: true}, origin, tx, nil)
		if len(paths) == 0 || len(paths[0]) != 4 {
			t.Fatalf("slope search to hole at distance 4 = %v, want path length 4", paths)
		}
	})
}

func TestSnowBrickWallUsesBaseToolInfo(t *testing.T) {
	t.Parallel()
	wall := Wall{Block: SnowBricks{}}
	info := wall.BreakInfo()
	if !info.Harvestable(item.ToolNone{}) {
		t.Fatal("snow_brick_wall should be harvestable by hand")
	}
	if info.Effective(item.Pickaxe{Tier: item.ToolTierDiamond}) {
		t.Fatal("snow_brick_wall should not be pickaxe-effective")
	}
	if !info.Effective(item.Shovel{Tier: item.ToolTierDiamond}) {
		t.Fatal("snow_brick_wall should be shovel-effective")
	}
}

func TestCopperChestPairing(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	user := &pistonTestUser{rot: cube.Rotation{0, 0}}

	<-w.Exec(func(tx *world.Tx) {
		p1 := cube.Pos{0, 64, 0}
		p2 := p1.Side(user.Rotation().Direction().Opposite().RotateRight().Face())
		tx.SetBlock(p1.Side(cube.FaceDown), Stone{}, nil)
		tx.SetBlock(p2.Side(cube.FaceDown), Stone{}, nil)

		c1 := NewCopperChest()
		c1.UseOnBlock(p1.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, user, &item.UseContext{})
		if _, ok := tx.Block(p1).(CopperChest); !ok {
			t.Fatalf("failed to place first copper chest, got %T", tx.Block(p1))
		}
		c2 := NewCopperChest()
		c2.UseOnBlock(p2.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, user, &item.UseContext{})
		if _, ok := tx.Block(p2).(CopperChest); !ok {
			t.Fatalf("failed to place second copper chest, got %T", tx.Block(p2))
		}
		b1 := tx.Block(p1).(CopperChest)
		b2 := tx.Block(p2).(CopperChest)
		if !b1.Paired() || !b2.Paired() {
			t.Fatalf("copper chests did not pair: b1.Paired=%v b2.Paired=%v", b1.Paired(), b2.Paired())
		}
		if inv := b1.Inventory(tx, p1); inv.Size() != 54 {
			t.Fatalf("paired copper chest inventory size = %d, want 54", inv.Size())
		}
	})
}
