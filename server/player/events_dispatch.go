package player

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func (p *Player) txEvents() *event.Bus {
	if p.tx.Closed() {
		return nil
	}
	return p.tx.Events()
}

func hasPlayerEventListeners[E any](p *Player) (playerBus, worldBus *event.Bus, has bool) {
	if pBus := p.eventBus(); pBus != nil && event.HasListeners[E](pBus) {
		playerBus = pBus
	}
	if wBus := p.txEvents(); wBus != nil && event.HasListeners[E](wBus) {
		worldBus = wBus
	}
	return playerBus, worldBus, playerBus != nil || worldBus != nil
}

func emitPlayerEvent[E any](pBus, wBus *event.Bus, ev *E) bool {
	// Emit handles a nil bus and reports the final cancellation state. World
	// monitors must still see events cancelled by the player bus.
	if wBus == nil {
		return event.Emit(pBus, ev)
	}
	if pBus != nil {
		event.Emit(pBus, ev)
	}
	return event.Emit(wBus, ev)
}

func (p *Player) dispatchQuitEvent() {
	if pBus, wBus, has := hasPlayerEventListeners[QuitEvent](p); has {
		ev := QuitEvent{Player: p, Tx: p.tx}
		emitPlayerEvent(pBus, wBus, &ev)
	}
}

func (p *Player) dispatchMoveEvent(from, to mgl64.Vec3, oldRot, newRot cube.Rotation, pBus, wBus *event.Bus, hasBus bool) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleMove(ctx, to, newRot)
		cancelled = ctx.Cancelled()
	}
	if !hasBus {
		return !cancelled
	}
	ev := MoveEvent{Player: p, Tx: p.tx, From: from, To: to, OldRot: oldRot, NewRot: newRot}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchTeleportEvent(pos mgl64.Vec3) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleTeleport(ctx, pos)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[TeleportEvent](p)
	if !has {
		return !cancelled
	}
	ev := TeleportEvent{Player: p, Tx: p.tx, From: p.Position(), To: pos}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchChatEvent(message *string) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleChat(ctx, message)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ChatEvent](p)
	if !has {
		return !cancelled
	}
	ev := ChatEvent{Player: p, Tx: p.tx, Message: *message}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*message = ev.Message
	return ok
}

func (p *Player) dispatchBlockBreakEvent(pos cube.Pos, b world.Block, drops *[]item.Stack, xp *int) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleBlockBreak(ctx, pos, drops, xp)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[BlockBreakEvent](p)
	if !has {
		return !cancelled
	}
	ev := BlockBreakEvent{Player: p, Tx: p.tx, Pos: pos, Block: b, Drops: *drops, XP: *xp}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*drops, *xp = ev.Drops, ev.XP
	return ok
}

func (p *Player) dispatchBlockPlaceEvent(pos cube.Pos, b world.Block) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleBlockPlace(ctx, pos, b)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[BlockPlaceEvent](p)
	if !has {
		return !cancelled
	}
	ev := BlockPlaceEvent{Player: p, Tx: p.tx, Pos: pos, Block: b}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchAttackEntityEvent(target world.Entity, force, height *float64, critical *bool) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleAttackEntity(ctx, target, force, height, critical)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[AttackEntityEvent](p)
	if !has {
		return !cancelled
	}
	ev := AttackEntityEvent{Player: p, Tx: p.tx, Target: target, Force: *force, Height: *height, Critical: *critical}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*force, *height, *critical = ev.Force, ev.Height, ev.Critical
	return ok
}

func (p *Player) dispatchHurtEvent(damage *float64, immune bool, immunity *time.Duration, src world.DamageSource) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleHurt(ctx, damage, immune, immunity, src)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[HurtEvent](p)
	if !has {
		return !cancelled
	}
	ev := HurtEvent{Player: p, Tx: p.tx, Damage: *damage, Immune: immune, AttackImmunity: *immunity, Source: src}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*damage, *immunity = ev.Damage, ev.AttackImmunity
	return ok
}

func (p *Player) dispatchDeathEvent(src world.DamageSource, keepInv bool) bool {
	pBus, wBus, has := hasPlayerEventListeners[DeathEvent](p)
	if !has {
		return keepInv
	}
	ev := DeathEvent{Player: p, Tx: p.tx, Source: src, KeepInventory: keepInv}
	emitPlayerEvent(pBus, wBus, &ev)
	return ev.KeepInventory
}

// dispatchItemUseEvent also reports whether a callback could have changed the held items.
func (p *Player) dispatchItemUseEvent(held item.Stack) (allowed, observed bool) {
	cancelled := false
	observed = !p.hasNopHandler()
	if observed {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemUse(ctx)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ItemUseEvent](p)
	if !has {
		return !cancelled, observed
	}
	ev := ItemUseEvent{Player: p, Tx: p.tx, Item: held}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev), true
}

