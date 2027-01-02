package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// traderSpeed is the movement speed attribute of 0.7 the trader keeps from
// Mob.
const traderSpeed = .7

func (b *wanderingTraderBehaviour) mobAI() *MobAI { return &b.ai }

func (b *wanderingTraderBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	// Keep the same entity identity so MobAI can reuse its Mob across ticks.
	t, ok := e.living().(*wanderingTrader)
	if !ok {
		t = &wanderingTrader{Ent: e}
	}
	b.trading.tick(tx, e.data.Pos)
	b.tickUsingItem(t, tx)
	b.ai.MovementSpeed, b.ai.EyeHeight = traderSpeed, 1.62
	if b.ai.started {
		return b.ai.Tick(e, t, nil)
	}
	home := b.ai.home
	return b.ai.Tick(e, t, func(m *Mob) {
		// MobAI defaults a zero-value home to noHome on startup. The
		// trader has already distinguished these when loading its state.
		b.ai.home = home
		b.registerGoals(m)
	})
}

// registerGoals ports WanderingTrader.registerGoals.
func (b *wanderingTraderBehaviour) registerGoals(m *Mob) {
	ai := m.AI
	ai.Goals.Add(0, newFloatGoal(m))
	ai.Goals.Add(0, &traderUseItemGoal{trader: b, item: item.NewStack(item.Potion{Type: potion.Invisibility()}, 1), sound: "disappeared",
		canUse: func(m *Mob) bool { return darkOutside(m.tx) && !b.invisible() }})
	ai.Goals.Add(0, &traderUseItemGoal{trader: b, item: item.NewStack(item.Bucket{Content: item.MilkBucketContent()}, 1), sound: "reappeared",
		canUse: func(m *Mob) bool { return brightOutside(m.tx) && b.invisible() }})
	ai.Goals.Add(1, &tradeWithPlayerGoal{goalFlags: goalFlags{GoalJump | GoalMove}, trader: b})
	for _, avoided := range [...]struct {
		isType   func(world.Entity) bool
		distance float64
	}{
		{func(e world.Entity) bool { return zombieClass[e.H().Type().EncodeEntity()] }, 8},
		{entityIs("minecraft:evoker"), 12},
		{entityIs("minecraft:vindicator"), 8},
		{entityIs("minecraft:vex"), 8},
		{entityIs("minecraft:pillager"), 15},
		{entityIs("minecraft:illusioner"), 12},
		{entityIs("minecraft:zoglin"), 10},
	} {
		ai.Goals.Add(1, newAvoidEntityGoal(avoided.isType, avoided.distance, .5, .5))
	}
	b.panic = newPanicGoal(.5)
	ai.Goals.Add(1, b.panic)
	ai.Goals.Add(1, &lookAtTradingPlayerGoal{newLookAtPlayerGoal(8), b})
	ai.Goals.Add(2, &traderShowTradesGoal{trader: b})
	ai.Goals.Add(2, &wanderToPositionGoal{goalFlags: goalFlags{GoalMove}, trader: b, stopDistance: 2, speedModifier: .35})
	ai.Goals.Add(4, newTraderReturnHomeGoal())
	ai.Goals.Add(8, newWaterAvoidingRandomStrollGoal(.35))
	// InteractGoal: a LookAtPlayerGoal that always looks at a player within
	// three blocks and holds the trader still meanwhile.
	interact := newLookAtPlayerGoal(3)
	interact.Probability = 1
	interact.setFlags(GoalLook | GoalMove)
	ai.Goals.Add(9, interact)
	mobs := newLookAtPlayerGoal(8)
	mobs.IsType = isMobEntity
	ai.Goals.Add(10, mobs)
}

