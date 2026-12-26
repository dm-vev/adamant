package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type round4Placer struct {
	pistonTestUser
	tx    *world.Tx
	allow func(cube.Pos) bool
}

func (u *round4Placer) PlaceBlock(pos cube.Pos, b world.Block, ctx *item.UseContext) {
	if u.allow != nil && !u.allow(pos) {
		return
	}
	u.tx.SetBlock(pos, b, nil)
	ctx.CountSub++
}

type round4FlammableEntity struct {
	world.Entity
	onFire int64
}

func (e *round4FlammableEntity) OnFireDuration() int64 { return e.onFire }

func TestFixesRound4IceExplosionNilUser(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetBlock(pos, Ice{}, nil)
		ExplosionConfig{RandSource: rand.NewPCG(1, 2), ItemDropChance: 1}.Explode(tx, exactOriginExplosionSource{pos: pos.Vec3Centre(), size: 4})
	})
}

func TestFixesRound4PlantZeroDropsAndResetCount(t *testing.T) {
	t.Parallel()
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

	<-w.Exec(func(tx *world.Tx) {
		u := &round4Placer{tx: tx}
		ground := cube.Pos{0, 64, 0}
		above := ground.Side(cube.FaceUp)
		tx.SetBlock(ground, Grass{}, nil)

		// LeafLitter: dirty stack resets AdditionalCount on new placement and drops zero-state.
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

		// Wildflowers: drops zero-state. (Note: SoilFor in grass.go/dirt.go does not yet include
		// Wildflowers, which is outside owned files, so verify stacking on an existing block here.)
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

		// PinkPetals: dirty stack resets AdditionalCount and BoneMeal drops zero-state.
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

func TestFixesRound4EndGatewayNotReplaceable(t *testing.T) {
	t.Parallel()
	if _, ok := any(EndGateway{}).(Replaceable); ok {
		t.Fatal("EndGateway must not implement Replaceable")
	}
}

func TestFixesRound4TwoBlockPlacementCountAndRollback(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		setup     func(tx *world.Tx, ground cube.Pos)
		place     func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool
		secondPos cube.Pos
	}{
		{
			name:  "double_flower",
			setup: func(tx *world.Tx, ground cube.Pos) { tx.SetBlock(ground, Grass{}, nil) },
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (DoubleFlower{Type: RoseBush()}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name:  "double_tall_grass",
			setup: func(tx *world.Tx, ground cube.Pos) { tx.SetBlock(ground, Grass{}, nil) },
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (DoubleTallGrass{Type: NormalDoubleTallGrass()}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name:  "pitcher_plant",
			setup: func(tx *world.Tx, ground cube.Pos) { tx.SetBlock(ground, Grass{}, nil) },
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (PitcherPlant{}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name:  "small_dripleaf",
			setup: func(tx *world.Tx, ground cube.Pos) { tx.SetBlock(ground, Clay{}, nil) },
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (SmallDripleaf{}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name:  "straw_bed",
			setup: func(tx *world.Tx, ground cube.Pos) { tx.SetBlock(ground, Stone{}, nil) },
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (StrawBed{}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			secondPos: cube.Pos{0, 65, 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
			t.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				ground := cube.Pos{0, 64, 0}
				firstPos := ground.Side(cube.FaceUp)
				tc.setup(tx, ground)

				// Successful placement consumes exactly 1 item.
				ctx := &item.UseContext{}
				u := &round4Placer{tx: tx}
				if !tc.place(tx, ground, u, ctx) || ctx.CountSub != 1 {
					t.Fatalf("%s: CountSub = %d, want 1", tc.name, ctx.CountSub)
				}

				// Clear and block second half: first half must roll back and CountSub must be 0.
				tx.SetBlock(firstPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				tx.SetBlock(tc.secondPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				ctx = &item.UseContext{}
				blocked := &round4Placer{tx: tx, allow: func(pos cube.Pos) bool { return pos != tc.secondPos }}
				if tc.place(tx, ground, blocked, ctx) || ctx.CountSub != 0 {
					t.Fatalf("%s blocked second half: placed with CountSub=%d, want false and 0", tc.name, ctx.CountSub)
				}
				if _, isAir := tx.Block(firstPos).(Air); !isAir {
					t.Fatalf("%s blocked second half: first half left behind as %T", tc.name, tx.Block(firstPos))
				}

				// Block first half: second half must not be placed.
				ctx = &item.UseContext{}
				blockedFirst := &round4Placer{tx: tx, allow: func(pos cube.Pos) bool { return pos != firstPos }}
				if tc.place(tx, ground, blockedFirst, ctx) || ctx.CountSub != 0 {
					t.Fatalf("%s blocked first half: placed with CountSub=%d, want false and 0", tc.name, ctx.CountSub)
				}
				if _, isAir := tx.Block(tc.secondPos).(Air); !isAir {
					t.Fatalf("%s blocked first half: second half placed as %T", tc.name, tx.Block(tc.secondPos))
				}
			})
		})
	}
}

func TestFixesRound4ShulkerFreshPlacementAndZeroTick(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		tx.SetBlock(ground, Stone{}, nil)

		src := NewShulkerBox()
		_ = src.inventory.SetItem(0, item.NewStack(item.Diamond{}, 3))

		p1 := cube.Pos{0, 65, 0}
		p2 := cube.Pos{1, 65, 0}
		tx.SetBlock(p2.Side(cube.FaceDown), Stone{}, nil)
		u := &round4Placer{tx: tx}
		if !src.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("first shulker placement failed")
		}
		if !src.UseOnBlock(p2.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("second shulker placement failed")
		}
		b1 := tx.Block(p1).(ShulkerBox)
		b2 := tx.Block(p2).(ShulkerBox)
		if b1.inventory == src.inventory || b2.inventory == src.inventory || b1.inventory == b2.inventory {
			t.Fatal("shulker UseOnBlock aliased inventory pointer")
		}
		if b1.progress == src.progress || b1.animationStatus == src.animationStatus {
			t.Fatal("shulker UseOnBlock aliased animation state pointers")
		}
		got, _ := b1.inventory.Item(0)
		if got.Count() != 3 {
			t.Fatalf("placed shulker slot 0 = %#v, want 3 diamonds", got)
		}

		// Zero-value ShulkerBox must not panic on ScheduledTick, open, or close.
		var zero ShulkerBox
		zero.ScheduledTick(p1, tx, rand.New(rand.NewPCG(1, 2)))
		zero.open(tx, p1)
		zero.close(tx, p1)
	})
}

func TestFixesRound4RemoveDependentsCascadesBFS(t *testing.T) {
	t.Parallel()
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

	<-w.Exec(func(tx *world.Tx) {
		base := cube.Pos{0, 64, 0}
		lower := base.Side(cube.FaceUp)
		upper := lower.Side(cube.FaceUp)
		tx.SetBlock(base, Grass{}, nil)
		tx.SetBlock(lower, DoubleFlower{Type: RoseBush(), UpperPart: false}, nil)
		tx.SetBlock(upper, DoubleFlower{Type: RoseBush(), UpperPart: true}, nil)

		blast := map[cube.Pos]struct{}{base: {}, lower: {}, upper: {}}
		tx.SetBlock(base, nil, nil)
		removeDependents(base, tx, blast)

		if _, isAir := tx.Block(lower).(Air); !isAir {
			t.Fatalf("lower half still present: %T", tx.Block(lower))
		}
		if _, isAir := tx.Block(upper).(Air); !isAir {
			t.Fatalf("upper half still present: %T", tx.Block(upper))
		}
		if len(dropped) != 1 {
			t.Fatalf("cascading removeDependents dropped %d items, want 1", len(dropped))
		}
	})
}

func TestFixesRound4WaterloggedCampfire(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		pos := ground.Side(cube.FaceUp)
		tx.SetBlock(ground, Stone{}, nil)
		tx.SetBlock(pos, Water{Depth: 8, Still: true}, nil)

		c := Campfire{Type: NormalFire()}
		u := &round4Placer{tx: tx}
		if !c.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("waterlogged campfire placement failed")
		}
		placed, ok := tx.Block(pos).(Campfire)
		if !ok || !placed.Extinguished {
			t.Fatalf("waterlogged campfire placed as %#v, want Extinguished=true", tx.Block(pos))
		}

		// A burning entity stepping in a waterlogged campfire must not re-ignite it.
		placed.EntityInside(pos, tx, &round4FlammableEntity{onFire: 100})
		after, ok := tx.Block(pos).(Campfire)
		if !ok || !after.Extinguished {
			t.Fatalf("waterlogged campfire after burning entity = %#v, want Extinguished=true", tx.Block(pos))
		}
	})
}

func TestFixesRound4BeehiveDeepClone(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		tx.SetBlock(ground, Stone{}, nil)
		saveData := map[string]any{"adamant:state": map[string]any{"ticks_in_hive": int32(10)}}
		orig := Beehive{
			HoneyLevel: 3,
			Occupants: []any{
				map[string]any{
					"ActorIdentifier": "minecraft:bee",
					"TicksLeftToStay": int32(100),
					"SaveData":        saveData,
				},
			},
			FlowerPos: map[string]any{"X": int32(1), "Y": int32(64), "Z": int32(2)},
		}

		copied := orig.withContents()
		copiedOcc := copied.Occupants[0].(map[string]any)
		copiedOcc["TicksLeftToStay"] = int32(1)
		copiedOcc["SaveData"].(map[string]any)["adamant:state"].(map[string]any)["ticks_in_hive"] = int32(99)
		if orig.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(100) {
			t.Fatal("withContents shallow-copied occupant map")
		}
		if orig.Occupants[0].(map[string]any)["SaveData"].(map[string]any)["adamant:state"].(map[string]any)["ticks_in_hive"] != int32(10) {
			t.Fatal("withContents shallow-copied nested SaveData map")
		}

		u := &round4Placer{tx: tx}
		if !orig.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Beehive placement failed")
		}
		placed := tx.Block(ground.Side(cube.FaceUp)).(Beehive)
		placed.Occupants[0].(map[string]any)["TicksLeftToStay"] = int32(5)
		placed.FlowerPos["X"] = int32(999)
		if orig.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(100) {
			t.Fatal("UseOnBlock shallow-copied occupant map")
		}
		if orig.FlowerPos["X"] != int32(1) {
			t.Fatal("UseOnBlock shallow-copied FlowerPos map")
		}
	})
}

func TestFixesRound4VineBambooIronDoor(t *testing.T) {
	t.Parallel()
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

	<-w.Exec(func(tx *world.Tx) {
		u := &round4Placer{tx: tx}

		// Vine: drops clean Vines{} and resets attachment bits on placement.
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

		// Bamboo: drops clean Bamboo{} and preserves Thick state when growing from top.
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

		// IronDoor: resets Top/Open/Right on placement and drops clean IronDoor{} when unsupported.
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
