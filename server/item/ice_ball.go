package item

import (
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// IceBallProjectile is the optional factory hook wired by entity registration
// to spawn a thrown ice ball projectile. Until wired, IceBall.Use returns false
// without consuming the item.
var IceBallProjectile func(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle

// IceBall is a throwable projectile item introduced in Deep Freeze (Bedrock 1.26.70 / Java 26.4).
type IceBall struct{}

// MaxCount matches Bedrock v2259 minecraft:max_stack_size (16).
func (IceBall) MaxCount() int {
	return 16
}

// Use launches an ice ball projectile when IceBallProjectile is registered.
func (IceBall) Use(tx *world.Tx, user User, ctx *UseContext) bool {
	if IceBallProjectile == nil {
		return false
	}
	opts := throwOpts(user, 0, 1.5, 1)
	tx.AddEntity(IceBallProjectile(opts, user))
	tx.PlaySound(user.Position(), sound.ItemThrow{})

	ctx.SubtractFromCount(1)
	return true
}

// EncodeItem returns the Bedrock/Java item identifier for the ice ball.
func (IceBall) EncodeItem() (name string, meta int16) {
	return "minecraft:ice_ball", 0
}
