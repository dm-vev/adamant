package session

import (
	"testing"

	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	_ "github.com/dm-vev/adamant/server/world/biome"
)

func TestBlockMapBasicsAndWaterlogging(t *testing.T) {
	bm := blockMapFor(world.DefaultBlockRegistry)
	if !bm.hasWater {
		t.Fatal("expected default block registry to have water source RID")
	}

	airID, airHM := bm.mapCell(bm.airRID, bm.airRID, 0)
	if airID != 0 || airHM != 0 {
		t.Fatalf("air mapped to state=%d hm=%d, want (0, 0)", airID, airHM)
	}

	stoneID := bm.mapBlock(block.Stone{})
	wantStone, ok := javadata.DefaultBlockStateID("minecraft:stone")
	if !ok || stoneID != wantStone {
		t.Fatalf("stone mapped to %d, want %d", stoneID, wantStone)
	}

	// Oak stairs facing east, top half, dry vs waterlogged.
	stairs := block.Stairs{Block: block.Planks{Wood: block.OakWood()}, Facing: cube.East, UpsideDown: true}
	stairsRID := bm.reg.BlockRuntimeID(stairs)
	dryStairs, _ := bm.mapCell(stairsRID, bm.airRID, 0)
	name, props, ok := javadata.BlockStateByID(dryStairs)
	if !ok || name != "minecraft:oak_stairs" || props["facing"] != "east" || props["half"] != "top" || props["waterlogged"] != "false" {
		t.Fatalf("dry stairs = (%q, %v, %v)", name, props, ok)
	}

	wetStairs, wetHM := bm.mapCell(stairsRID, bm.waterSourceRID, 0)
	wName, wProps, ok := javadata.BlockStateByID(wetStairs)
	if !ok || wName != "minecraft:oak_stairs" || wProps["facing"] != "east" || wProps["half"] != "top" || wProps["waterlogged"] != "true" {
		t.Fatalf("wet stairs = (%q, %v, %v)", wName, wProps, ok)
	}
	if wetHM&(hmWorldSurface|hmMotionBlocking|hmMotionBlockingNoLeaves) == 0 {
		t.Fatalf("wet stairs heightmap flags missing motion blocking: %b", wetHM)
	}

	// Water on layer 1 with air on layer 0 should resolve to minecraft:water[level=0].
	waterID, _ := bm.mapCell(bm.airRID, bm.waterSourceRID, 0)
	wantWater, _ := javadata.BlockStateID("minecraft:water", map[string]string{"level": "0"})
	if waterID != wantWater {
		t.Fatalf("layer-1 water mapped to %d, want %d", waterID, wantWater)
	}

	// Coloured bed implements CanonicalState().
	redBed := block.Bed{Colour: item.ColourRed(), Facing: cube.South, Head: true}
	bedStateID := bm.mapBlock(redBed)
	wantRedBed, _ := javadata.BlockStateID("minecraft:red_bed", map[string]string{"facing": "south", "part": "head", "occupied": "false"})
	if bedStateID != wantRedBed {
		t.Fatalf("red bed mapped to %d, want %d", bedStateID, wantRedBed)
	}
}

func TestBlockMapCacheZeroAllocLookup(t *testing.T) {
	bm := blockMapFor(world.DefaultBlockRegistry)
	warmBlockMap(world.DefaultBlockRegistry)
	stoneRID := bm.reg.BlockRuntimeID(block.Stone{})

	allocs := testing.AllocsPerRun(200, func() {
		id, hm := bm.mapCell(stoneRID, bm.airRID, 0)
		if id == 0 || hm == 0 {
			t.Fatal("unexpected zero stone mapping")
		}
	})
	if allocs != 0 {
		t.Fatalf("hot mapCell allocated %.1f times, want 0", allocs)
	}
}

func TestBiomeMap(t *testing.T) {
	plains, ok := world.BiomeByName("plains")
	if !ok {
		t.Fatal("expected plains biome registered")
	}
	wantPlains, ok := javadata.BiomeID("minecraft:plains")
	if !ok {
		t.Fatal("missing javadata plains")
	}
	if got := mapBiomeID(uint32(plains.EncodeBiome())); got != wantPlains {
		t.Fatalf("mapBiomeID(plains) = %d, want %d", got, wantPlains)
	}

	hell, ok := world.BiomeByName("hell")
	if ok {
		wantNether, _ := javadata.BiomeID("minecraft:nether_wastes")
		if got := mapBiomeID(uint32(hell.EncodeBiome())); got != wantNether {
			t.Fatalf("mapBiomeID(hell) = %d, want %d", got, wantNether)
		}
	}

	// Unknown native ID falls back to plains.
	if got := mapBiomeID(999999); got != wantPlains {
		t.Fatalf("unknown biome mapped to %d, want plains (%d)", got, wantPlains)
	}
}

