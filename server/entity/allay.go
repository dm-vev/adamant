package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// AllayType is the Java minecraft:allay entity type.
var entityAllayType allayType

type allayType struct{}

func (allayType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		allayBehaviourConfig{}.Apply(d)
	}
	return &allay{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (allayType) EncodeEntity() string        { return "minecraft:allay" }
func (allayType) BBox(world.Entity) cube.BBox { return cube.Box(-.35, 0, -.35, .35, .6, .35) }
func (allayType) DecodeNBT(m map[string]any, d *world.EntityData) {
	c := allayBehaviourConfig{}
	extraState := readNativeMobExtraState(m)
	source := m
	if extraState != nil {
		source = extraState
	}
	if _, ok := source["Health"]; ok {
		if h := float64(nbtconv.Float32(source, "Health")); isFiniteFloat(h) {
			c.Health, c.healthSet = h, true
		}
	} else if h, ok := nativeMobAttribute(m, "minecraft:health"); ok && isFiniteFloat(h.Current) {
		c.Health, c.healthSet = h.Current, true
	}
	if _, ok := source["MaxHealth"]; ok {
		if mh := float64(nbtconv.Float32(source, "MaxHealth")); isFiniteFloat(mh) {
			c.MaxHealth = mh
		}
	} else if h, ok := nativeMobAttribute(m, "minecraft:health"); ok && isFiniteFloat(h.Base) {
		c.MaxHealth = h.Base
	}
	c.LikedPlayer = nbtconv.String(source, "LikedPlayer")
	if cooldown, ok := source["DuplicationCooldown"].(int64); ok {
		c.Cooldown = int(cooldown)
	} else {
		c.Cooldown = int(nbtconv.Int32(source, "DuplicationCooldown"))
	}
	c.Dancing = nbtconv.Bool(source, "Dancing")
	if in, ok := source["Inventory"].([]any); ok {
		for _, raw := range in {
			if tag, ok := raw.(map[string]any); ok {
				if s, err := item.StackFromStructureNBT(tag); err == nil && !s.Empty() {
					c.Inventory = append(c.Inventory, s)
				}
			}
		}
	} else {
		for _, native := range readNativeMobEquipment(m).ChestItems {
			if s, ok := allayNativeStack(native); ok {
				c.Inventory = append(c.Inventory, s)
			}
		}
	}
	if hand, ok := source["HandItems"].([]any); ok && len(hand) > 0 {
		if tag, ok := hand[0].(map[string]any); ok {
			c.Held, _ = item.StackFromStructureNBT(tag)
		}
	} else if tag, ok := source["HeldItem"].(map[string]any); ok {
		c.Held, _ = item.StackFromStructureNBT(tag)
	} else {
		equipment := readNativeMobEquipment(m)
		if len(equipment.Mainhand) > 0 {
			c.Held, _ = allayNativeStack(equipment.Mainhand[0])
		}
	}
	d.Data = c.New()
}
func (allayType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*allayBehaviour)
	attrs := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{{Name: "minecraft:health", Base: b.health.MaxHealth(), Current: b.health.Health(), DefaultMin: 0, DefaultMax: b.health.MaxHealth(), Min: 0, Max: b.health.MaxHealth()}, {Name: "minecraft:movement", Base: .1, Current: .1, DefaultMin: 0, DefaultMax: .1, Min: 0, Max: .1}, {Name: "minecraft:attack_damage", Base: 2, Current: 2, DefaultMin: 0, DefaultMax: 2, Min: 0, Max: 2}})
	native := mergeNativeMobNBT(d.NativeNBT, map[string]any{"Attributes": attrs})
	equipment := readNativeMobEquipment(d.NativeNBT)
	if len(equipment.Mainhand) == 0 {
		equipment.Mainhand = []nativeMobItem{{}}
	}
	if len(equipment.Offhand) == 0 {
		equipment.Offhand = []nativeMobItem{{}}
	}
	equipment.Mainhand[0] = allayNativeItem(b.held, equipment.Mainhand[0])
	if len(equipment.ChestItems) == 0 {
		equipment.ChestItems = []nativeMobItem{{}}
	}
	slot := int32(0)
	equipment.ChestItems[0].Slot = &slot
	equipment.ChestItems[0] = allayNativeItem(b.inventory, equipment.ChestItems[0])
	equipment.ChestItems[0].Slot = &slot
	native = mergeNativeMobNBT(native, encodeNativeMobEquipment(equipment))
	inv := make([]any, 0, 1)
	if !b.inventory.Empty() {
		inv = append(inv, allayWriteStack(b.inventory))
	}
	liked := ""
	if v, ok := b.br.get(memLikedPlayer); ok {
		liked = v.(uuid.UUID).String()
	}
	extra := mergeNativeMobNBT(readNativeMobExtraState(d.NativeNBT), map[string]any{"Health": float32(b.health.Health()), "MaxHealth": float32(b.health.MaxHealth()), "LikedPlayer": liked, "DuplicationCooldown": int64(b.duplicationCooldown), "Dancing": byte(catBool(b.dancing)), "Inventory": inv, "HandItems": []any{allayWriteStack(b.held), map[string]any{}}})
	return mergeNativeMobExtraState(native, extra)
}
func allayNativeItem(s item.Stack, previous nativeMobItem) nativeMobItem {
	out := nativeMobItem{Raw: previous.Raw}
	if s.Empty() {
		out.Name = ""
		out.Count = 0
		out.Damage = 0
		out.WasPickedUp = 0
		return out
	}
	name, meta := s.Item().EncodeItem()
	out.Name = name
	out.Count = byte(s.Count())
	out.Damage = int32(meta)
	out.WasPickedUp = 0
	if s.MaxDurability() > 0 {
		out.Damage = int32(s.MaxDurability() - s.Durability())
	}
	return out
}
func allayNativeStack(s nativeMobItem) (item.Stack, bool) {
	if s.Name == "" || s.Count == 0 {
		return item.Stack{}, false
	}
	i, ok := world.ItemByName(s.Name, int16(s.Damage))
	if !ok {
		return item.Stack{}, false
	}
	return item.NewStack(i, int(s.Count)), true
}
func allayWriteStack(s item.Stack) map[string]any {
	raw := item.WriteNBT(s)
	id, ok := raw["Name"].(string)
	if !ok || s.Empty() {
		return map[string]any{}
	}
	out := map[string]any{"id": id, "count": int32(s.Count())}
	if tag, ok := raw["tag"].(map[string]any); ok {
		out["tag"] = tag
	}
	if damage, ok := raw["Damage"]; ok {
		out["components"] = map[string]any{"minecraft:damage": damage}
	}
	return out
}

