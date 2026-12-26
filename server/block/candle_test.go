package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
)

func init() {
	world.DefaultBlockRegistry.Finalize()
}

func worldFinaliseBlockRegistry() {
	world.DefaultBlockRegistry.Finalize()
}

type candleTestUser struct {
	pistonTestUser
	held item.Stack
}

func (u *candleTestUser) HeldItems() (item.Stack, item.Stack) { return u.held, item.Stack{} }

func TestCandleIgnitePreservesAdditionalCandles(t *testing.T) {
	t.Parallel()
	w := world.Config{Generator: world.NopGenerator{}, Provider: world.NopProvider{}}.New()
	defer w.Close()

	pos := cube.Pos{0, 64, 0}

	done := w.Exec(func(tx *world.Tx) {
		original := Candle{AdditionalCandles: 3, Coloured: true, Colour: item.ColourRed()}
		tx.SetBlock(pos, original, nil)

		if ok := (Candle{}).Ignite(pos, tx, nil); !ok {
			t.Fatalf("expected ignite to succeed")
		}

		blk, ok := tx.Block(pos).(Candle)
		if !ok {
			t.Fatalf("expected candle block, got %T", tx.Block(pos))
		}
		if !blk.Lit {
			t.Fatalf("expected candle to be lit after ignition")
		}
		if blk.AdditionalCandles != original.AdditionalCandles {
			t.Fatalf("expected additional candles to be preserved, got %d", blk.AdditionalCandles)
		}
		if blk.Coloured != original.Coloured {
			t.Fatalf("expected coloured state to be preserved")
		}
		if blk.Colour != original.Colour {
			t.Fatalf("expected colour to be preserved, got %v", blk.Colour)
		}
	})

	<-done
}

func TestCandleSplashPreservesAdditionalCandles(t *testing.T) {
	t.Parallel()
	w := world.Config{Generator: world.NopGenerator{}, Provider: world.NopProvider{}}.New()
	defer w.Close()

	pos := cube.Pos{0, 64, 0}

	done := w.Exec(func(tx *world.Tx) {
		original := Candle{AdditionalCandles: 2, Lit: true}
		tx.SetBlock(pos, original, nil)

		(Candle{}).Splash(tx, pos)

		blk, ok := tx.Block(pos).(Candle)
		if !ok {
			t.Fatalf("expected candle block, got %T", tx.Block(pos))
		}
		if blk.Lit {
			t.Fatalf("expected candle to be extinguished after splash")
		}
		if blk.AdditionalCandles != original.AdditionalCandles {
			t.Fatalf("expected additional candles to be preserved, got %d", blk.AdditionalCandles)
		}
	})

	<-done
}

func TestCandleActivateFireAspectExtinguishesLitCandle(t *testing.T) {
	t.Parallel()
	w := world.Config{Generator: world.NopGenerator{}, Provider: world.NopProvider{}}.New()
	defer w.Close()

	pos := cube.Pos{0, 64, 0}
	user := &candleTestUser{held: item.NewStack(item.Sword{Tier: item.ToolTierWood}, 1).WithEnchantments(item.NewEnchantment(enchantment.FireAspect, 1))}
	<-w.Exec(func(tx *world.Tx) {
		candle := Candle{Lit: true}
		tx.SetBlock(pos, candle, nil)
		ctx := &item.UseContext{}
		if !candle.Activate(pos, cube.FaceUp, tx, user, ctx) {
			t.Fatal("expected lit candle activation to succeed")
		}
		if ctx.Damage != 0 {
			t.Fatalf("unexpected durability damage: %d", ctx.Damage)
		}
		if tx.Block(pos).(Candle).Lit {
			t.Fatal("expected candle to be extinguished")
		}
	})
}

func TestCandleActivateNilUserExtinguishes(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	pos := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		candle := Candle{Lit: true}
		tx.SetBlock(pos, candle, nil)
		if !candle.Activate(pos, cube.FaceUp, tx, nil, &item.UseContext{}) {
			t.Fatal("expected lit candle activation with nil user to succeed")
		}
		if tx.Block(pos).(Candle).Lit {
			t.Fatal("expected candle to be extinguished when activated with nil user")
		}
		unlit := Candle{Lit: false}
		tx.SetBlock(pos, unlit, nil)
		if unlit.Activate(pos, cube.FaceUp, tx, nil, &item.UseContext{}) {
			t.Fatal("expected unlit candle activation with nil user to return false")
		}
	})
}

func TestComposterActivateNilUserNoPanic(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	pos := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		c := Composter{Level: 0}
		tx.SetBlock(pos, c, nil)
		if c.Activate(pos, cube.FaceUp, tx, nil, &item.UseContext{}) {
			t.Fatal("expected composter Activate with nil user to return false")
		}
		if !c.Fill(item.NewStack(WheatSeeds{}, 1), pos, tx) {
			t.Fatal("expected composter Fill to succeed with wheat seeds")
		}
		if got := tx.Block(pos).(Composter).Level; got != 1 {
			t.Fatalf("expected composter level 1 after Fill, got %d", got)
		}
	})
}
