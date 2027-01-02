package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// newDropTestWorld returns a world in which broken blocks drop test items.
func newDropTestWorld(t *testing.T) *world.World {
	typ := dispenserTestEntityType{}
	entities := world.EntityRegistryConfig{Item: func(opts world.EntitySpawnOpts, _ any) *world.EntityHandle {
		return opts.New(typ, dispenserTestEntityConfig{})
	}}.New([]world.EntityType{typ})
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entities}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestBushesPlaceOnlyOnVegetationSoil(t *testing.T) {
	t.Parallel()
	plants := []world.Block{Bush{}, FireflyBush{}, RedShrub{}}
	soils := []struct {
		soil world.Block
		ok   bool
	}{{Grass{}, true}, {Dirt{}, true}, {Podzol{}, true}, {MossBlock{}, true}, {Mud{}, true}, {Stone{}, false}, {Sand{}, false}}
	for _, plant := range plants {
		for _, s := range soils {
			w := newMultifaceTestWorld(t)
			var got world.Block
			<-w.Exec(func(tx *world.Tx) {
				tx.SetBlock(cube.Pos{0, 0, 0}, s.soil, nil)
				ctx := &item.UseContext{}
				plant.(item.UsableOnBlock).UseOnBlock(cube.Pos{0, 0, 0}, cube.FaceUp, mgl64.Vec3{}, tx, &pistonTestUser{}, ctx)
				got = tx.Block(cube.Pos{0, 1, 0})
			})
			if placed := got == plant; placed != s.ok {
				t.Errorf("%T on %T: placed %v, want %v", plant, s.soil, placed, s.ok)
			}
		}
	}
}

func TestRedShrubBreaksWithoutSoil(t *testing.T) {
	t.Parallel()
	w := newDropTestWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 0, 0}, Grass{}, nil)
		tx.SetBlock(cube.Pos{0, 1, 0}, RedShrub{}, nil)
		tx.SetBlock(cube.Pos{0, 0, 0}, Stone{}, nil)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		if b := tx.Block(cube.Pos{0, 1, 0}); b != (Air{}) {
			t.Fatalf("shrub on stone stayed as %#v", b)
		}
	})
}

func TestBushBoneMealSpreadsToFreeNeighbourOnSoil(t *testing.T) {
	t.Parallel()
	for _, plant := range []world.Block{Bush{}, FireflyBush{}, RedShrub{}} {
		w := newMultifaceTestWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			centre := cube.Pos{0, 1, 0}
			tx.SetBlock(centre.Side(cube.FaceDown), Grass{}, nil)
			tx.SetBlock(centre, plant, nil)
			// Only the east neighbour is free and above soil: the west one
			// is blocked, and the others float over air.
			tx.SetBlock(cube.Pos{1, 0, 0}, Grass{}, nil)
			tx.SetBlock(cube.Pos{-1, 0, 0}, Grass{}, nil)
			tx.SetBlock(cube.Pos{-1, 1, 0}, Stone{}, nil)

			bm := plant.(item.BoneMealAffected)
			if got := bm.BoneMeal(centre, tx); got == item.BoneMealResultNone {
				t.Fatalf("%T: bone meal had no effect", plant)
			}
			if b := tx.Block(cube.Pos{1, 1, 0}); b != plant {
				t.Fatalf("%T: east neighbour is %#v, want the plant", plant, b)
			}
			if got := bm.BoneMeal(centre, tx); got != item.BoneMealResultNone {
				t.Fatalf("%T: bone meal spread without a free neighbour on soil", plant)
			}
		})
	}
}

func TestChorusFlowerProjectileHitRespectsBlockDrops(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)
	arrowType := buttonNativeProjectileType{id: "minecraft:arrow", box: cube.Box(0, 0, 0, 0.25, 0.25, 0.25)}
	var arrow world.Entity
	<-w.Exec(func(tx *world.Tx) {
		h := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}}.New(arrowType, buttonNativeProjectileConfig{})
		tx.AddEntity(h)
		arrow, _ = h.Entity(tx)

		pos := cube.Pos{0, 65, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), EndStone{}, nil)
		tx.SetBlock(pos, ChorusFlower{Age: 3}, nil)
		(ChorusFlower{Age: 3}).ProjectileHit(pos, tx, arrow, cube.FaceNorth)
		if _, air := tx.Block(pos).(Air); !air {
			t.Fatalf("ChorusFlower remained after ProjectileHit: %#v", tx.Block(pos))
		}
		if len(dropped) != 1 || dropped[0].Item() != (ChorusFlower{}) || dropped[0].Count() != 1 {
			t.Fatalf("ChorusFlower ProjectileHit dropped %#v, want 1x ChorusFlower{}", dropped)
		}
	})

	if err := w.SetGameRule("block_drops", false); err != nil {
		t.Fatal(err)
	}
	<-w.Exec(func(tx *world.Tx) {
		dropped = nil
		pos := cube.Pos{2, 65, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), EndStone{}, nil)
		tx.SetBlock(pos, ChorusFlower{Age: 1}, nil)
		(ChorusFlower{Age: 1}).ProjectileHit(pos, tx, arrow, cube.FaceNorth)
		if _, air := tx.Block(pos).(Air); !air {
			t.Fatalf("ChorusFlower remained after ProjectileHit (block_drops=false): %#v", tx.Block(pos))
		}
		if len(dropped) != 0 {
			t.Fatalf("ChorusFlower ProjectileHit with block_drops=false dropped %#v", dropped)
		}
	})
}