type allayBehaviourConfig struct {
	Health, MaxHealth float64
	LikedPlayer       string
	Cooldown          int
	Dancing           bool
	Inventory         []item.Stack
	Held              item.Stack
	healthSet         bool
}

func (c allayBehaviourConfig) Apply(d *world.EntityData) { d.Data = c.New() }
func (c allayBehaviourConfig) New() *allayBehaviour {
	if c.MaxHealth <= 0 {
		c.MaxHealth = 20
	}
	if !c.healthSet && c.Health <= 0 {
		c.Health = c.MaxHealth
	}
	b := &allayBehaviour{health: NewHealthManager(c.Health, c.MaxHealth), effects: NewEffectManager(), speed: .1, duplicationCooldown: max(0, c.Cooldown), dancing: c.Dancing, held: c.Held,
		vibrations: &world.VibrationData{}}
	if len(c.Inventory) > 0 {
		b.inventory = c.Inventory[0]
	}
	b.br = newAllayBrain(b)
	if id, err := uuid.Parse(c.LikedPlayer); err == nil {
		b.br.set(memLikedPlayer, id)
	}
	return b
}

type allayBehaviour struct {
	health              *HealthManager
	effects             *EffectManager
	ai                  MobAI
	br                  *brain
	speed               float64
	duplicationCooldown int
	dancing, dead       bool
	// inventory is the one slot of the SimpleContainer of the allay.
	inventory  item.Stack
	held       item.Stack
	jukebox    *cube.Pos
	vibrations *world.VibrationData
	likedPos   *likedNoteblock
}