// MoveTowardsRestrictionGoal shares the stroll's path start and continuation
// hooks. It has no Stop hook: interrupting it leaves the current path intact.
func newTraderReturnHomeGoal() Goal {
	walk := newRandomStrollGoal(.35)
	walk.Position = func(m *Mob) (mgl64.Vec3, bool) {
		return defaultRandomPosTowards(m, 16, 7, m.Home().pos.Vec3Middle(), math.Pi/2)
	}
	return &struct {
		goalFlags
		traderHomeTarget
		goalStarter
		goalContinuer
	}{goalFlags{GoalMove}, traderHomeTarget{walk}, walk, walk}
}

type traderHomeTarget struct{ walk *randomStrollGoal }

func (g traderHomeTarget) CanUse(m *Mob) bool {
	if m.WithinHome(m.BlockPos()) {
		return false
	}
	// Always try outside the home radius, without a stroll interval draw.
	g.walk.Trigger()
	return g.walk.CanUse(m)
}

// invisible reports if the trader has drunk invisibility.
func (b *wanderingTraderBehaviour) invisible() bool {
	_, ok := b.effects.Effect(effect.Invisibility)
	return ok
}

// tradeWithPlayerGoal ports TradeWithPlayerGoal: a trader on the ground
// stands still while a player within four blocks trades with it, and ends
// the trade when it is hurt or falls into water.
type tradeWithPlayerGoal struct {
	goalFlags
	trader *wanderingTraderBehaviour
}

func (g *tradeWithPlayerGoal) CanUse(m *Mob) bool {
	if !m.Alive() || m.InWater() || !m.OnGround() || m.HurtRecently() {
		return false
	}
	if g.trader.trading.user == nil {
		return false
	}
	p, ok := g.trader.trading.user.Entity(m.tx)
	return ok && m.DistanceToSqr(p) <= 16
}

func (g *tradeWithPlayerGoal) Start(m *Mob) { m.AI.nav.Stop() }

func (g *tradeWithPlayerGoal) Stop(*Mob) { g.trader.trading.user = nil }

// lookAtTradingPlayerGoal ports LookAtTradingPlayerGoal: a trader looks at
// the player it trades with.
type lookAtTradingPlayerGoal struct {
	*lookAtPlayerGoal
	trader *wanderingTraderBehaviour
}

func (g *lookAtTradingPlayerGoal) CanUse(m *Mob) bool {
	if g.trader.trading.user == nil {
		return false
	}
	g.lookAt = g.trader.trading.user
	return true
}

// wanderToPositionGoal ports WanderingTrader.WanderToPositionGoal: a trader
// walks to its wander target in legs of at most ten blocks and forgets it
// once within two.
type wanderToPositionGoal struct {
	goalFlags
	trader                      *wanderingTraderBehaviour
	stopDistance, speedModifier float64
}

func (g *wanderToPositionGoal) tooFar(m *Mob, distance float64) bool {
	return g.trader.wanderTarget.Vec3Centre().Sub(m.data.Pos).LenSqr() >= distance*distance
}

func (g *wanderToPositionGoal) CanUse(m *Mob) bool {
	return g.trader.hasWanderTarget && g.tooFar(m, g.stopDistance)
}

func (g *wanderToPositionGoal) Stop(m *Mob) {
	g.trader.hasWanderTarget = false
	m.AI.nav.Stop()
}

func (g *wanderToPositionGoal) Tick(m *Mob) {
	b := g.trader
	if !b.hasWanderTarget || !m.AI.nav.IsDone() {
		return
	}
	target := b.wanderTarget
	if g.tooFar(m, 10) {
		dir := mgl64.Vec3{float64(target.X()) - m.data.Pos[0], float64(target.Y()) - m.data.Pos[1], float64(target.Z()) - m.data.Pos[2]}.Normalize()
		pos := dir.Mul(10).Add(m.data.Pos)
		m.AI.nav.MoveToPos(m, pos[0], pos[1], pos[2], g.speedModifier)
		return
	}
	m.AI.nav.MoveToPos(m, float64(target.X()), float64(target.Y()), float64(target.Z()), g.speedModifier)
}

