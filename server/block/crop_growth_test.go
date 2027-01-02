package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestCropDropsAndPlacementResetGrowth(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)

	// Crop drops reset growth at every stage.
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
			// Dropped crops and seeds start at their initial growth stage.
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

	// Mature wheat and beetroot may also drop seeds.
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

	// Placement resets growth, age and direction.
	<-w.Exec(func(tx *world.Tx) {
		u := &placementTestUser{tx: tx}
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

		// Cocoa beans start at age zero.
		logPos := cube.Pos{5, 64, 0}
		tx.SetBlock(logPos, Log{Wood: JungleWood()}, nil)
		ctx := &item.UseContext{}
		if !(CocoaBean{Age: 2, Facing: cube.West}).UseOnBlock(logPos, cube.FaceEast, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("cocoa: UseOnBlock failed")
		}
		if got, ok := tx.Block(logPos.Side(cube.FaceEast)).(CocoaBean); !ok || got.Age != 0 || got.Facing != cube.West {
			t.Fatalf("cocoa: placed %#v, want Age=0 Facing=West", tx.Block(logPos.Side(cube.FaceEast)))
		}

		// Nether wart starts at age zero.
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

func TestCactusAndSugarCanePlacementAndGrowth(t *testing.T) {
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
		u := &placementTestUser{tx: tx}

		// Fresh cactus starts at age zero.
		sand := cube.Pos{0, 64, 0}
		tx.SetBlock(sand, Sand{}, nil)
		if !(Cactus{Age: 12}).UseOnBlock(sand, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Cactus UseOnBlock failed")
		}
		if got := tx.Block(sand.Side(cube.FaceUp)); got != (Cactus{}) {
			t.Fatalf("placed Cactus = %#v, want Age=0", got)
		}

		// Cactus growth stops at three blocks.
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

		// Fresh sugar cane starts at age zero.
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

func TestPlantSoilRequirements(t *testing.T) {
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
