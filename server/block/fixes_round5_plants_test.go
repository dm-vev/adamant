package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func newRound5DropTestWorld(t *testing.T) (*world.World, *[]item.Stack) {
	t.Helper()
	var dropped []item.Stack
	typ := dispenserTestEntityType{}
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Entities: world.EntityRegistryConfig{
			Item: func(opts world.EntitySpawnOpts, it any) *world.EntityHandle {
				if s, ok := it.(item.Stack); ok {
					dropped = append(dropped, s)
				}
				return opts.New(typ, dispenserTestEntityConfig{})
			},
		}.New([]world.EntityType{typ}),
	}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w, &dropped
}

func TestFixesRound5PlantsCropZeroDropsAndReset(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)

	// Verify BreakInfo drops are zero-state items for every crop/growth variant.
	for _, tc := range []struct {
		name string
		blk  Breakable
		want world.Item
	}{
		{"wheat_immature", WheatSeeds{crop: crop{Growth: 4}}, WheatSeeds{}},
		{"beetroot_immature", BeetrootSeeds{crop: crop{Growth: 3}}, BeetrootSeeds{}},
		{"carrot_immature", Carrot{crop: crop{Growth: 5}}, Carrot{}},
		{"carrot_mature", Carrot{crop: crop{Growth: 7}}, Carrot{}},
		{"potato_immature", Potato{crop: crop{Growth: 5}}, Potato{}},
		{"potato_mature", Potato{crop: crop{Growth: 7}}, Potato{}},
		{"cocoa_immature", CocoaBean{Age: 1, Facing: cube.East}, CocoaBean{}},
		{"cocoa_mature", CocoaBean{Age: 2, Facing: cube.West}, CocoaBean{}},
		{"nether_wart_immature", NetherWart{Age: 2}, NetherWart{}},
		{"nether_wart_mature", NetherWart{Age: 3}, NetherWart{}},
		{"melon_seeds", MelonSeeds{crop: crop{Growth: 7}, Direction: cube.FaceEast}, MelonSeeds{}},
		{"pumpkin_seeds", PumpkinSeeds{crop: crop{Growth: 7}, Direction: cube.FaceNorth}, PumpkinSeeds{}},
	} {
		drops := tc.blk.BreakInfo().Drops(item.ToolNone{}, nil)
		if len(drops) == 0 {
			t.Fatalf("%s: expected non-empty drops", tc.name)
		}
		found := false
		for _, d := range drops {
			if d.Item() == tc.want {
				found = true
			}
			// Ensure no dirty crop/seed state leaks in any drop.
			if _, ok := d.Item().(item.PoisonousPotato); ok {
				continue
			}
			if d.Item() != tc.want {
				t.Fatalf("%s: drop item = %#v, want zero-state %#v", tc.name, d.Item(), tc.want)
			}
		}
		if !found {
			t.Fatalf("%s: did not drop %#v (got %#v)", tc.name, tc.want, drops)
		}
	}

	// Wheat/beetroot mature drops: seed must be zero-state when present.
	for _, b := range []struct {
		blk  Breakable
		seed world.Item
		crop world.Item
	}{
		{WheatSeeds{crop: crop{Growth: 7}}, WheatSeeds{}, item.Wheat{}},
		{BeetrootSeeds{crop: crop{Growth: 7}}, BeetrootSeeds{}, item.Beetroot{}},
	} {
		for range 32 {
			for _, d := range b.blk.BreakInfo().Drops(item.ToolNone{}, nil) {
				if d.Item() != b.seed && d.Item() != b.crop {
					t.Fatalf("%T mature drop = %#v, want %#v or %#v", b.blk, d.Item(), b.seed, b.crop)
				}
			}
		}
	}

	// Verify UseOnBlock resets Growth/Age/Direction.
	<-w.Exec(func(tx *world.Tx) {
		u := &round4Placer{tx: tx}
		farm := cube.Pos{0, 64, 0}
		above := farm.Side(cube.FaceUp)
		tx.SetBlock(farm, Farmland{Hydration: 7}, nil)

		farmlandCrops := []struct {
			name string
			it   item.UsableOnBlock
			want world.Block
		}{
			{"wheat", WheatSeeds{crop: crop{Growth: 7}}, WheatSeeds{}},
			{"beetroot", BeetrootSeeds{crop: crop{Growth: 7}}, BeetrootSeeds{}},
			{"carrot", Carrot{crop: crop{Growth: 7}}, Carrot{}},
			{"potato", Potato{crop: crop{Growth: 7}}, Potato{}},
			{"melon", MelonSeeds{crop: crop{Growth: 7}, Direction: cube.FaceEast}, MelonSeeds{Direction: cube.FaceDown}},
			{"pumpkin", PumpkinSeeds{crop: crop{Growth: 7}, Direction: cube.FaceNorth}, PumpkinSeeds{Direction: cube.FaceDown}},
		}
		for _, tc := range farmlandCrops {
			tx.SetBlock(above, nil, &world.SetOpts{DisableBlockUpdates: true})
			ctx := &item.UseContext{}
			if !tc.it.UseOnBlock(farm, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
				t.Fatalf("%s: UseOnBlock failed", tc.name)
			}
			if got := tx.Block(above); got != tc.want {
				t.Fatalf("%s: placed %#v, want %#v", tc.name, got, tc.want)
			}
		}

		// CocoaBean resets Age on placement.
		logPos := cube.Pos{5, 64, 0}
		tx.SetBlock(logPos, Log{Wood: JungleWood()}, nil)
		ctx := &item.UseContext{}
		if !(CocoaBean{Age: 2, Facing: cube.West}).UseOnBlock(logPos, cube.FaceEast, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("cocoa: UseOnBlock failed")
		}
		if got, ok := tx.Block(logPos.Side(cube.FaceEast)).(CocoaBean); !ok || got.Age != 0 || got.Facing != cube.West {
			t.Fatalf("cocoa: placed %#v, want Age=0 Facing=West", tx.Block(logPos.Side(cube.FaceEast)))
		}

		// NetherWart resets Age on placement.
		soulPos := cube.Pos{10, 64, 0}
		tx.SetBlock(soulPos, SoulSand{}, nil)
		ctx = &item.UseContext{}
		if !(NetherWart{Age: 3}).UseOnBlock(soulPos, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("nether_wart: UseOnBlock failed")
		}
		if got := tx.Block(soulPos.Side(cube.FaceUp)); got != (NetherWart{}) {
			t.Fatalf("nether_wart: placed %#v, want NetherWart{}", got)
		}
	})
}