// darkOutside ports Level.isDarkOutside.
func darkOutside(tx *world.Tx) bool {
	return tx.World().Dimension().TimeCycle() && !brightOutside(tx)
}

// traderUseDuration is the use duration of potions and milk.
const traderUseDuration = 32

// traderUseItemGoal ports UseItemGoal: a trader drinks an invisibility potion
// when it is dark outside and it is visible, and milk when it is bright
// outside and it is invisible, saying it disappeared or reappeared.
type traderUseItemGoal struct {
	goalFlags
	trader *wanderingTraderBehaviour
	item   item.Stack
	sound  string
	canUse func(m *Mob) bool
}

func (g *traderUseItemGoal) CanUse(m *Mob) bool { return g.canUse(m) }

func (g *traderUseItemGoal) CanContinueToUse(*Mob) bool { return g.trader.useTicks > 0 }

func (g *traderUseItemGoal) Start(m *Mob) {
	g.trader.using, g.trader.useTicks = g.item, traderUseDuration
	(&wanderingTrader{Ent: m.Ent}).viewItems(m.tx)
}

func (g *traderUseItemGoal) Stop(m *Mob) {
	g.trader.using, g.trader.useTicks = item.Stack{}, 0
	(&wanderingTrader{Ent: m.Ent}).viewItems(m.tx)
	m.tx.PlaySound(m.data.Pos, sound.Event{Name: g.sound, Entity: "minecraft:wandering_trader", Source: m.H()})
}

// tickUsingItem ports LivingEntity.updatingUsingItem for the trader: once
// it drank its potion or milk, the potion gives it invisibility and the
// milk clears its effects.
func (b *wanderingTraderBehaviour) tickUsingItem(t *wanderingTrader, tx *world.Tx) {
	if b.useTicks == 0 {
		return
	}
	if b.useTicks--; b.useTicks > 0 {
		return
	}
	// Bedrock clients play the drinking sounds for the drink event.
	_, milk := b.using.Item().(item.Bucket)
	t.viewAction(DrinkAction{Milk: milk})
	// LivingEntity.completeUsingItem leaves the emptied bottle or bucket in
	// the hand until UseItemGoal stops.
	if p, ok := b.using.Item().(item.Potion); ok {
		for _, eff := range p.Type.Effects() {
			t.AddEffect(eff)
		}
		b.using = item.NewStack(item.GlassBottle{}, 1)
	} else {
		for _, eff := range t.Effects() {
			t.RemoveEffect(eff.Type())
		}
		b.using = item.NewStack(item.Bucket{}, 1)
	}
	t.viewItems(tx)
}

// viewItems shows the item in the trader's hand and whether it is drinking.
func (t *wanderingTrader) viewItems(tx *world.Tx) {
	viewers := tx.Viewers(t.Position())
	var itemsB, stateB world.Broadcast
	for _, v := range viewers {
		if bv, ok := v.(world.EntityBroadcastViewer); ok {
			bv.ViewEntityItemsShared(t, &itemsB)
		} else {
			v.ViewEntityItems(t)
		}
		if sv, ok := v.(world.EntityStateSharedViewer); ok {
			sv.ViewEntityStateShared(t, &stateB)
		} else {
			v.ViewEntityState(t)
		}
	}
	tx.ReleaseViewers(viewers)
}

// traderShowTradesGoal displays matching offered items in the trader's hand
// when a nearby non-spectator player holds a payment matching CostA of an
// unexhausted offer, cycling every 40 ticks.
type traderShowTradesGoal struct {
	goalFlags
	trader     *wanderingTraderBehaviour
	playerItem item.Stack
	hasItem    bool
	display    []item.Stack
	cycle      int
	index      int
}

func (g *traderShowTradesGoal) RequiresUpdateEveryTick() bool { return true }

func (g *traderShowTradesGoal) CanUse(m *Mob) bool {
	_, matches := g.findBestTarget(m)
	return len(matches) > 0
}

