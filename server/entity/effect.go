package entity

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
)

// EffectManager manages the effects of an entity. The effect manager will only store effects that last for
// a specific duration. Instant effects are applied instantly and not stored.
type EffectManager struct {
	mu             sync.Mutex
	initialEffects []effect.Effect
	effects        map[reflect.Type]effect.Effect
}

// NewEffectManager creates and returns a new initialised EffectManager.
func NewEffectManager(eff ...effect.Effect) *EffectManager {
	return &EffectManager{effects: make(map[reflect.Type]effect.Effect), initialEffects: eff}
}

// Add adds an effect to the manager. If the effect is instant, it is applied to the Living entity passed
// immediately. If not, the effect is added to the EffectManager and is applied to the entity every time the
// Tick method is called.
// Effect levels of 0 or below will not do anything.
// Effect returns the final effect it added to the entity. That might be the effect passed or an effect with
// a higher level/duration than the one passed, or no effect if the entity is immune to it. Add panics if the
// effect has a negative duration or level.
func (m *EffectManager) Add(e effect.Effect, entity Living) effect.Effect {
	m.validateEffect(e)
	if effectImmune(entity, e.Type()) {
		return effect.Effect{}
	}

	m.mu.Lock()
	initialActions := m.collectInitialActionsLocked()
	result, action := m.addLocked(e)
	m.mu.Unlock()

	m.applyActions(entity, initialActions)
	m.applyAction(entity, action)
	refreshEffectState(entity, action)
	return result
}

// Remove removes any Effect present in the EffectManager with the type of the effect passed.
func (m *EffectManager) Remove(e effect.Type, entity Living) {
	m.mu.Lock()
	initialActions := m.collectInitialActionsLocked()
	action := m.removeLocked(e)
	m.mu.Unlock()

	m.applyActions(entity, initialActions)
	m.applyAction(entity, action)
	refreshEffectState(entity, action)
}

// refreshEffectState resends a mob's metadata when a lasting effect starts or
// ends, so that viewers see its effect particles and invisibility. Players
// update their own state.
func refreshEffectState(entity Living, action effectAction) {
	if action.start == nil && action.end == nil && action.replace == nil {
		return
	}
	mob, ok := entity.(interface{ currentTx() *world.Tx })
	if !ok || mob.currentTx() == nil {
		return
	}
	tx := mob.currentTx()
	if _, inWorld := entity.H().Entity(tx); !inWorld {
		return
	}
	world.BroadcastEntityState(tx, entity)
}

// Effect returns the effect instance and true if the entity has the effect. If not found, it will return an empty
// effect instance and false.
func (m *EffectManager) Effect(e effect.Type) (effect.Effect, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.effectLocked(e)
}

func (m *EffectManager) effectLocked(e effect.Type) (effect.Effect, bool) {
	for _, eff := range m.initialEffects {
		if eff.Type() == e {
			return eff, true
		}
	}

	existing, ok := m.effects[reflect.TypeOf(e)]
	return existing, ok
}

// Effects returns a list of all effects currently present in the effect manager. This will never include
// effects that have expired.
func (m *EffectManager) Effects() []effect.Effect {
	m.mu.Lock()
	defer m.mu.Unlock()

	effects := make([]effect.Effect, 0, len(m.effects)+len(m.initialEffects))
	for _, eff := range m.effects {
		effects = append(effects, eff)
	}
	if len(effects) > 1 {
		sortEffects(effects)
	}
	for _, eff := range m.initialEffects {
		if _, lasting := eff.Type().(effect.LastingType); lasting {
			effects = append(effects, eff)
		}
	}
	return effects
}

const smallEffectCount = 4

// sortEffects keeps both tick callbacks and snapshots in effect ID order.
func sortEffects(effects []effect.Effect) {
	if len(effects) < 2 {
		return
	}
	if len(effects) <= smallEffectCount {
		// Insertion sort small sets with one registry lookup per effect.
		var ids [smallEffectCount]int
		for i, eff := range effects {
			id, _ := effect.ID(eff.Type())
			j := i
			for j > 0 && id < ids[j-1] {
				ids[j], effects[j] = ids[j-1], effects[j-1]
				j--
			}
			ids[j], effects[j] = id, eff
		}
		return
	}
	slices.SortFunc(effects, func(a, b effect.Effect) int {
		x, _ := effect.ID(a.Type())
		y, _ := effect.ID(b.Type())
		return x - y
	})
}