func TestFixesRound5PlantsCactusAndSugarCane(t *testing.T) {
	t.Parallel()
	if d := (Cactus{Age: 11}).BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (Cactus{}) {
		t.Fatalf("Cactus dirty drops = %#v, want Cactus{}", d)
	}
	if d := (SugarCane{Age: 13}).BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (SugarCane{}) {
		t.Fatalf("SugarCane dirty drops = %#v, want SugarCane{}", d)
	}

	w := newMultifaceTestWorld(t)
	r := rand.New(rand.NewPCG(1, 2))
	<-w.Exec(func(tx *world.Tx) {
		u := &round4Placer{tx: tx}

		// Cactus: dirty stack resets Age = 0.
		sand := cube.Pos{0, 64, 0}
		tx.SetBlock(sand, Sand{}, nil)
		if !(Cactus{Age: 12}).UseOnBlock(sand, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Cactus UseOnBlock failed")
		}
		if got := tx.Block(sand.Side(cube.FaceUp)); got != (Cactus{}) {
			t.Fatalf("placed Cactus = %#v, want Age=0", got)
		}

		// Cactus grows 1 -> 2 -> 3 and stops at 3.
		c1 := sand.Side(cube.FaceUp)
		c2 := c1.Side(cube.FaceUp)
		c3 := c2.Side(cube.FaceUp)
		c4 := c3.Side(cube.FaceUp)
		(Cactus{Age: 15}).RandomTick(c1, tx, r)
		if tx.Block(c2) != (Cactus{}) || tx.Block(c1) != (Cactus{}) {
			t.Fatalf("cactus 1->2 failed: c1=%#v c2=%#v", tx.Block(c1), tx.Block(c2))
		}
		(Cactus{Age: 15}).RandomTick(c2, tx, r)
		if tx.Block(c3) != (Cactus{}) {
			t.Fatalf("cactus 2->3 failed: c3=%#v", tx.Block(c3))
		}
		(Cactus{Age: 15}).RandomTick(c3, tx, r)
		if tx.Block(c4) != (Air{}) {
			t.Fatalf("cactus grew past height 3: c4=%#v", tx.Block(c4))
		}

		// Cactus must not grow when the target cell has a solid horizontal neighbour.
		sand2 := cube.Pos{6, 64, 0}
		tx.SetBlock(sand2, Sand{}, nil)
		b1 := sand2.Side(cube.FaceUp)
		b2 := b1.Side(cube.FaceUp)
		tx.SetBlock(b1, Cactus{Age: 15}, nil)
		tx.SetBlock(b2.Side(cube.FaceEast), Stone{}, nil)
		(Cactus{Age: 15}).RandomTick(b1, tx, r)
		if tx.Block(b2) != (Air{}) {
			t.Fatalf("cactus grew next to stone: %#v", tx.Block(b2))
		}

		// SugarCane: dirty stack resets Age = 0.
		scSand := cube.Pos{12, 64, 0}
		tx.SetBlock(scSand, Sand{}, nil)
		tx.SetBlock(scSand.Side(cube.FaceEast), Water{Depth: 8, Still: true}, nil)
		if !(SugarCane{Age: 14}).UseOnBlock(scSand, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("SugarCane UseOnBlock failed")
		}
		s1 := scSand.Side(cube.FaceUp)
		if tx.Block(s1) != (SugarCane{}) {
			t.Fatalf("placed SugarCane = %#v, want Age=0", tx.Block(s1))
		}
		s2 := s1.Side(cube.FaceUp)
		s3 := s2.Side(cube.FaceUp)
		s4 := s3.Side(cube.FaceUp)
		(SugarCane{Age: 15}).RandomTick(s1, tx, r)
		if tx.Block(s2) != (SugarCane{}) {
			t.Fatalf("sugar cane 1->2 failed: s2=%#v", tx.Block(s2))
		}
		(SugarCane{Age: 15}).RandomTick(s2, tx, r)
		if tx.Block(s3) != (SugarCane{}) {
			t.Fatalf("sugar cane 2->3 failed: s3=%#v", tx.Block(s3))
		}
		(SugarCane{Age: 15}).RandomTick(s3, tx, r)
		if tx.Block(s4) != (Air{}) {
			t.Fatalf("sugar cane grew past height 3: s4=%#v", tx.Block(s4))
		}
	})
}

