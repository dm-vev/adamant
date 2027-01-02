package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
)

func TestAllayWantsToPickUp(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	red := item.NewStack(item.Dye{Colour: item.ColourRed()}, 1)
	blue := item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1)
	water := item.NewStack(item.Potion{Type: potion.Water()}, 1)
	awkward := item.NewStack(item.Potion{Type: potion.Awkward()}, 1)
	air := item.NewStack(block.Air{}, 1)
	empty := item.Stack{}
	mustDo(t, w, func(tx *world.Tx) {
		for _, tc := range []struct {
			name             string
			held, drop, slot item.Stack
			want             bool
		}{
			{"empty hand", empty, red, empty, false},
			{"empty drop", red, empty, empty, false},
			{"air in hand", air, air, empty, false},
			{"different dyes", red, blue, empty, false},
			{"same potion", water, water, empty, true},
			{"different potion metadata", water, awkward, empty, false},
			{"named drop", red, red.WithCustomName("rose"), empty, true},
			{"incompatible inventory", red, red.WithCustomName("rose"), red, false},
			{"room for one", red, red, red.Grow(62), true},
			{"full inventory", red, red, red.Grow(63), false},
		} {
			b := allayBehaviour{held: tc.held, inventory: tc.slot}
			if got := b.wantsToPickUp(tx, tc.drop); got != tc.want {
				t.Errorf("%s: wantsToPickUp = %t, want %t", tc.name, got, tc.want)
			}
		}
		if err := w.SetGameRule("mob_griefing", false); err != nil {
			t.Error(err)
		}
		b := allayBehaviour{held: red}
		if b.wantsToPickUp(tx, red) {
			t.Error("allay wanted a matching item with mob griefing disabled")
		}
	})
}