func (g *traderShowTradesGoal) Start(m *Mob) {
	held, matches := g.findBestTarget(m)
	if len(matches) == 0 {
		return
	}
	g.playerItem = held
	g.hasItem = true
	g.display = matches
	g.cycle = 0
	g.index = 0
	g.trader.setDisplayItem(m, g.display[0])
}

func (g *traderShowTradesGoal) Tick(m *Mob) {
	held, matches := g.findBestTarget(m)
	if len(matches) == 0 {
		g.trader.setDisplayItem(m, item.Stack{})
		return
	}
	if !g.hasItem || !villagerSameItem(g.playerItem, held) || len(matches) != len(g.display) {
		g.playerItem = held
		g.hasItem = true
		g.display = matches
		g.cycle = 0
		g.index = 0
		g.trader.setDisplayItem(m, g.display[0])
		return
	}
	if len(g.display) >= 2 {
		if g.cycle++; g.cycle >= 40 {
			g.cycle = 0
			g.index = (g.index + 1) % len(g.display)
			g.trader.setDisplayItem(m, g.display[g.index])
		}
	}
}

func (g *traderShowTradesGoal) Stop(m *Mob) {
	g.hasItem = false
	g.display = nil
	g.cycle = 0
	g.index = 0
	g.trader.setDisplayItem(m, item.Stack{})
}

func (g *traderShowTradesGoal) findBestTarget(m *Mob) (held item.Stack, matches []item.Stack) {
	b := g.trader
	if !b.using.Empty() || !m.Alive() || b.trading.user != nil {
		return item.Stack{}, nil
	}
	searchBox := cube.Box(-8, -8, -8, 8, 8, 8).Translate(m.data.Pos)
	bestDistSqr := 64.0
	for e := range m.tx.EntitiesWithin(searchBox) {
		if !isPlayerEntity(e) {
			continue
		}
		if gm, ok := e.(interface{ GameMode() world.GameMode }); ok && gm.GameMode() == world.GameModeSpectator {
			continue
		}
		distSqr := m.DistanceToSqr(e)
		if distSqr > bestDistSqr {
			continue
		}
		h, ok := e.(interface {
			HeldItems() (item.Stack, item.Stack)
		})
		if !ok {
			continue
		}
		mainHand, offHand := h.HeldItems()
		if mainHand.Empty() && offHand.Empty() {
			continue
		}
		if !b.offersGenerated {
			if err := (&wanderingTrader{Ent: m.Ent}).ensureOffers(); err != nil {
				return item.Stack{}, nil
			}
		}
		playerHeld, offerMatches := matchTraderOffers(mainHand, offHand, b.offers)
		if len(offerMatches) == 0 {
			continue
		}
		bestDistSqr = distSqr
		held = playerHeld
		matches = offerMatches
	}
	return held, matches
}

func matchTraderOffers(mainHand, offHand item.Stack, offers []MerchantOffer) (item.Stack, []item.Stack) {
	if !mainHand.Empty() {
		if out := matchingOfferOutputs(mainHand, offers); len(out) > 0 {
			return mainHand, out
		}
	}
	if !offHand.Empty() {
		if out := matchingOfferOutputs(offHand, offers); len(out) > 0 {
			return offHand, out
		}
	}
	return item.Stack{}, nil
}

func matchingOfferOutputs(held item.Stack, offers []MerchantOffer) []item.Stack {
	var out []item.Stack
	for _, o := range offers {
		if o.Uses < o.MaxUses && villagerSameItem(held, o.CostA()) {
			out = append(out, o.Output)
		}
	}
	return out
}

func (b *wanderingTraderBehaviour) setDisplayItem(m *Mob, st item.Stack) {
	if b.displayItem.Equal(st) {
		return
	}
	b.displayItem = st
	if b.using.Empty() {
		(&wanderingTrader{Ent: m.Ent}).viewItems(m.tx)
	}
}
