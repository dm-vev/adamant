package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type round5SoundViewer struct {
	world.NopViewer
	sounds []world.Sound
}

func (v *round5SoundViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.sounds = append(v.sounds, s)
}

func TestFixesRound5DoorsAndBedPlacementCountAndRollback(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		place     func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool
		firstPos  cube.Pos
		secondPos cube.Pos
	}{
		{
			name: "wood_door",
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (WoodDoor{Wood: OakWood()}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			firstPos:  cube.Pos{0, 65, 0},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name: "iron_door",
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (IronDoor{}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			firstPos:  cube.Pos{0, 65, 0},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name: "copper_door",
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (CopperDoor{}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			firstPos:  cube.Pos{0, 65, 0},
			secondPos: cube.Pos{0, 66, 0},
		},
		{
			name: "bed",
			place: func(tx *world.Tx, ground cube.Pos, u item.User, ctx *item.UseContext) bool {
				return (Bed{Colour: item.ColourRed()}).UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, ctx)
			},
			// Bed places head (sidePos) first, then foot (pos).
			firstPos:  cube.Pos{0, 65, 1},
			secondPos: cube.Pos{0, 65, 0},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
			t.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				ground := cube.Pos{0, 64, 0}
				tx.SetBlock(ground, Stone{}, nil)
				tx.SetBlock(cube.Pos{0, 64, 1}, Stone{}, nil)

				// Successful placement by a Placer consumes exactly 1 item.
				ctx := &item.UseContext{}
				u := &round4Placer{tx: tx}
				if !tc.place(tx, ground, u, ctx) || ctx.CountSub != 1 {
					t.Fatalf("%s: CountSub = %d, want 1", tc.name, ctx.CountSub)
				}

				// Clear and check non-Placer does not unconditionally set CountSub = 1.
				tx.SetBlock(tc.firstPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				tx.SetBlock(tc.secondPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				ctx = &item.UseContext{}
				tc.place(tx, ground, &pistonTestUser{}, ctx)
				if ctx.CountSub != 0 {
					t.Fatalf("%s non-Placer: CountSub = %d, want 0", tc.name, ctx.CountSub)
				}

				// Clear and block second half: first half must roll back and CountSub must be 0.
				tx.SetBlock(tc.firstPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				tx.SetBlock(tc.secondPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				ctx = &item.UseContext{}
				blockedSecond := &round4Placer{tx: tx, allow: func(pos cube.Pos) bool { return pos != tc.secondPos }}
				if tc.place(tx, ground, blockedSecond, ctx) || ctx.CountSub != 0 {
					t.Fatalf("%s blocked second half: placed with CountSub=%d, want false and 0", tc.name, ctx.CountSub)
				}
				if _, isAir := tx.Block(tc.firstPos).(Air); !isAir {
					t.Fatalf("%s blocked second half: first half left behind as %T", tc.name, tx.Block(tc.firstPos))
				}

				// Block first half: second half must not be placed.
				ctx = &item.UseContext{}
				blockedFirst := &round4Placer{tx: tx, allow: func(pos cube.Pos) bool { return pos != tc.firstPos }}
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

func TestFixesRound5VaultAndDispenseShulkerNoAlias(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		tx.SetBlock(ground, Stone{}, nil)
		tx.SetBlock(cube.Pos{1, 64, 0}, Stone{}, nil)
		u := &round4Placer{tx: tx}

		// Vault with populated data must deep-copy data and slices on UseOnBlock.
		srcVault := NewVault()
		srcVault.data.rewarded = []int64{10}
		srcVault.data.toEject = []item.Stack{item.NewStack(item.Diamond{}, 1)}
		srcVault.data.connected = []int64{20}
		if !srcVault.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Vault placement failed")
		}
		placedVault := tx.Block(cube.Pos{0, 65, 0}).(Vault)
		if placedVault.data == srcVault.data {
			t.Fatal("Vault.UseOnBlock aliased data pointer")
		}
		placedVault.data.rewarded[0] = 99
		placedVault.data.toEject[0] = item.NewStack(item.Stick{}, 1)
		placedVault.data.connected[0] = 88
		if srcVault.data.rewarded[0] != 10 || srcVault.data.connected[0] != 20 {
			t.Fatal("Vault.UseOnBlock shallow-copied rewarded/connected slice")
		}
		if _, ok := srcVault.data.toEject[0].Item().(item.Diamond); !ok {
			t.Fatal("Vault.UseOnBlock shallow-copied toEject slice")
		}

		// Zero-value Vault initializes fresh vaultData on UseOnBlock.
		if !(Vault{}).UseOnBlock(cube.Pos{1, 64, 0}, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("zero Vault placement failed")
		}
		if tx.Block(cube.Pos{1, 65, 0}).(Vault).data == nil {
			t.Fatal("zero Vault.UseOnBlock left data nil")
		}

		// dispenseShulkerBox creates a fresh ShulkerBox without aliasing pointers.
		dispPos := cube.Pos{5, 65, 0}
		front := cube.Pos{6, 65, 0}
		tx.SetBlock(front.Side(cube.FaceDown), Stone{}, nil)
		srcBox := NewShulkerBox()
		srcBox.Type = CyanShulkerBox()
		srcBox.CustomName = "Stash"
		_ = srcBox.inventory.SetItem(2, item.NewStack(item.Emerald{}, 4))
		res := dispenseShulkerBox(dispenseSource{
			tx:    tx,
			pos:   dispPos,
			d:     Dispenser{Facing: cube.FaceEast},
			stack: item.NewStack(srcBox, 1),
		})
		if res.unchanged {
			t.Fatal("dispenseShulkerBox failed to place shulker box")
		}
		placedBox, ok := tx.Block(front).(ShulkerBox)
		if !ok {
			t.Fatalf("dispenseShulkerBox placed %T, want ShulkerBox", tx.Block(front))
		}
		if placedBox.inventory == srcBox.inventory || placedBox.progress == srcBox.progress || placedBox.animationStatus == srcBox.animationStatus {
			t.Fatal("dispenseShulkerBox aliased shulker box pointers")
		}
		if placedBox.Type != srcBox.Type || placedBox.CustomName != "Stash" || placedBox.Facing != cube.FaceUp {
			t.Fatalf("placed shulker metadata = (%v, %q, %v), want (%v, %q, %v)", placedBox.Type, placedBox.CustomName, placedBox.Facing, srcBox.Type, "Stash", cube.FaceUp)
		}
		got, _ := placedBox.inventory.Item(2)
		if got.Count() != 4 {
			t.Fatalf("placed shulker slot 2 = %#v, want 4 emeralds", got)
		}
	})
}

func TestFixesRound5GrindstoneDropsCleanAndResetsStanding(t *testing.T) {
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
		dirty := Grindstone{Attach: HangingGrindstoneAttachment(), Facing: cube.East}
		if d := dirty.BreakInfo().Drops(item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1).Item().(item.Tool), nil); len(d) != 1 || d[0].Item() != (Grindstone{}) {
			t.Fatalf("Grindstone BreakInfo drops = %#v, want clean Grindstone{}", d)
		}

		ground := cube.Pos{0, 64, 0}
		pos := ground.Side(cube.FaceUp)
		tx.SetBlock(ground, Stone{}, nil)
		u := &round4Placer{tx: tx}
		if !dirty.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Grindstone placement on floor failed")
		}
		placedG, ok := tx.Block(pos).(Grindstone)
		if !ok || placedG.Attach != StandingGrindstoneAttachment() {
			t.Fatalf("placed Grindstone Attach = %#v, want standing", tx.Block(pos))
		}

		// Wall grindstone losing support drops clean Grindstone{}.
		wallG := Grindstone{Attach: WallGrindstoneAttachment(), Facing: cube.South}
		tx.SetBlock(pos, wallG, &world.SetOpts{DisableBlockUpdates: true})
		dropped = nil
		wallG.NeighbourUpdateTick(pos, pos.Side(cube.FaceNorth), tx)
		if len(dropped) != 1 || dropped[0].Item() != (Grindstone{}) {
			t.Fatalf("Grindstone NeighbourUpdateTick dropped %#v, want clean Grindstone{}", dropped)
		}
	})
}

func TestFixesRound5ChiseledBookshelfEmptySlotReturnsFalse(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 65, 0}
		b := NewChiseledBookshelf()
		b.Facing = cube.North
		tx.SetBlock(pos, b, nil)
		ctx := &item.UseContext{}
		if b.ActivateAt(pos, cube.FaceNorth, mgl64.Vec3{0.5, 0.5, 0}, tx, &pistonTestUser{}, ctx) {
			t.Fatal("ActivateAt on empty slot with non-book should return false")
		}
	})
}