// restore adds an effect a saved entity had. Like the effects passed to
// NewEffectManager, it starts on the next tick.
func (m *EffectManager) restore(e effect.Effect) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initialEffects = append(m.initialEffects, e)
}

// Tick ticks the EffectManager, applying all of its effects to the Living entity passed when applicable and
// removing expired effects.
func (m *EffectManager) Tick(entity Living, tx *world.Tx) {
	m.TickWithExpire(entity, tx, nil)
}

// TickWithExpire ticks the EffectManager, applying all of its effects to the Living entity passed when
// applicable, removing expired effects, and calling onExpire for each effect that expired naturally.
func (m *EffectManager) TickWithExpire(entity Living, tx *world.Tx, onExpire func(effect.Type)) {
	m.mu.Lock()
	if len(m.effects) == 0 && len(m.initialEffects) == 0 {
		m.mu.Unlock()
		return
	}
	initialActions := m.collectInitialActionsLocked()

	// Keep the pre-tick values local: callbacks can re-enter the manager
	// after unlocking. Most mobs need no heap storage for this snapshot.
	var buf [smallEffectCount]effect.Effect
	effects := buf[:0]
	if n := len(m.effects); n > len(buf) {
		effects = make([]effect.Effect, 0, n)
	}
	expired := false
	for typ, eff := range m.effects {
		effects = append(effects, eff)
		if m.expired(eff) {
			delete(m.effects, typ)
			expired = true
		} else {
			m.effects[typ] = eff.TickDuration()
		}
	}
	m.mu.Unlock()

	sortEffects(effects)
	m.applyActions(entity, initialActions)
	if expired {
		// End every expired effect before applying any survivors. Compact
		// the snapshot in place only on ticks with expirations.
		live := effects[:0]
		for _, eff := range effects {
			if !m.expired(eff) {
				live = append(live, eff)
				continue
			}
			eff.Type().(effect.LastingType).End(entity, eff.Level())
			if onExpire != nil {
				onExpire(eff.Type())
			}
		}
		effects = live
	}
	for _, eff := range effects {
		if eff.Type() == effect.Freezing {
			if !canFreeze(entity) || entityInPowderSnow(tx, entity) {
				continue
			}
			// Sync the client freezing overlay without triggering TickFreezing's
			// independent FreezeDamageSource damage: Ent.Tick/Player.Tick runs
			// TickFreezing after EffectManager.Tick, subtracting 2 when outside
			// powder snow so FrozenTicks stays capped at 138 (< 140).
			if ft, ok := entity.(interface {
				FrozenTicks() int
				SetFrozenTicks(int)
			}); ok {
				if target := min(ticksRequiredToFreeze, eff.Tick()+1); ft.FrozenTicks() < target {
					ft.SetFrozenTicks(target)
				}
			}
		}
		if contextual, ok := eff.Type().(interface {
			ApplyWithTx(world.Entity, effect.Effect, *world.Tx)
		}); ok {
			contextual.ApplyWithTx(entity, eff, tx)
		} else {
			eff.Type().Apply(entity, eff)
		}
	}

	if expired || len(initialActions) != 0 {
		world.BroadcastEntityState(tx, entity)
	}
}

// expired checks if an Effect has expired.
func (m *EffectManager) expired(e effect.Effect) bool {
	return e.Duration() <= 0 && !e.Infinite()
}

type effectAction struct {
	apply        effect.Effect
	applyInstant bool
	start        effect.LastingType
	startLevel   int
	end          effect.LastingType
	endLevel     int
	replace      effect.LastingType
	replaceOld   int
	replaceNew   int
	// restarted is an effect kept as it was that LivingEntity.addEffect
	// still starts again at the level added.
	restarted      effect.LastingType
	restartedLevel int
}

func (m *EffectManager) validateEffect(e effect.Effect) {
	lvl, dur := e.Level(), e.Duration()
	if lvl <= 0 {
		panic(fmt.Sprintf("(*EffectManager).Add: effect cannot have level of 0 or below: %v", lvl))
	}
	if dur < 0 {
		panic(fmt.Sprintf("(*EffectManager).Add: effect cannot have negative duration: %v", dur))
	}
}

func (m *EffectManager) collectInitialActionsLocked() []effectAction {
	if len(m.initialEffects) == 0 {
		return nil
	}
	initialEffects := m.initialEffects
	m.initialEffects = nil

	actions := make([]effectAction, 0, len(initialEffects))
	for _, eff := range initialEffects {
		m.validateEffect(eff)
		_, action := m.addLocked(eff)
		actions = append(actions, action)
	}
	return actions
}