// likedNoteblock is the note block an allay likes, a GlobalPos.
type likedNoteblock struct {
	dim world.Dimension
	pos cube.Pos
}

type allay struct{ *Ent }

func NewAllay(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityAllayType, allayBehaviourConfig{})
}
func (a *allay) SpeciesType() world.EntityType { return entityAllayType }
func (a *allay) b() *allayBehaviour            { return a.Behaviour().(*allayBehaviour) }
func (a *allay) Tick(tx *world.Tx, n int64) {
	b := a.b()
	b.effects.Tick(a, tx)
	a.Ent.Tick(tx, n)
	if b.dead || a.tx == nil {
		return
	}
	// Allay.tick: the vibrations an allay hears travel to it, and a
	// panicking allay stops dancing.
	tx.World().TickEntityVibrationSystem(tx, a)
	if a.Panicking() {
		a.SetDancing(false)
	}
}

func (a *allay) HeldItems() (item.Stack, item.Stack) { return a.b().held, item.Stack{} }
func (a *allay) SetHeldItems(main, off item.Stack)   { a.setHeld(main) }

// setHeld changes the item the allay holds and shows viewers, which see it
// with MobEquipment as BDS sends it.
func (a *allay) setHeld(stack item.Stack) {
	a.b().held = stack
	a.updateState()
	viewEquipment(a.tx, a)
}

func (a *allay) Health() float64        { return a.b().health.Health() }
func (a *allay) MaxHealth() float64     { return a.b().health.MaxHealth() }
func (a *allay) SetMaxHealth(v float64) { a.b().health.SetMaxHealth(v) }
func (a *allay) Dead() bool             { return a.b().dead || a.Health() <= 0 }

// Hurt ports Allay.hurtServer: the player an allay likes cannot hurt it.
func (a *allay) Hurt(d float64, s world.DamageSource) (float64, bool) {
	b := a.b()
	if a.Dead() || d < 0 {
		return 0, false
	}
	if killer := mobKiller(s); killer != nil && isPlayerEntity(killer) {
		if v, ok := b.br.get(memLikedPlayer); ok && v == killer.H().UUID() {
			return 0, false
		}
	}
	var ok bool
	if d, ok = b.ai.DamageCooldown(a.tx, d); !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(b.effects, d, s); !ok {
		return 0, false
	}
	b.health.AddHealth(-d)
	b.ai.Hurt(s)
	a.viewAction(HurtAction{})
	onMobHurt(a.tx, a)
	if a.Dead() {
		a.die(s)
	}
	return d, true
}
func (a *allay) Heal(h float64, _ world.HealingSource) float64 {
	if a.Dead() || h <= 0 {
		return 0
	}
	old := a.Health()
	a.b().health.AddHealth(h)
	return a.Health() - old
}
func (a *allay) KnockBack(s mgl64.Vec3, f, h float64) {
	knockBack(a, s, f, h)
}
func (a *allay) AddEffect(e effect.Effect)  { a.b().effects.Add(e, a) }
func (a *allay) RemoveEffect(t effect.Type) { a.b().effects.Remove(t, a) }
func (a *allay) Effects() []effect.Effect   { return a.b().effects.Effects() }
func (a *allay) Speed() float64             { return a.b().speed }
func (a *allay) SetSpeed(v float64)         { a.b().speed = v }
func (a *allay) Dancing() bool              { return a.b().dancing }

// SetDancing ports Allay.setDancing: a panicking allay does not dance.
func (a *allay) SetDancing(v bool) {
	b := a.b()
	if b.ai.NoAI || v && a.Panicking() || b.dancing == v {
		return
	}
	b.dancing = v
	a.updateState()
}

// Panicking reports whether the allay flees from danger.
func (a *allay) Panicking() bool { return a.b().panicking() }

// SetJukeboxPlaying ports Allay.setJukeboxPlaying: an allay within earshot of
// a jukebox that starts playing dances, and stops when it stops.
func (a *allay) SetJukeboxPlaying(pos cube.Pos, playing bool) {
	b := a.b()
	if pos.Vec3Centre().Sub(a.VibrationListenerPosition()).LenSqr() > 10*10 {
		// JukeboxListener hears jukeboxes within the radius of
		// GameEvent.JUKEBOX_PLAY.
		return
	}
	if playing {
		if !b.dancing {
			b.jukebox = &pos
			a.SetDancing(true)
		}
	} else if b.jukebox == nil || *b.jukebox == pos {
		b.jukebox = nil
		a.SetDancing(false)
	}
}
func (a *allay) CanDuplicate() bool { return a.b().duplicationCooldown == 0 }

