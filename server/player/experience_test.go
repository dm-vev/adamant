package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
)

type cancelXPHandler struct{ NopHandler }

func (cancelXPHandler) HandleExperienceGain(ctx *Context, _ *int) { ctx.Cancel() }

func TestCollectExperienceNoInfiniteMendingLoop(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		p.Handle(cancelXPHandler{})
		damaged := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Mending, 1)).
			Damage(50)
		p.SetHeldItems(damaged, item.Stack{})
		if !p.CollectExperience(10) {
			t.Fatal("CollectExperience returned false after mending even though AddExperience returned 0 (infinite loop dupe)")
		}
		heldAfter, _ := p.HeldItems()
		if heldAfter.Durability() <= damaged.Durability() {
			t.Fatalf("expected item to be mended: %d -> %d", damaged.Durability(), heldAfter.Durability())
		}
	})
}
