package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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
