package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type placementTestUser struct {
	pistonTestUser
	tx    *world.Tx
	allow func(cube.Pos) bool
}

func (u *placementTestUser) PlaceBlock(pos cube.Pos, b world.Block, ctx *item.UseContext) {
	if u.allow != nil && !u.allow(pos) {
		return
	}
	u.tx.SetBlock(pos, b, nil)
	ctx.CountSub++
}

func TestTwoBlockPlantAndStrawBedPlacementCountAndRollback(t *testing.T) {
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

				// Placing both halves consumes one item.
				ctx := &item.UseContext{}
				u := &placementTestUser{tx: tx}
				if !tc.place(tx, ground, u, ctx) || ctx.CountSub != 1 {
					t.Fatalf("%s: CountSub = %d, want 1", tc.name, ctx.CountSub)
				}

				// Rejecting the second half rolls back the first and consumes nothing.
				tx.SetBlock(firstPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				tx.SetBlock(tc.secondPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				ctx = &item.UseContext{}
				blocked := &placementTestUser{tx: tx, allow: func(pos cube.Pos) bool { return pos != tc.secondPos }}
				if tc.place(tx, ground, blocked, ctx) || ctx.CountSub != 0 {
					t.Fatalf("%s blocked second half: placed with CountSub=%d, want false and 0", tc.name, ctx.CountSub)
				}
				if _, isAir := tx.Block(firstPos).(Air); !isAir {
					t.Fatalf("%s blocked second half: first half left behind as %T", tc.name, tx.Block(firstPos))
				}

				// Rejecting the first half prevents the second placement.
				ctx = &item.UseContext{}
				blockedFirst := &placementTestUser{tx: tx, allow: func(pos cube.Pos) bool { return pos != firstPos }}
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

func TestDoorsAndBedPlacementCountAndRollback(t *testing.T) {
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

				// A Placer consumes one item for both halves.
				ctx := &item.UseContext{}
				u := &placementTestUser{tx: tx}
				if !tc.place(tx, ground, u, ctx) || ctx.CountSub != 1 {
					t.Fatalf("%s: CountSub = %d, want 1", tc.name, ctx.CountSub)
				}

				// Placement without a Placer leaves the count unchanged.
				tx.SetBlock(tc.firstPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				tx.SetBlock(tc.secondPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				ctx = &item.UseContext{}
				tc.place(tx, ground, &pistonTestUser{}, ctx)
				if ctx.CountSub != 0 {
					t.Fatalf("%s non-Placer: CountSub = %d, want 0", tc.name, ctx.CountSub)
				}

				// Rejecting the second half rolls back the first and consumes nothing.
				tx.SetBlock(tc.firstPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				tx.SetBlock(tc.secondPos, nil, &world.SetOpts{DisableBlockUpdates: true})
				ctx = &item.UseContext{}
				blockedSecond := &placementTestUser{tx: tx, allow: func(pos cube.Pos) bool { return pos != tc.secondPos }}
				if tc.place(tx, ground, blockedSecond, ctx) || ctx.CountSub != 0 {
					t.Fatalf("%s blocked second half: placed with CountSub=%d, want false and 0", tc.name, ctx.CountSub)
				}
				if _, isAir := tx.Block(tc.firstPos).(Air); !isAir {
					t.Fatalf("%s blocked second half: first half left behind as %T", tc.name, tx.Block(tc.firstPos))
				}

				// Rejecting the first half prevents the second placement.
				ctx = &item.UseContext{}
				blockedFirst := &placementTestUser{tx: tx, allow: func(pos cube.Pos) bool { return pos != tc.firstPos }}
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