func TestFarmlandTurtleEggAndVegetationState(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)
	r := rand.New(rand.NewPCG(1, 2))

	// Non-positive growth speeds prevent growth.
	if cropGrowthRoll(r, 0) || cropGrowthRoll(r, -2) {
		t.Fatal("cropGrowthRoll returned true for speed <= 0")
	}

	// Underwater torches and hanging moss discard placement state on drop.
	if d := (UnderwaterTorch{Facing: cube.FaceNorth}).BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (UnderwaterTorch{}) {
		t.Fatalf("UnderwaterTorch drops = %#v, want UnderwaterTorch{}", d)
	}
	if d := (PaleHangingMoss{Tip: true}).BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (PaleHangingMoss{}) {
		t.Fatalf("PaleHangingMoss drops = %#v, want PaleHangingMoss{}", d)
	}

	<-w.Exec(func(tx *world.Tx) {
		u := &placementTestUser{tx: tx}

		// Torchflowers and pitcher crops keep dry farmland from reverting to dirt.
		for i, above := range []world.Block{TorchflowerCrop{}, PitcherCrop{}, Air{}} {
			pos := cube.Pos{i * 12, 64, 0}
			tx.SetBlock(pos, Farmland{Hydration: 0}, nil)
			tx.SetBlock(pos.Side(cube.FaceUp), above, nil)
			(Farmland{Hydration: 0}).RandomTick(pos, tx, r)
			got := tx.Block(pos)
			if i < 2 {
				if _, ok := got.(Farmland); !ok {
					t.Fatalf("Farmland under %T turned into %#v", above, got)
				}
			} else {
				if _, ok := got.(Dirt); !ok {
					t.Fatalf("Farmland under Air became %#v, want Dirt", got)
				}
			}
		}

		// Turtle eggs start unhatched and stack up to four.
		sand := cube.Pos{0, 64, 10}
		eggPos := sand.Side(cube.FaceUp)
		tx.SetBlock(sand, Sand{}, nil)
		dirtyEgg := TurtleEgg{Eggs: 3, Hatch: 2}
		if !dirtyEgg.UseOnBlock(sand, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("TurtleEgg fresh placement failed")
		}
		if got := tx.Block(eggPos); got != (TurtleEgg{Eggs: 1, Hatch: 0}) {
			t.Fatalf("fresh TurtleEgg = %#v, want Eggs=1 Hatch=0", got)
		}
		for want := uint8(2); want <= 4; want++ {
			if !dirtyEgg.UseOnBlock(eggPos, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
				t.Fatalf("TurtleEgg stack to %d failed", want)
			}
			if got := tx.Block(eggPos); got != (TurtleEgg{Eggs: want, Hatch: 0}) {
				t.Fatalf("stacked TurtleEgg = %#v, want Eggs=%d Hatch=0", got, want)
			}
		}
		if dirtyEgg.UseOnBlock(eggPos, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("TurtleEgg allowed stacking beyond 4")
		}

		// A cactus flower breaks when it loses support.
		cfBase := cube.Pos{5, 64, 10}
		cfPos := cfBase.Side(cube.FaceUp)
		tx.SetBlock(cfBase, Cactus{}, nil)
		tx.SetBlock(cfPos, CactusFlower{}, nil)
		(CactusFlower{}).NeighbourUpdateTick(cfPos, cfBase, tx)
		if tx.Block(cfPos) != (CactusFlower{}) {
			t.Fatalf("CactusFlower broke on Cactus: %#v", tx.Block(cfPos))
		}
		tx.SetBlock(cfBase, nil, &world.SetOpts{DisableBlockUpdates: true})
		dropped = nil
		(CactusFlower{}).NeighbourUpdateTick(cfPos, cfBase, tx)
		if _, air := tx.Block(cfPos).(Air); !air {
			t.Fatalf("CactusFlower survived without support: %#v", tx.Block(cfPos))
		}
		if len(dropped) != 1 || dropped[0].Item() != (CactusFlower{}) {
			t.Fatalf("CactusFlower break dropped %#v, want 1x CactusFlower{}", dropped)
		}

		// Fresh placement starts with one sea pickle.
		spBase := cube.Pos{10, 64, 10}
		spPos := spBase.Side(cube.FaceUp)
		tx.SetBlock(spBase, Stone{}, nil)
		tx.SetBlock(spPos, Water{Depth: 8, Still: true}, nil)
		if !(SeaPickle{AdditionalCount: 3}).UseOnBlock(spBase, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("SeaPickle placement failed")
		}
		if got := tx.Block(spPos); got != (SeaPickle{AdditionalCount: 0, Dead: false}) {
			t.Fatalf("placed SeaPickle = %#v, want AdditionalCount=0 Dead=false", got)
		}
	})
}