func TestFixesRound5PlantsSoilFor(t *testing.T) {
	t.Parallel()
	dirtySoils := []Soil{
		Grass{}, Dirt{}, Dirt{Coarse: true}, Podzol{}, Mycelium{}, Farmland{},
		MossBlock{}, PaleMossBlock{}, Mud{}, MuddyMangroveRoots{}, DirtWithRoots{},
	}
	for _, s := range dirtySoils {
		for _, p := range []world.Block{Wildflowers{}, PinkPetals{}, ShortDryGrass{}, TallDryGrass{}, Azalea{}, FloweringAzalea{}} {
			if !s.SoilFor(p) {
				t.Errorf("%#v.SoilFor(%T) = false, want true", s, p)
			}
		}
	}
	for _, s := range []Soil{Sand{}, Sand{Red: true}, Terracotta{}, StainedTerracotta{Colour: item.ColourRed()}} {
		for _, p := range []world.Block{ShortDryGrass{}, TallDryGrass{}} {
			if !s.SoilFor(p) {
				t.Errorf("%#v.SoilFor(%T) = false, want true", s, p)
			}
		}
	}
	for _, s := range []Soil{Mycelium{}, Podzol{}, Nylium{}, Nylium{Warped: true}} {
		for _, p := range []world.Block{BrownMushroom{}, RedMushroom{}} {
			if !s.SoilFor(p) {
				t.Errorf("%#v.SoilFor(%T) = false, want true", s, p)
			}
		}
	}
}

func TestFixesRound5PlantsCoralAndWallFan(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	r := rand.New(rand.NewPCG(1, 2))
	<-w.Exec(func(tx *world.Tx) {
		// Adjacent water (not at pos) must NOT keep Coral, CoralFan, or CoralWallFan alive.
		for i, b := range []world.Block{
			Coral{Type: TubeCoral()},
			CoralFan{Type: BrainCoral(), Axis: cube.X},
			CoralWallFan{Type: BubbleCoral(), Facing: cube.North},
		} {
			pos := cube.Pos{i * 4, 65, 0}
			tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
			tx.SetBlock(pos.Side(cube.FaceEast), Water{Depth: 8, Still: true}, nil)
			tx.SetBlock(pos, b, &world.SetOpts{DisableBlockUpdates: true})
			b.(world.ScheduledTicker).ScheduledTick(pos, tx, r)
			got := tx.Block(pos)
			switch c := got.(type) {
			case Coral:
				if !c.Dead {
					t.Fatalf("Coral stayed alive with only adjacent water: %#v", c)
				}
			case CoralFan:
				if !c.Dead {
					t.Fatalf("CoralFan stayed alive with only adjacent water: %#v", c)
				}
			case CoralWallFan:
				if !c.Dead {
					t.Fatalf("CoralWallFan stayed alive with only adjacent water: %#v", c)
				}
			default:
				t.Fatalf("unexpected block after coral ScheduledTick: %#v", got)
			}

			// Submerged coral stays alive.
			subPos := cube.Pos{i * 4, 65, 6}
			tx.SetBlock(subPos.Side(cube.FaceDown), Stone{}, nil)
			tx.SetBlock(subPos, Water{Depth: 8, Still: true}, nil)
			tx.SetBlock(subPos, b, &world.SetOpts{DisableBlockUpdates: true})
			b.(world.ScheduledTicker).ScheduledTick(subPos, tx, r)
			switch c := tx.Block(subPos).(type) {
			case Coral:
				if c.Dead {
					t.Fatalf("submerged Coral died: %#v", c)
				}
			case CoralFan:
				if c.Dead {
					t.Fatalf("submerged CoralFan died: %#v", c)
				}
			case CoralWallFan:
				if c.Dead {
					t.Fatalf("submerged CoralWallFan died: %#v", c)
				}
			}
		}

		// Placing CoralFan on a horizontal face delegates to CoralWallFan.
		wall := cube.Pos{20, 65, 0}
		tx.SetBlock(wall, Stone{}, nil)
		u := &round4Placer{tx: tx}
		if !(CoralFan{Type: FireCoral()}).UseOnBlock(wall, cube.FaceNorth, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("CoralFan on wall face failed")
		}
		if got, ok := tx.Block(wall.Side(cube.FaceNorth)).(CoralWallFan); !ok || got.Type != FireCoral() || got.Facing != cube.North {
			t.Fatalf("CoralFan on wall placed %#v, want FireCoral CoralWallFan facing North", tx.Block(wall.Side(cube.FaceNorth)))
		}
	})
}

