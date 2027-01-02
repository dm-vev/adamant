package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func newDropRecordingWorld(t *testing.T, dropped *[]item.Stack) *world.World {
	t.Helper()
	typ := dispenserTestEntityType{}
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Entities: world.EntityRegistryConfig{
			Item: func(opts world.EntitySpawnOpts, it any) *world.EntityHandle {
				if s, ok := it.(item.Stack); ok {
					*dropped = append(*dropped, s)
				}
				return opts.New(typ, dispenserTestEntityConfig{})
			},
		}.New([]world.EntityType{typ}),
	}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestStackablePlantDropsAndPlacementResetCount(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)

	<-w.Exec(func(tx *world.Tx) {
		u := &placementTestUser{tx: tx}
		ground := cube.Pos{0, 64, 0}
		above := ground.Side(cube.FaceUp)
		tx.SetBlock(ground, Grass{}, nil)

		// Each leaf litter drop places a single layer.
		ll := LeafLitter{AdditionalCount: 3, Facing: cube.East}
		if d := ll.BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (LeafLitter{}) || d[0].Count() != 4 {
			t.Fatalf("LeafLitter drops = %#v, want 4x zero LeafLitter", d)
		}
		ctx := &item.UseContext{}
		if !ll.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("LeafLitter placement failed")
		}
		if placedLL, ok := tx.Block(above).(LeafLitter); !ok || placedLL.AdditionalCount != 0 {
			t.Fatalf("placed LeafLitter = %#v, want AdditionalCount 0", tx.Block(above))
		}
		tx.SetBlock(above, nil, nil)

		// Stacking adds one wildflower regardless of the count stored on the item.
		wf := Wildflowers{AdditionalCount: 2, Facing: cube.South}
		if d := wf.BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (Wildflowers{}) || d[0].Count() != 3 {
			t.Fatalf("Wildflowers drops = %#v, want 3x zero Wildflowers", d)
		}
		tx.SetBlock(above, Wildflowers{AdditionalCount: 0}, &world.SetOpts{DisableBlockUpdates: true})
		ctx = &item.UseContext{}
		if !wf.UseOnBlock(above, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("Wildflowers stacking failed")
		}
		if placedWF, ok := tx.Block(above).(Wildflowers); !ok || placedWF.AdditionalCount != 1 {
			t.Fatalf("stacked Wildflowers = %#v, want AdditionalCount 1", tx.Block(above))
		}
		tx.SetBlock(above, nil, nil)

		// Bone meal drops single petals, and fresh placement starts at one.
		pp := PinkPetals{AdditionalCount: 3, Facing: cube.West}
		pp.BoneMeal(above, tx)
		if len(dropped) != 1 || dropped[0].Item() != (PinkPetals{}) || dropped[0].Count() != 1 {
			t.Fatalf("PinkPetals BoneMeal dropped = %#v, want 1x zero PinkPetals", dropped)
		}
		ctx = &item.UseContext{}
		if !pp.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("PinkPetals placement failed")
		}
		if placedPP, ok := tx.Block(above).(PinkPetals); !ok || placedPP.AdditionalCount != 0 {
			t.Fatalf("placed PinkPetals = %#v, want AdditionalCount 0", tx.Block(above))
		}
	})
}