func (m *EffectManager) addLocked(e effect.Effect) (effect.Effect, effectAction) {
	t, ok := e.Type().(effect.LastingType)
	if !ok {
		return e, effectAction{apply: e, applyInstant: true}
	}
	typ := reflect.TypeOf(e.Type())
	existing, ok := m.effects[typ]
	if !ok {
		m.effects[typ] = e
		return e, effectAction{start: t, startLevel: e.Level()}
	}
	if existing.Level() > e.Level() || (existing.Level() == e.Level() && ((existing.Duration() > e.Duration() && !e.Infinite()) || existing.Infinite())) {
		return existing, effectAction{restarted: t, restartedLevel: e.Level()}
	}
	if p, ok := t.(interface {
		PreserveOnReplace(next, existing effect.Effect) effect.Effect
	}); ok {
		e = p.PreserveOnReplace(e, existing)
	}
	m.effects[typ] = e
	if _, ok := t.(interface{ Replace(world.Entity, int, int) }); ok {
		return e, effectAction{
			replace:    t,
			replaceOld: existing.Level(),
			replaceNew: e.Level(),
		}
	}
	return e, effectAction{
		end:        existing.Type().(effect.LastingType),
		endLevel:   existing.Level(),
		start:      t,
		startLevel: e.Level(),
	}
}

func (m *EffectManager) removeLocked(e effect.Type) effectAction {
	t := reflect.TypeOf(e)
	if existing, ok := m.effects[t]; ok {
		delete(m.effects, t)
		return effectAction{
			end:      existing.Type().(effect.LastingType),
			endLevel: existing.Level(),
		}
	}
	return effectAction{}
}

func (m *EffectManager) applyActions(entity Living, actions []effectAction) {
	for _, action := range actions {
		m.applyAction(entity, action)
	}
}

func (m *EffectManager) applyAction(entity Living, action effectAction) {
	if action.applyInstant {
		action.apply.Type().Apply(entity, action.apply)
	}
	if action.replace != nil {
		if r, ok := action.replace.(interface{ Replace(world.Entity, int, int) }); ok {
			r.Replace(entity, action.replaceOld, action.replaceNew)
		}
	}
	if action.end != nil {
		action.end.End(entity, action.endLevel)
	}
	if action.start != nil {
		action.start.Start(entity, action.startLevel)
	}
	if r, ok := action.restarted.(interface{ Restart(world.Entity, int) }); ok {
		r.Restart(entity, action.restartedLevel)
	}
}

// entityInPowderSnow reports whether e is currently inside powder snow so that
// effect.Freezing does not double-damage or fight TickFreezing.
func entityInPowderSnow(tx *world.Tx, e world.Entity) bool {
	if ent, ok := entOf(e); ok && (ent.data.InPowderSnow || ent.data.WasInPowderSnow) {
		return true
	}
	if tx == nil || e.H() == nil {
		return false
	}
	box := e.H().Type().BBox(e).Translate(e.Position())
	for x := int(math.Floor(box.Min()[0])); x < int(math.Ceil(box.Max()[0])); x++ {
		for y := int(math.Floor(box.Min()[1])); y < int(math.Ceil(box.Max()[1])); y++ {
			for z := int(math.Floor(box.Min()[2])); z < int(math.Ceil(box.Max()[2])); z++ {
				if _, ok := tx.Block(cube.Pos{x, y, z}).(block.PowderSnow); ok {
					return true
				}
			}
		}
	}
	return false
}

// mobEffectDamage ports the effect checks of LivingEntity.hurtServer: Fire
// Resistance makes fire harmless and Resistance reduces the damage. It
// returns the damage left and whether the mob takes it.
func mobEffectDamage(m *EffectManager, damage float64, src world.DamageSource) (float64, bool) {
	m.mu.Lock()
	if len(m.effects) == 0 && len(m.initialEffects) == 0 {
		m.mu.Unlock()
		return damage, true
	}
	if _, ok := m.effectLocked(effect.FireResistance); ok {
		// A custom source may call back into the manager. Check Resistance
		// afterwards so any changes it made still take effect.
		m.mu.Unlock()
		if src.Fire() {
			return 0, false
		}
		m.mu.Lock()
	}
	r, ok := m.effectLocked(effect.Resistance)
	m.mu.Unlock()
	if ok {
		damage *= effect.Resistance.Multiplier(src, r.Level())
	}
	return damage, true
}