func TestFixesRound5PlantsChorusFlowerProjectileHit(t *testing.T) {
	t.Parallel()
	w, dropped := newRound5DropTestWorld(t)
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
		if len(*dropped) != 1 || (*dropped)[0].Item() != (ChorusFlower{}) || (*dropped)[0].Count() != 1 {
			t.Fatalf("ChorusFlower ProjectileHit dropped %#v, want 1x ChorusFlower{}", *dropped)
		}
	})

	if err := w.SetGameRule("block_drops", false); err != nil {
		t.Fatal(err)
	}
	<-w.Exec(func(tx *world.Tx) {
		*dropped = nil
		pos := cube.Pos{2, 65, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), EndStone{}, nil)
		tx.SetBlock(pos, ChorusFlower{Age: 1}, nil)
		(ChorusFlower{Age: 1}).ProjectileHit(pos, tx, arrow, cube.FaceNorth)
		if _, air := tx.Block(pos).(Air); !air {
			t.Fatalf("ChorusFlower remained after ProjectileHit (block_drops=false): %#v", tx.Block(pos))
		}
		if len(*dropped) != 0 {
			t.Fatalf("ChorusFlower ProjectileHit with block_drops=false dropped %#v", *dropped)
		}
	})
}

func TestFixesRound5PlantsFarmlandTurtleEggCactusFlowerAndResidual(t *testing.T) {
	t.Parallel()
	w, dropped := newRound5DropTestWorld(t)
	r := rand.New(rand.NewPCG(1, 2))

	// cropGrowthRoll must not panic when speed <= 0.
	if cropGrowthRoll(r, 0) || cropGrowthRoll(r, -2) {
		t.Fatal("cropGrowthRoll returned true for speed <= 0")
	}

	// Residual dirty-state drops.
	if d := (UnderwaterTorch{Facing: cube.FaceNorth}).BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (UnderwaterTorch{}) {
		t.Fatalf("UnderwaterTorch drops = %#v, want UnderwaterTorch{}", d)
	}
	if d := (PaleHangingMoss{Tip: true}).BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (PaleHangingMoss{}) {
		t.Fatalf("PaleHangingMoss drops = %#v, want PaleHangingMoss{}", d)
	}

	<-w.Exec(func(tx *world.Tx) {
		u := &round4Placer{tx: tx}

		// Farmland stays dry farmland under TorchflowerCrop and PitcherCrop, turns to dirt under Air.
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

		// TurtleEgg UseOnBlock: clean placement (Eggs: 1, Hatch: 0) and stacking up to 4.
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

		// CactusFlower breaks on NeighbourUpdateTick when support is removed.
		cfBase := cube.Pos{5, 64, 10}
		cfPos := cfBase.Side(cube.FaceUp)
		tx.SetBlock(cfBase, Cactus{}, nil)
		tx.SetBlock(cfPos, CactusFlower{}, nil)
		(CactusFlower{}).NeighbourUpdateTick(cfPos, cfBase, tx)
		if tx.Block(cfPos) != (CactusFlower{}) {
			t.Fatalf("CactusFlower broke on Cactus: %#v", tx.Block(cfPos))
		}
		tx.SetBlock(cfBase, nil, &world.SetOpts{DisableBlockUpdates: true})
		*dropped = nil
		(CactusFlower{}).NeighbourUpdateTick(cfPos, cfBase, tx)
		if _, air := tx.Block(cfPos).(Air); !air {
			t.Fatalf("CactusFlower survived without support: %#v", tx.Block(cfPos))
		}
		if len(*dropped) != 1 || (*dropped)[0].Item() != (CactusFlower{}) {
			t.Fatalf("CactusFlower break dropped %#v, want 1x CactusFlower{}", *dropped)
		}

		// SeaPickle UseOnBlock resets AdditionalCount on fresh placement.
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