// AcceptItem ports Allay.mobInteract: a dancing allay given an amethyst
// shard duplicates, an allay without an item takes one from the player and
// likes them, and an allay with one gives it back with all it gathered.
func (a *allay) AcceptItem(from world.Entity, tx *world.Tx, ctx *item.UseContext) bool {
	u, ok := from.(item.User)
	if !ok {
		return false
	}
	// Do not fall back to the offhand item: UseContext only subtracts from
	// the main hand, so using an offhand stack here would duplicate it.
	main, _ := u.HeldItems()
	b := a.b()
	if main.Empty() {
		if b.held.Empty() {
			return false
		}
		held := b.held
		a.setHeld(item.Stack{})
		tx.PlaySound(a.Position(), sound.Custom{Name: "entity.allay.item_taken", Volume: 2, Pitch: 1})
		a.viewAction(SwingArmAction{})
		if !b.inventory.Empty() {
			m := b.ai.Mob(a.Ent, a)
			throwItemTowards(m, b.inventory, a.Position(), mgl64.Vec3{float64(float32(.3)), float64(float32(.3)), float64(float32(.3))}, float64(float32(.3)))
			b.inventory = item.Stack{}
		}
		b.br.erase(memLikedPlayer)
		if ctx != nil {
			ctx.NewItem = held
			ctx.ReplaceHeldItem = true
		}
		return true
	}
	if b.dancing && inItemTag(main, "duplicates_allays") && a.CanDuplicate() {
		a.duplicate(tx)
		a.viewAction(LoveHeartsAction{})
		tx.PlaySound(a.Position(), sound.Custom{Name: "block.amethyst_block.chime", Volume: 2, Pitch: 1})
		if ctx != nil {
			ctx.SubtractFromCount(1)
		}
		return true
	}
	if b.held.Empty() {
		if ctx != nil {
			ctx.SubtractFromCount(1)
		}
		tx.PlaySound(a.Position(), sound.Custom{Name: "entity.allay.item_given", Volume: 2, Pitch: 1})
		b.br.set(memLikedPlayer, from.H().UUID())
		a.setHeld(main.Grow(1 - main.Count()))
		return true
	}
	return false
}

// duplicate ports Allay.duplicateAllay.
func (a *allay) duplicate(tx *world.Tx) {
	tx.AddEntity(world.EntitySpawnOpts{Position: a.Position(), SpawnReason: "BREEDING", SpawnFinalized: true}.New(entityAllayType, allayBehaviourConfig{Cooldown: 6000}))
	a.b().duplicationCooldown = 6000
	a.updateState()
}

func (a *allay) Interact(tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	return a.AcceptItem(u, tx, ctx)
}

func (a *allay) viewAction(e world.EntityAction) {
	world.BroadcastEntityAction(a.tx, a, e)
}

// die ports Allay.dropEquipment: an allay drops what it gathered and what it
// holds.
func (a *allay) die(src world.DamageSource) {
	b := a.b()
	if b.dead {
		return
	}
	b.dead = true
	for _, s := range []item.Stack{b.inventory, b.held} {
		if !s.Empty() {
			a.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: a.Position()}, s))
		}
	}
	b.inventory, b.held = item.Stack{}, item.Stack{}
	a.viewAction(DeathAction{})
	dropAllDeathLoot(a.tx, a, src)
	_ = a.CloseIn(a.tx)
}
func (a *allay) DuplicationCooldown() time.Duration {
	return time.Duration(a.b().duplicationCooldown) * time.Second / 20
}

var _ Living = (*allay)(nil)
var _ item.Carrier = (*allay)(nil)
var _ ItemAcceptor = (*allay)(nil)
var _ world.EntityVibrationListener = (*allay)(nil)

func (b *allayBehaviour) effectManager() *EffectManager { return b.effects }
