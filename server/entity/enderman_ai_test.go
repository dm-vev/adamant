package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestEndermanSavesCarriedBlockAsBDS checks the carried block is saved under
// carriedBlock as a block state compound, as BDS saves it, and read back.
func TestEndermanSavesCarriedBlockAsBDS(t *testing.T) {
	t.Parallel()
	world.DefaultBlockRegistry.Finalize()
	data := &world.EntityData{}
	entityEndermanType.DecodeNBT(map[string]any{"carriedBlock": map[string]any{"name": "minecraft:grass_block", "states": map[string]any{}}}, data)
	if _, ok := data.Data.(*endermanState).carried.(block.Grass); !ok {
		t.Fatalf("decoded carried block %#v, want grass", data.Data.(*endermanState).carried)
	}
	saved := entityEndermanType.EncodeNBT(data)
	carried, _ := saved["carriedBlock"].(map[string]any)
	if carried["name"] != "minecraft:grass_block" || carried["version"] == nil {
		t.Fatalf("saved carriedBlock %v", carried)
	}
	if j := readNativeMobExtraState(saved); j["CarriedBlock"] != nil {
		t.Fatalf("carried block also saved in the Java state: %v", j)
	}

	// Saves of earlier versions kept the block in the Java state.
	legacy := &world.EntityData{}
	entityEndermanType.DecodeNBT(mergeNativeMobExtraState(map[string]any{}, map[string]any{"CarriedBlock": map[string]any{"Name": "minecraft:sand", "Properties": map[string]any{}}}), legacy)
	if _, ok := legacy.Data.(*endermanState).carried.(block.Sand); !ok {
		t.Fatalf("decoded legacy carried block %#v, want sand", legacy.Data.(*endermanState).carried)
	}
}

// TestEndermanHandlesEveryHoldableBlock checks every block an enderman may
// take resolves to a default state and may be placed back without the Java
// shape rules failing.
func TestEndermanHandlesEveryHoldableBlock(t *testing.T) {
	t.Parallel()
	names, err := gamedata.BlockTagMembers("minecraft:enderman_holdable")
	if err != nil || len(names) == 0 {
		t.Fatalf("holdable blocks %v, error %v", names, err)
	}
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 65, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), block.Grass{}, nil)
		for _, name := range names {
			id, err := gamedata.BlockStateID(name, gamedata.BlockPropertiesWithDefaults(name, nil))
			if err != nil {
				t.Fatalf("%v: %v", name, err)
			}
			b, ok := world.BlockByRuntimeID(world.ResolveStateID(world.DefaultBlockRegistry, id).Block)
			if !ok {
				t.Fatalf("%v has no block", name)
			}
			if !blockInTag(defaultBlockState(b), "minecraft:enderman_holdable") {
				t.Fatalf("default state of %v left the tag", name)
			}
			tx.BlockPlacement(id, pos)
		}
	})
}

// TestEndermanLeavesBlocks checks an enderman puts the block it carries
// down beside it on solid ground.
func TestEndermanLeavesBlocks(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	h := NewEnderman(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}})
	<-w.Exec(func(tx *world.Tx) {
		for x := -2; x <= 2; x++ {
			for z := -2; z <= 2; z++ {
				tx.SetBlock(cube.Pos{x, 64, z}, block.Stone{}, nil)
			}
		}
		e := tx.AddEntity(h).(*Enderman)
		e.CarryBlock(block.Melon{})
		m := e.s().ai.Mob(e.Ent, e)
		g := &endermanLeaveBlockGoal{}
		for range 100 {
			g.Tick(m)
		}
		if _, ok := e.CarriedBlock(); ok {
			t.Fatal("enderman still carries its block")
		}
		placed := 0
		for x := -1; x <= 1; x++ {
			for z := -1; z <= 1; z++ {
				if _, ok := tx.Block(cube.Pos{x, 65, z}).(block.Melon); ok {
					placed++
				}
			}
		}
		if placed != 1 {
			t.Fatalf("%d melons placed beside the enderman", placed)
		}
	})
}

func TestEndermanWalkingSteppedEndStoneNeverSinks(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	solidFloorY := func(tx *world.Tx, x, z int, belowY float64) (float64, bool) {
		top := int(belowY)
		for y := top; y >= 55; y-- {
			if _, ok := tx.Block(cube.Pos{x, y, z}).(block.EndStone); ok {
				return float64(y + 1), true
			}
		}
		return 0, false
	}
	var endermanH *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		for x := -16; x <= 16; x++ {
			for z := -16; z <= 16; z++ {
				h := 63
				switch {
				case x >= 3 && x <= 6:
					h = 64 // 1-block step up
				case x >= 7 && x <= 10:
					h = 65 // another 1-block step up
				case x >= 11:
					h = 63 // 2-block drop
				case x <= -4 && x >= -6:
					h = 61 // 2-block drop
				}
				for y := 60; y <= h; y++ {
					tx.SetBlock(cube.Pos{x, y, z}, block.EndStone{}, nil)
				}
			}
		}
		// Add a couple of walls along the side.
		for z := -4; z <= 4; z++ {
			for y := 64; y <= 67; y++ {
				tx.SetBlock(cube.Pos{1, y, z}, block.EndStone{}, nil)
			}
		}
		e := tx.AddEntity(NewEnderman(world.EntitySpawnOpts{Position: mgl64.Vec3{-1.5, 64, .5}})).(*Enderman)
		endermanH = e.H()
		target := addTickableDragonTestPlayer(tx, mgl64.Vec3{12.5, 64, .5})
		e.s().ai.target = target.H()
		// Verify Teleport resets velocity and ground flags.
		e.SetVelocity(mgl64.Vec3{1, -2, 3})
		e.data.OnGround = true
		e.s().ai.onGround = true
		e.Teleport(mgl64.Vec3{-1.5, 64, .5})
		if e.Velocity() != (mgl64.Vec3{}) || e.data.OnGround || e.s().ai.onGround {
			t.Fatalf("Teleport did not reset vel/onGround: vel=%v data.OnGround=%v ai.onGround=%v", e.Velocity(), e.data.OnGround, e.s().ai.onGround)
		}
	})
	for tick := range 200 {
		w.AdvanceTick()
		<-w.Exec(func(tx *world.Tx) {
			ent, ok := endermanH.Entity(tx)
			if !ok {
				t.Fatalf("tick %d: enderman disappeared", tick)
			}
			pos := ent.Position()
			box := ent.H().Type().BBox(ent).Translate(pos)
			if boxCollides(tx, box) {
				t.Fatalf("tick %d: enderman bbox %v collides with solid block at pos %v", tick, box, pos)
			}
			if floorY, ok := solidFloorY(tx, int(math.Floor(pos[0])), int(math.Floor(pos[2])), math.Floor(pos[1])); ok && pos[1] < floorY-1e-6 {
				t.Fatalf("tick %d: enderman pos %v sank below floorY %v", tick, pos, floorY)
			}
		})
	}
}
