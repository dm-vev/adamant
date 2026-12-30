package item

import (
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// FishingRod is a tool used to fish items and entities out of water.
type FishingRod struct{}

// MaxCount ...
func (FishingRod) MaxCount() int {
	return 1
}

// DurabilityInfo ...
func (FishingRod) DurabilityInfo() DurabilityInfo {
	return DurabilityInfo{
		MaxDurability: 64,
		BrokenItem:    simpleItem(Stack{}),
	}
}

// Use ports FishingRodItem.use: a cast hook is retrieved, wearing the rod
// down by what FishingHook.retrieve returns, otherwise a hook is cast.
func (FishingRod) Use(tx *world.Tx, user User, ctx *UseContext) bool {
	fisher, ok := user.(FishingUser)
	if !ok {
		return false
	}
	pitch := 0.4 / (rand.Float64()*0.4 + 0.8)
	if fisher.IsFishing() {
		ctx.DamageItem(fisher.StopFishing(tx, true))
		tx.PlaySound(user.Position(), sound.Custom{Name: "entity.fishing_bobber.retrieve", Volume: 1.0, Pitch: pitch})
		return true
	}
	main, off := user.HeldItems()
	rod := main
	if _, ok := rod.Item().(FishingRod); !ok {
		rod = off
	}
	if fisher.StartFishing(tx, rod) {
		tx.PlaySound(user.Position(), sound.Custom{Name: "entity.fishing_bobber.throw", Volume: 0.5, Pitch: pitch})
		return true
	}
	return false
}

// EnchantmentValue ...
func (FishingRod) EnchantmentValue() int {
	return 1
}

// EncodeItem ...
func (FishingRod) EncodeItem() (name string, meta int16) {
	return "minecraft:fishing_rod", 0
}
