package world

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// regionHandler is the Handler of a world as regions call it: each call
// holds the shared lock, so that a Handler is never called by two regions
// at once.
type regionHandler struct {
	h Handler
}

func (r regionHandler) HandleLiquidFlow(ctx *Context, from, into cube.Pos, liquid Liquid, replaced Block) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleLiquidFlow(ctx, from, into, liquid, replaced)
}

func (r regionHandler) HandleLiquidDecay(ctx *Context, pos cube.Pos, before, after Liquid) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleLiquidDecay(ctx, pos, before, after)
}

func (r regionHandler) HandleLiquidHarden(ctx *Context, hardenedPos cube.Pos, liquidHardened, otherLiquid, newBlock Block) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleLiquidHarden(ctx, hardenedPos, liquidHardened, otherLiquid, newBlock)
}

func (r regionHandler) HandleSound(ctx *Context, s Sound, pos mgl64.Vec3) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleSound(ctx, s, pos)
}

func (r regionHandler) HandleFireSpread(ctx *Context, from, to cube.Pos) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleFireSpread(ctx, from, to)
}

func (r regionHandler) HandleBlockBurn(ctx *Context, pos cube.Pos) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleBlockBurn(ctx, pos)
}

func (r regionHandler) HandleCropTrample(ctx *Context, pos cube.Pos) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleCropTrample(ctx, pos)
}

func (r regionHandler) HandleLeavesDecay(ctx *Context, pos cube.Pos) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleLeavesDecay(ctx, pos)
}

func (r regionHandler) HandlePortalCreate(ctx *Context, portalType Dimension, positions []cube.Pos) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandlePortalCreate(ctx, portalType, positions)
}

func (r regionHandler) HandlePortalActivate(ctx *Context, portalType Dimension, positions []cube.Pos) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandlePortalActivate(ctx, portalType, positions)
}

func (r regionHandler) HandleEntitySpawn(tx *Tx, e Entity) {
	tx.lockShared()
	defer tx.unlockShared()
	r.h.HandleEntitySpawn(tx, e)
}

func (r regionHandler) HandleEntityDespawn(tx *Tx, e Entity) {
	tx.lockShared()
	defer tx.unlockShared()
	r.h.HandleEntityDespawn(tx, e)
}

func (r regionHandler) HandleExplosion(ctx *Context, src ExplosionSource, entities *[]Entity, blocks *[]cube.Pos, itemDropChance *float64, spawnFire *bool) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleExplosion(ctx, src, entities, blocks, itemDropChance, spawnFire)
}

func (r regionHandler) HandleRedstoneUpdate(ctx *Context, update RedstoneUpdate) {
	ctx.lockShared()
	defer ctx.unlockShared()
	r.h.HandleRedstoneUpdate(ctx, update)
}

func (r regionHandler) HandleClose(tx *Tx) {
	tx.lockShared()
	defer tx.unlockShared()
	r.h.HandleClose(tx)
}
