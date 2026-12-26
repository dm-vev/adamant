package item_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFixesRound5BowInfinityTippedArrowConsumed(t *testing.T) {
	cases := []struct {
		name        string
		arrow       item.Stack
		wantConsume bool
		wantPickup  bool
	}{
		{
			name:        "untipped arrow not consumed with infinity",
			arrow:       item.NewStack(item.Arrow{}, 1),
			wantConsume: false,
			wantPickup:  false,
		},
		{
			name:        "tipped arrow consumed with infinity",
			arrow:       item.NewStack(item.Arrow{Tip: potion.Swiftness()}, 1),
			wantConsume: true,
			wantPickup:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var conf world.ArrowSpawnConfig
			registry := world.EntityRegistryConfig{Arrow: func(opts world.EntitySpawnOpts, got world.ArrowSpawnConfig) *world.EntityHandle {
				conf = got
				return opts.New(arrowTestEntityType{}, arrowTestEntityConfig{})
			}}.New([]world.EntityType{arrowTestEntityType{}})
			w := world.Config{Synchronous: true, Entities: registry}.New()
			t.Cleanup(func() { _ = w.Close() })

			releaser := &arrowTestReleaser{
				rotation: cube.Rotation{90, 0},
				held:     item.NewStack(item.Bow{}, 1).WithEnchantments(item.NewEnchantment(enchantment.Infinity, 1)),
			}
			ctx := &item.UseContext{FirstFunc: func(match func(item.Stack) bool) (item.Stack, bool) {
				return tc.arrow, match(tc.arrow)
			}}
			w.Do(func(tx *world.Tx) {
				item.Bow{}.Release(releaser, tx, ctx, time.Second)
			})
			consumed := len(ctx.ConsumedItems) > 0
			if consumed != tc.wantConsume {
				t.Fatalf("consumed = %v, want %v (items=%#v)", consumed, tc.wantConsume, ctx.ConsumedItems)
			}
			if conf.ObtainArrowOnPickup != tc.wantPickup {
				t.Fatalf("ObtainArrowOnPickup = %v, want %v", conf.ObtainArrowOnPickup, tc.wantPickup)
			}
		})
	}
}

func TestFixesRound5ShearsNilUserVerticalFace(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	for _, face := range []cube.Face{cube.FaceUp, cube.FaceDown} {
		w.Do(func(tx *world.Tx) {
			pos := cube.Pos{0, 64, 0}
			tx.SetBlock(pos, block.Pumpkin{}, nil)
			ctx := &item.UseContext{}
			if !(item.Shears{}).UseOnBlock(pos, face, mgl64.Vec3{}, tx, nil, ctx) {
				t.Fatalf("Shears.UseOnBlock with nil user on %v returned false", face)
			}
			pumpkin, ok := tx.Block(pos).(block.Pumpkin)
			if !ok || !pumpkin.Carved {
				t.Fatalf("block after carving with nil user on %v = %#v, want carved pumpkin", face, tx.Block(pos))
			}
		})
	}
}