func TestVineBambooAndIronDoorPlacementAndDrops(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)

	<-w.Exec(func(tx *world.Tx) {
		u := &placementTestUser{tx: tx}

		// Vines discard attachment bits on drop and placement.
		dirtyVine := Vines{NorthDirection: true, EastDirection: true, SouthDirection: true, WestDirection: true}
		if d := dirtyVine.BreakInfo().Drops(item.NewStack(item.Shears{}, 1).Item().(item.Tool), nil); len(d) != 1 || d[0].Item() != (Vines{}) {
			t.Fatalf("Vines drops = %#v, want clean Vines{}", d)
		}
		wall := cube.Pos{5, 64, 5}
		tx.SetBlock(wall, Stone{}, nil)
		if !dirtyVine.UseOnBlock(wall, cube.FaceSouth, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Vines placement failed")
		}
		placedVine := tx.Block(wall.Side(cube.FaceSouth)).(Vines)
		if len(placedVine.Attachments()) != 1 || !placedVine.Attachment(cube.North) {
			t.Fatalf("placed Vines = %#v, want only North attachment", placedVine)
		}

		// Bamboo keeps its thickness during growth and loses it on drop.
		thick := Bamboo{Thick: true, Ready: true, LeafSize: BambooSizeLargeLeaves()}
		if d := thick.BreakInfo().Drops(item.ToolNone{}, nil); len(d) != 1 || d[0].Item() != (Bamboo{}) {
			t.Fatalf("Bamboo drops = %#v, want clean Bamboo{}", d)
		}
		bBase := cube.Pos{10, 64, 10}
		tx.SetBlock(bBase, Dirt{}, nil)
		for y := 1; y <= 4; y++ {
			tx.SetBlock(bBase.Add(cube.Pos{0, y, 0}), Bamboo{Thick: true}, nil)
		}
		topPos := bBase.Add(cube.Pos{0, 4, 0})
		ctx := &item.UseContext{}
		if !(Bamboo{}).UseOnBlock(topPos, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("Bamboo growth via UseOnBlock failed")
		}
		if grown, ok := tx.Block(topPos.Side(cube.FaceUp)).(Bamboo); !ok || !grown.Thick {
			t.Fatalf("grown Bamboo = %#v, want Thick=true", tx.Block(topPos.Side(cube.FaceUp)))
		}

		// Iron doors reset their orientation on placement and drop when unsupported.
		doorGround := cube.Pos{15, 64, 15}
		doorPos := doorGround.Side(cube.FaceUp)
		tx.SetBlock(doorGround, Stone{}, nil)
		dirtyDoor := IronDoor{Top: true, Open: true, Right: true}
		ctx = &item.UseContext{}
		if !dirtyDoor.UseOnBlock(doorGround, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx) {
			t.Fatal("IronDoor placement failed")
		}
		lower := tx.Block(doorPos).(IronDoor)
		if lower.Top || lower.Open || lower.Right {
			t.Fatalf("placed lower IronDoor = %#v, want Top=false Open=false Right=false", lower)
		}
		dirtyLower := IronDoor{Facing: cube.East, Open: true, Right: true}
		tx.SetBlock(doorPos, dirtyLower, nil)
		tx.SetBlock(doorGround, nil, &world.SetOpts{DisableBlockUpdates: true})
		dropped = nil
		dirtyLower.NeighbourUpdateTick(doorPos, doorGround, tx)
		if len(dropped) != 1 || dropped[0].Item() != (IronDoor{}) {
			t.Fatalf("IronDoor support break dropped %#v, want clean IronDoor{}", dropped)
		}
	})
}

func TestGrindstoneDropsAndFloorPlacementResetAttachment(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)

	<-w.Exec(func(tx *world.Tx) {
		dirty := Grindstone{Attach: HangingGrindstoneAttachment(), Facing: cube.East}
		if d := dirty.BreakInfo().Drops(item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1).Item().(item.Tool), nil); len(d) != 1 || d[0].Item() != (Grindstone{}) {
			t.Fatalf("Grindstone BreakInfo drops = %#v, want clean Grindstone{}", d)
		}

		ground := cube.Pos{0, 64, 0}
		pos := ground.Side(cube.FaceUp)
		tx.SetBlock(ground, Stone{}, nil)
		u := &placementTestUser{tx: tx}
		if !dirty.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Grindstone placement on floor failed")
		}
		placedG, ok := tx.Block(pos).(Grindstone)
		if !ok || placedG.Attach != StandingGrindstoneAttachment() {
			t.Fatalf("placed Grindstone Attach = %#v, want standing", tx.Block(pos))
		}

		// A fallen wall grindstone drops without attachment state.
		wallG := Grindstone{Attach: WallGrindstoneAttachment(), Facing: cube.South}
		tx.SetBlock(pos, wallG, &world.SetOpts{DisableBlockUpdates: true})
		dropped = nil
		wallG.NeighbourUpdateTick(pos, pos.Side(cube.FaceNorth), tx)
		if len(dropped) != 1 || dropped[0].Item() != (Grindstone{}) {
			t.Fatalf("Grindstone NeighbourUpdateTick dropped %#v, want clean Grindstone{}", dropped)
		}
	})
}