func (p *Player) dispatchCommandEvent(command cmd.Command, args []string) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleCommandExecution(ctx, command, args)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[CommandEvent](p)
	if !has {
		return !cancelled
	}
	ev := CommandEvent{Player: p, Tx: p.tx, Command: command, Args: args}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchDropEvent(s item.Stack) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemDrop(ctx, s)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[DropEvent](p)
	if !has {
		return !cancelled
	}
	ev := DropEvent{Player: p, Tx: p.tx, Item: s}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchToggleSprintEvent(sprinting bool) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleToggleSprint(ctx, sprinting)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ToggleSprintEvent](p)
	if !has {
		return !cancelled
	}
	ev := ToggleSprintEvent{Player: p, Tx: p.tx, Sprinting: sprinting}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchToggleSneakEvent(sneaking bool) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleToggleSneak(ctx, sneaking)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ToggleSneakEvent](p)
	if !has {
		return !cancelled
	}
	ev := ToggleSneakEvent{Player: p, Tx: p.tx, Sneaking: sneaking}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchRespawnEvent(pos *mgl64.Vec3, w **world.World) {
	p.Handler().HandleRespawn(p, pos, w)
	pBus, wBus, has := hasPlayerEventListeners[RespawnEvent](p)
	if !has {
		return
	}
	ev := RespawnEvent{Player: p, Tx: p.tx, Position: *pos, World: *w}
	emitPlayerEvent(pBus, wBus, &ev)
	*pos = ev.Position
	if ev.World != nil {
		*w = ev.World
	}
}

func (p *Player) dispatchItemUseOnBlockEvent(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemUseOnBlock(ctx, pos, face, clickPos)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ItemUseOnBlockEvent](p)
	if !has {
		return !cancelled
	}
	held, _ := p.HeldItems()
	ev := ItemUseOnBlockEvent{Player: p, Tx: p.tx, Pos: pos, Face: face, ClickPos: clickPos, Item: held}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchItemUseOnEntityEvent(e world.Entity) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemUseOnEntity(ctx, e)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ItemUseOnEntityEvent](p)
	if !has {
		return !cancelled
	}
	held, _ := p.HeldItems()
	ev := ItemUseOnEntityEvent{Player: p, Tx: p.tx, Entity: e, Item: held}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchItemPickupEvent(s *item.Stack) bool {
	cancelled := false
	if !p.hasNopHandler() {
		// Only a custom handler needs an address that may escape.
		picked := *s
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemPickup(ctx, &picked)
		*s = picked
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ItemPickupEvent](p)
	if !has {
		return !cancelled
	}
	ev := ItemPickupEvent{Player: p, Tx: p.tx, Item: *s}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*s = ev.Item
	return ok
}

func (p *Player) dispatchItemConsumeEvent(s item.Stack) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleItemConsume(ctx, s)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ItemConsumeEvent](p)
	if !has {
		return !cancelled
	}
	ev := ItemConsumeEvent{Player: p, Tx: p.tx, Item: s}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchHealEvent(health *float64, src world.HealingSource) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleHeal(ctx, health, src)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[HealEvent](p)
	if !has {
		return !cancelled
	}
	ev := HealEvent{Player: p, Tx: p.tx, Health: *health, Source: src}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*health = ev.Health
	return ok
}

func (p *Player) dispatchFoodLossEvent(from int, to *int) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleFoodLoss(ctx, from, to)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[FoodLossEvent](p)
	if !has {
		return !cancelled
	}
	ev := FoodLossEvent{Player: p, Tx: p.tx, From: from, To: *to}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*to = ev.To
	return ok
}

func (p *Player) dispatchExperienceGainEvent(amount *int) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleExperienceGain(ctx, amount)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[ExperienceGainEvent](p)
	if !has {
		return !cancelled
	}
	ev := ExperienceGainEvent{Player: p, Tx: p.tx, Amount: *amount}
	if cancelled {
		ev.Cancel()
	}
	ok := emitPlayerEvent(pBus, wBus, &ev)
	*amount = ev.Amount
	return ok
}

func (p *Player) dispatchHeldSlotChangeEvent(from, to int) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleHeldSlotChange(ctx, from, to)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[HeldSlotChangeEvent](p)
	if !has {
		return !cancelled
	}
	ev := HeldSlotChangeEvent{Player: p, Tx: p.tx, From: from, To: to}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchWorldChangeEvent(before, after *world.World) {
	p.Handler().HandleChangeWorld(p, before, after)
	pBus, wBus, has := hasPlayerEventListeners[WorldChangeEvent](p)
	if !has {
		return
	}
	ev := WorldChangeEvent{Player: p, Tx: p.tx, Before: before, After: after}
	emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchSignEditEvent(pos cube.Pos, frontSide bool, oldText, newText string) bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandleSignEdit(ctx, pos, frontSide, oldText, newText)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[SignEditEvent](p)
	if !has {
		return !cancelled
	}
	ev := SignEditEvent{Player: p, Tx: p.tx, Pos: pos, FrontSide: frontSide, OldText: oldText, NewText: newText}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}

func (p *Player) dispatchPunchAirEvent() bool {
	cancelled := false
	if !p.hasNopHandler() {
		ctx := NewEventContext(p.tx, p)
		p.Handler().HandlePunchAir(ctx)
		cancelled = ctx.Cancelled()
	}
	pBus, wBus, has := hasPlayerEventListeners[PunchAirEvent](p)
	if !has {
		return !cancelled
	}
	ev := PunchAirEvent{Player: p, Tx: p.tx}
	if cancelled {
		ev.Cancel()
	}
	return emitPlayerEvent(pBus, wBus, &ev)
}
