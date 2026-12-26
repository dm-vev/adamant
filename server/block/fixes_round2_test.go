package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestStatefulBlocksDropCleanItems(t *testing.T) {
	cases := []struct {
		name  string
		block block.Breakable
		check func(t *testing.T, dropped world.Item)
	}{
		{
			name:  "button clears pressed and facing",
			block: block.Button{Type: block.WoodButton(), Facing: cube.FaceNorth, Pressed: true},
			check: func(t *testing.T, dropped world.Item) {
				b, ok := dropped.(block.Button)
				if !ok || b.Pressed || b.Facing != 0 || b.Type != block.WoodButton() {
					t.Fatalf("dropped button = %#v, want clean wood button", dropped)
				}
			},
		},
		{
			name:  "target clears signal",
			block: block.Target{Signal: 12},
			check: func(t *testing.T, dropped world.Item) {
				tg, ok := dropped.(block.Target)
				if !ok || tg.Signal != 0 {
					t.Fatalf("dropped target = %#v, want Signal=0", dropped)
				}
			},
		},
		{
			name:  "comparator clears output, powered, lit, subtract, facing",
			block: block.RedstoneComparator{Facing: cube.East, Subtract: true, Powered: true, Lit: true, Output: 11},
			check: func(t *testing.T, dropped world.Item) {
				c, ok := dropped.(block.RedstoneComparator)
				if !ok || c != (block.RedstoneComparator{}) {
					t.Fatalf("dropped comparator = %#v, want zero RedstoneComparator", dropped)
				}
			},
		},
		{
			name:  "bell clears ringing and powered state",
			block: block.Bell{Attach: block.HangingBellAttachment(), Facing: cube.South, Powered: true},
			check: func(t *testing.T, dropped world.Item) {
				b, ok := dropped.(block.Bell)
				if !ok || b != (block.Bell{}) {
					t.Fatalf("dropped bell = %#v, want zero Bell", dropped)
				}
			},
		},
		{
			name:  "repeater clears powered, locked, delay, facing",
			block: block.RedstoneRepeater{Facing: cube.West, Delay: 3, Powered: true, Locked: true},
			check: func(t *testing.T, dropped world.Item) {
				r, ok := dropped.(block.RedstoneRepeater)
				if !ok || r != (block.RedstoneRepeater{}) {
					t.Fatalf("dropped repeater = %#v, want zero RedstoneRepeater", dropped)
				}
			},
		},
		{
			name:  "tripwire hook clears attached, powered, facing",
			block: block.TripwireHook{Facing: cube.North, Attached: true, Powered: true},
			check: func(t *testing.T, dropped world.Item) {
				h, ok := dropped.(block.TripwireHook)
				if !ok || h != (block.TripwireHook{}) {
					t.Fatalf("dropped tripwire hook = %#v, want zero TripwireHook", dropped)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drops := tc.block.BreakInfo().Drops(nil, nil)
			if len(drops) != 1 {
				t.Fatalf("got %d drops, want 1", len(drops))
			}
			tc.check(t, drops[0].Item())
		})
	}
}

func TestZeroValueContainersDoNotPanic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		var d block.Dropper
		d.AddViewer(nil, tx, pos)
		d.RemoveViewer(nil, tx, pos)
		d.BreakInfo().BreakHandler(pos, tx, nil)
		d.ScheduledTick(pos, tx, nil)

		var disp block.Dispenser
		disp.AddViewer(nil, tx, pos)
		disp.RemoveViewer(nil, tx, pos)
		disp.BreakInfo().BreakHandler(pos, tx, nil)
		disp.ScheduledTick(pos, tx, nil)

		var h block.Hopper
		h.AddViewer(nil, tx, pos)
		h.RemoveViewer(nil, tx, pos)
		h.BreakInfo().BreakHandler(pos, tx, nil)

		// Crafter firing into a zero-value container (nil inventory) must not panic.
		tx.SetBlock(pos.Side(cube.FaceEast), block.Dropper{}, nil)
		crafter := block.NewCrafter()
		crafter.Facing = cube.FaceEast
		_ = crafter.Inventory(tx, pos).SetItem(0, item.NewStack(block.Log{Wood: block.OakWood()}, 1))
		tx.SetBlock(pos, crafter, nil)
		crafter.ScheduledTick(pos, tx, nil)
	})
}