func TestBlockMapMultiProtocolFallbacksAndProperties(t *testing.T) {
	t775, ok := javadata.ForProtocol(775)
	if !ok {
		t.Fatal("missing protocol 775 table")
	}
	t776, ok := javadata.ForProtocol(776)
	if !ok {
		t.Fatal("missing protocol 776 table")
	}
	t777, ok := javadata.ForProtocol(777)
	if !ok {
		t.Fatal("missing protocol 777 table")
	}

	bm775 := blockMapForProtocol(t775, world.DefaultBlockRegistry)
	bm776 := blockMapForProtocol(t776, world.DefaultBlockRegistry)
	bm777 := blockMapForProtocol(t777, world.DefaultBlockRegistry)
	if bm775 == bm777 || bm776 == bm777 || bm775 == bm776 {
		t.Fatalf("expected distinct cached blockMap per protocol: %p %p %p", bm775, bm776, bm777)
	}

	// Poplar stairs should map to oak_stairs with facing/half/shape/waterlogged preserved on 775 & 776.
	props := map[string]any{"facing": "north", "half": "top", "shape": "outer_left"}
	for _, tbl := range []*javadata.Table{t775, t776} {
		sid := lookupJavaState(tbl, "minecraft:poplar_stairs", props, true)
		name, outProps, ok := tbl.BlockStateByID(sid)
		if !ok || name != "minecraft:oak_stairs" ||
			outProps["facing"] != "north" || outProps["half"] != "top" ||
			outProps["shape"] != "outer_left" || outProps["waterlogged"] != "true" {
			t.Fatalf("proto %d poplar_stairs -> (%q, %v, %v)", tbl.Protocol(), name, outProps, ok)
		}
	}
	sid777 := lookupJavaState(t777, "minecraft:poplar_stairs", props, true)
	if name, _, ok := t777.BlockStateByID(sid777); !ok || name != "minecraft:poplar_stairs" {
		t.Fatalf("proto 777 poplar_stairs -> (%q, %v)", name, ok)
	}

	// Straw bed preserves facing and part onto yellow_bed on 775 & 776.
	bedID := bm775.mapBlock(block.StrawBed{Facing: cube.East, Head: true})
	if name, bedProps, ok := t775.BlockStateByID(bedID); !ok || name != "minecraft:yellow_bed" ||
		bedProps["facing"] != "east" || bedProps["part"] != "head" {
		t.Fatalf("775 straw_bed -> (%q, %v, %v)", name, bedProps, ok)
	}

	// Shelf mushroom applies waterlogged=false default_props cleanly when dry and true when waterlogged.
	dryShelf := lookupJavaState(t775, "minecraft:shelf_mushroom", map[string]any{"facing": "west"}, false)
	if name, p, ok := t775.BlockStateByID(dryShelf); !ok || name != "minecraft:dead_brain_coral_wall_fan" ||
		p["facing"] != "west" || p["waterlogged"] != "false" {
		t.Fatalf("775 dry shelf_mushroom -> (%q, %v, %v)", name, p, ok)
	}
	wetShelf := lookupJavaState(t775, "minecraft:shelf_mushroom", map[string]any{"facing": "west"}, true)
	if name, p, ok := t775.BlockStateByID(wetShelf); !ok || name != "minecraft:dead_brain_coral_wall_fan" ||
		p["facing"] != "west" || p["waterlogged"] != "true" {
		t.Fatalf("775 wet shelf_mushroom -> (%q, %v, %v)", name, p, ok)
	}

	// Verify BiomeID caching per protocol works cleanly.
	plains, _ := world.BiomeByName("plains")
	wantPlains775, _ := t775.BiomeID("minecraft:plains")
	if got := metaFor(t775).mapBiomeID(uint32(plains.EncodeBiome())); got != wantPlains775 {
		t.Fatalf("775 plains = %d, want %d", got, wantPlains775)
	}
}