func TestFixesRound5CampfireIgniteNoPrematureSound(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	viewer := &round5SoundViewer{}
	loader := world.NewLoader(2, w, viewer)
	<-w.Exec(func(tx *world.Tx) {
		defer loader.Close(tx)
		pos := cube.Pos{0, 65, 0}
		loader.Move(tx, pos.Vec3())
		loader.Load(tx, 100)

		// Already lit: no sound, returns false.
		lit := Campfire{Type: NormalFire(), Extinguished: false}
		tx.SetBlock(pos, lit, nil)
		if lit.Ignite(pos, tx, nil) {
			t.Fatal("Ignite on lit campfire returned true")
		}
		if len(viewer.sounds) != 0 {
			t.Fatalf("Ignite on lit campfire played sounds: %#v", viewer.sounds)
		}

		// Waterlogged extinguished: no sound, returns false.
		unlit := Campfire{Type: NormalFire(), Extinguished: true}
		tx.SetBlock(pos, Water{Depth: 8, Still: true}, nil)
		tx.SetBlock(pos, unlit, nil)
		if unlit.Ignite(pos, tx, nil) {
			t.Fatal("Ignite on waterlogged campfire returned true")
		}
		if len(viewer.sounds) != 0 {
			t.Fatalf("Ignite on waterlogged campfire played sounds: %#v", viewer.sounds)
		}

		// Dry extinguished: plays sound.Ignite{} and returns true.
		tx.SetLiquid(pos, nil)
		tx.SetBlock(pos, nil, &world.SetOpts{DisableBlockUpdates: true})
		tx.SetBlock(pos, unlit, nil)
		if !unlit.Ignite(pos, tx, nil) {
			t.Fatal("Ignite on dry extinguished campfire returned false")
		}
		if len(viewer.sounds) != 1 {
			t.Fatalf("Ignite on dry campfire played %d sounds, want 1", len(viewer.sounds))
		}
		if _, ok := viewer.sounds[0].(sound.Ignite); !ok {
			t.Fatalf("Ignite sound = %T, want sound.Ignite", viewer.sounds[0])
		}
	})
}