func TestDispenserPowderSnowBlockedByWall(t *testing.T) {
	dt := newDispenserTest(t, cube.FaceEast)
	powderBucket := item.NewStack(item.Bucket{Content: item.SolidBucketContent(block.PowderSnow{})}, 1)
	dt.dispense(func(tx *world.Tx, front cube.Pos) {
		tx.SetBlock(front, block.Stone{}, nil)
		tx.SetBlock(front.Side(cube.FaceEast), block.Air{}, nil)
	}, powderBucket)
	<-dt.w.Exec(func(tx *world.Tx) {
		front := dt.pos.Side(cube.FaceEast)
		if _, isStone := tx.Block(front).(block.Stone); !isStone {
			t.Fatalf("wall block changed to %T", tx.Block(front))
		}
		if _, isPowder := tx.Block(front.Side(cube.FaceEast)).(block.PowderSnow); isPowder {
			t.Fatal("dispenser placed powder snow through a solid 1-block wall")
		}
	})
}

type bannerUser struct {
	held item.Stack
}

func (*bannerUser) Close() error                          { return nil }
func (*bannerUser) H() *world.EntityHandle                { return nil }
func (*bannerUser) Position() mgl64.Vec3                  { return mgl64.Vec3{} }
func (*bannerUser) Rotation() cube.Rotation               { return cube.Rotation{} }
func (u *bannerUser) HeldItems() (item.Stack, item.Stack) { return u.held, item.Stack{} }
func (u *bannerUser) SetHeldItems(main, _ item.Stack)     { u.held = main }
func (*bannerUser) UsingItem() bool                       { return false }
func (*bannerUser) ReleaseItem()                          {}
func (*bannerUser) UseItem()                              {}

func TestCauldronWashesSingleBannerFromStack(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		cauldron := block.Cauldron{FillLevel: 6, Liquid: block.CauldronWater}
		tx.SetBlock(pos, cauldron, nil)
		banner := block.Banner{
			Colour: item.ColourWhite(),
			Patterns: []block.BannerPatternLayer{
				{Type: block.StripeBottomBannerPattern(), Colour: item.ColourRed()},
				{Type: block.StripeTopBannerPattern(), Colour: item.ColourBlue()},
			},
		}
		user := &bannerUser{held: item.NewStack(banner, 16)}
		ctx := &item.UseContext{}
		if !cauldron.Activate(pos, cube.FaceUp, tx, user, ctx) {
			t.Fatal("cauldron did not wash banner")
		}
		gotCauldron := tx.Block(pos).(block.Cauldron)
		if gotCauldron.FillLevel != 5 {
			t.Fatalf("cauldron FillLevel = %d, want 5", gotCauldron.FillLevel)
		}
		if ctx.ReplaceHeldItem {
			t.Fatal("expected single cleaned banner returned as NewItem with CountSub=1, not ReplaceHeldItem on stack of 16")
		}
		if ctx.CountSub != 1 {
			t.Fatalf("CountSub = %d, want 1", ctx.CountSub)
		}
		cleaned, ok := ctx.NewItem.Item().(block.Banner)
		if !ok || ctx.NewItem.Count() != 1 || len(cleaned.Patterns) != 1 {
			t.Fatalf("NewItem = %v (patterns=%d), want 1 banner with 1 pattern", ctx.NewItem, len(cleaned.Patterns))
		}
		orig, _ := user.held.Item().(block.Banner)
		if len(orig.Patterns) != 2 {
			t.Fatalf("original stack banner patterns mutated to %d, want 2", len(orig.Patterns))
		}
	})
}
