package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// HappyGhastType is the source happy ghast species. Babies use the same native
// actor identity; age and all lifecycle state are persisted as Java state.
var entityHappyGhastType world.EntityType = happyGhastType{}

type happyGhastType struct{}

func (happyGhastType) EncodeEntity() string { return "minecraft:happy_ghast" }
func (happyGhastType) BBox(e world.Entity) cube.BBox {
	baby := false
	if h, ok := e.(*HappyGhast); ok {
		baby = h.state().age < 0
	}
	w, high := 4.0, 4.0
	if baby {
		w, high = .95, .95
	}
	return cube.Box(-w/2, 0, -w/2, w/2, high, w/2)
}
func (happyGhastType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		happyGhastConfig{}.Apply(d)
	}
	return &HappyGhast{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (happyGhastType) DecodeNBT(n map[string]any, d *world.EntityData) {
	c := happyGhastConfig{}
	s := readNativeMobExtraState(n)
	if s == nil {
		s = n
	}
	c.age = int(nbtconv.Int32(s, "Age"))
	c.harness = nbtconv.Bool(s, "Harnessed")
	c.harnessName = nbtconv.String(s, "HarnessName")
	if c.harness && c.harnessName == "" {
		c.harnessName = "minecraft:white_harness"
	}
	c.still = int(nbtconv.Int32(s, "StillTimeout"))
	if nbtconv.Bool(s, "HasHome") {
		c.home = mobHome{pos: cube.Pos{int(nbtconv.Int32(s, "HomeX")), int(nbtconv.Int32(s, "HomeY")), int(nbtconv.Int32(s, "HomeZ"))}, radius: int(nbtconv.Int32(s, "HomeRadius"))}
		if c.home.radius <= 0 {
			c.home.radius = happyGhastLargeRadius
		}
	}
	c.breeding.decodeNBT(s)
	if _, ok := s["Health"]; ok {
		c.health = float64(nbtconv.Float32(s, "Health"))
	} else if a, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		c.health = a.Current
	}
	c.Apply(d)
}
func (happyGhastType) EncodeNBT(d *world.EntityData) map[string]any {
	b := d.Data.(*happyGhastBehaviour)
	h := b.health
	attrs := encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), []nativeMobAttr{{Name: "minecraft:health", Base: 20, Current: h.Health(), DefaultMin: 0, DefaultMax: 20, Min: 0, Max: 20}, {Name: "minecraft:movement", Base: .05, Current: .05, DefaultMin: 0, DefaultMax: .05, Min: 0, Max: .05}})
	m := mergeNativeMobNBT(d.NativeNBT, map[string]any{"Attributes": attrs})
	home := b.currentHome()
	state := map[string]any{"Age": int32(b.age), "Harnessed": boolByte(b.harness), "HarnessName": b.harnessName, "StillTimeout": int32(b.still), "HasHome": boolByte(home.set()), "Health": float32(h.Health())}
	if home.set() {
		state["HomeX"], state["HomeY"], state["HomeZ"], state["HomeRadius"] = int32(home.pos[0]), int32(home.pos[1]), int32(home.pos[2]), int32(home.radius)
	}
	return mergeNativeMobExtraState(m, b.breeding.encodeNBT(state))
}

type happyGhastConfig struct {
	age, still  int
	harness     bool
	harnessName string
	home        mobHome
	breeding    breeding
	health      float64
}

func (c happyGhastConfig) Apply(d *world.EntityData) { d.Data = c.New() }
func (c happyGhastConfig) New() *happyGhastBehaviour {
	if c.health <= 0 {
		c.health = 20
	}
	b := &happyGhastBehaviour{health: NewHealthManager(c.health, 20), effects: NewEffectManager(), speed: .05, age: c.age, still: c.still, harness: c.harness, harnessName: c.harnessName, home: c.home, breeding: c.breeding}
	b.ghastMove = ghastMoveControl{careful: true, stopped: func(*Mob) bool { return b.stillTimeout() }}
	b.br = newHappyGhastBrain()
	return b
}

type happyGhastBehaviour struct {
	health               *HealthManager
	effects              *EffectManager
	ai                   MobAI
	br                   *brain
	ghastMove            ghastMoveControl
	speed                float64
	age                  int
	breeding             breeding
	harness              bool
	harnessName          string
	riders               [4]*world.EntityHandle
	nextPassengerRestore int64
	// strafe, forward and jumping are the input of the player steering the
	// happy ghast.
	strafe, forward float64
	jumping         bool
	// still is HappyGhast.serverStillTimeout: the ticks the happy ghast
	// stays in place after a player stood on it or got off.
	still int
	// home is the home read from NBT until the AI starts.
	home mobHome
	// babySetup is whether the controls of a baby were set up last.
	babySetup bool
}
type HappyGhast struct{ *Ent }

func NewHappyGhast(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityHappyGhastType, happyGhastConfig{})
}
func (*HappyGhast) SpeciesType() world.EntityType { return entityHappyGhastType }

// FinalizeSpawn initializes the source-created ghastling as a baby before it is exposed to viewers.
func (h *HappyGhast) FinalizeSpawn(reason string, _ *vanilla.Random) {
	if reason == "breeding" {
		h.state().age = babyStartAge
	}
}
func (h *HappyGhast) state() *happyGhastBehaviour { return h.Behaviour().(*happyGhastBehaviour) }
func (h *HappyGhast) Tick(tx *world.Tx, n int64)  { h.state().effects.Tick(h, tx); h.Ent.Tick(tx, n) }

func (b *happyGhastBehaviour) hasRiders() bool {
	for _, h := range b.riders {
		if h != nil {
			return true
		}
	}
	return false
}
func (b *happyGhastBehaviour) restoreRiders(e *Ent, tx *world.Tx) {
	if b.hasRiders() {
		return
	}
	box := cube.Box(-9, 0, -9, 9, 6, 9).Translate(e.Position())
	for rider := range tx.EntitiesWithin(box) {
		r, ok := rider.(Rider)
		if !ok || r.Riding() != e.H() {
			continue
		}
		for i := range b.riders {
			if b.riders[i] == nil {
				b.riders[i] = rider.H()
				break
			}
		}
	}
}
func (b *happyGhastBehaviour) updateRiders(e *Ent, tx *world.Tx) {
	for i, h := range b.riders {
		if h == nil {
			continue
		}
		p, ok := h.Entity(tx)
		if !ok {
			b.riders[i] = nil
			continue
		}
		r, ok := p.(Rider)
		if !ok || r.Riding() != e.H() {
			b.riders[i] = nil
			continue
		}
		if l, ok := p.(Living); ok && l.Dead() {
			(&HappyGhast{Ent: e}).Dismount(tx, p)
			continue
		}
		angle := float64(i) * math.Pi / 2
		off := mgl64.Vec3{-math.Sin(angle) * 1.7, 4, math.Cos(angle) * 1.7}
		if t, ok := p.(interface{ Teleport(mgl64.Vec3) }); ok {
			t.Teleport(e.Position().Add(off))
		}
	}
}

// Mount ports HappyGhast.addPassenger: the goggles of the harness come down
// for the first rider, and a happy ghast nobody stands on may move again.
func (h *HappyGhast) Mount(tx *world.Tx, p world.Entity) bool {
	if p == nil || h.Dead() {
		return false
	}
	r, ok := p.(Rider)
	if !ok || r.Riding() != nil {
		return false
	}
	b := h.state()
	if !b.harness || b.age < 0 {
		return false
	}
	for i, x := range b.riders {
		if x == nil {
			if !b.hasRiders() {
				tx.PlaySound(h.Position(), sound.Event{Name: "attach", Entity: "minecraft:happy_ghast"})
			}
			b.riders[i] = p.H()
			if !b.playerAbove(h.Ent, tx) {
				b.setStill(h, 0)
			} else if b.still > 10 {
				b.setStill(h, 10)
			}
			seatRider(r, h)
			h.viewLink(tx, p.H(), true)
			return true
		}
	}
	return false
}

// DismountAll removes every rider from the happy ghast, broadcasting unlink
// packets while slot 0 is still populated so LinkRider is sent accurately.
func (b *happyGhastBehaviour) DismountAll(e *Ent, tx *world.Tx) {
	h := &HappyGhast{Ent: e}
	for i, rh := range b.riders {
		if rh == nil {
			continue
		}
		h.viewLink(tx, rh, false)
		if p, ok := rh.Entity(tx); ok {
			if r, ok := p.(Rider); ok && r.Riding() == e.H() {
				r.SetRiding(nil)
			}
		}
		b.riders[i] = nil
	}
}

// Dismount ports HappyGhast.removePassenger: the happy ghast stays in place
// for half a second, and once nobody rides it, it forgets its home and the
// goggles go up.
func (h *HappyGhast) Dismount(tx *world.Tx, p world.Entity) {
	if p == nil {
		return
	}
	b := h.state()
	for i, x := range b.riders {
		if x == p.H() {
			b.riders[i] = nil
			if r, ok := p.(Rider); ok {
				r.SetRiding(nil)
			}
			h.viewLink(tx, x, false)
			b.setStill(h, 10)
			if !b.hasRiders() {
				b.ai.home, b.home = noHome, noHome
				tx.PlaySound(h.Position(), sound.Event{Name: "detach", Entity: "minecraft:happy_ghast"})
			}
		}
	}
}

// happyGhastSeats are the seats of Bedrock's harnessed happy ghast: riders
// fill them front, left, back and right.
var happyGhastSeats = [len(happyGhastBehaviour{}.riders)]mgl64.Vec3{{0, 3.8, 1.7}, {-1.7, 3.8, 0}, {0, 3.8, -1.7}, {1.7, 3.8, 0}}

// RiderSeat returns the seat rider fills on the harness.
func (h *HappyGhast) RiderSeat(rider world.Entity) world.RiderSeat {
	pos := happyGhastSeats[0]
	for i, x := range h.state().riders {
		if x == rider.H() {
			pos = happyGhastSeats[i]
		}
	}
	return seat{pos: pos}.riderSeat(rider)
}
func (h *HappyGhast) viewLink(tx *world.Tx, r *world.EntityHandle, on bool) {
	linkType := LinkPassenger
	if h.state().riders[0] == r {
		linkType = LinkRider
	}
	vs := tx.Viewers(h.Position())
	for _, v := range vs {
		if lv, ok := v.(interface {
			ViewEntityLinkType(*world.EntityHandle, *world.EntityHandle, LinkType, bool)
		}); ok {
			lv.ViewEntityLinkType(h.H(), r, linkType, on)
		} else if lv, ok := v.(interface {
			ViewEntityLink(*world.EntityHandle, *world.EntityHandle, bool)
		}); ok {
			lv.ViewEntityLink(h.H(), r, on)
		}
	}
	tx.ReleaseViewers(vs)
}

// Interact ports HappyGhast.mobInteract: a player gets on a harnessed happy
// ghast unless sneaking, and snowballs make a ghastling grow up faster.
func (h *HappyGhast) Interact(tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	if u == nil || h.Dead() {
		return false
	}
	b := h.state()
	if b.age < 0 {
		return feedBreeder(h, u, ctx)
	}
	if s, ok := u.(interface{ Sneaking() bool }); b.harness && (!ok || !s.Sneaking()) {
		return h.Mount(tx, u)
	}
	return false
}
func (h *HappyGhast) CanEquipHarness(_ world.Entity) bool {
	return h.state().age >= 0 && !h.state().harness && !h.Dead()
}
func (h *HappyGhast) EquipHarness(tx *world.Tx, _ world.Entity, i world.Item) bool {
	if i == nil || !h.CanEquipHarness(nil) {
		return false
	}
	name, _ := i.EncodeItem()
	if _, ok := world.ItemByName(name, 0); !ok {
		return false
	}
	b := h.state()
	b.harness = true
	b.harnessName = name
	h.viewArmour(tx)
	tx.PlaySound(h.Position(), sound.Custom{Name: "entity.happy_ghast.equip", Volume: 1, Pitch: 1})
	return true
}
func (h *HappyGhast) ShearHarness(tx *world.Tx, _ world.Entity) bool {
	b := h.state()
	if !b.harness || b.hasRiders() {
		return false
	}
	if b.harnessName != "" {
		if it, ok := world.ItemByName(b.harnessName, 0); ok {
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: h.Position()}, item.NewStack(it, 1)))
		}
	}
	b.harness = false
	b.harnessName = ""
	h.viewArmour(tx)
	tx.PlaySound(h.Position(), sound.Custom{Name: "entity.happy_ghast.unequip", Volume: 1, Pitch: 1})
	return true
}
func (h *HappyGhast) Harnessed() bool        { return h.state().harness }
func (h *HappyGhast) Baby() bool             { return h.state().age < 0 }
func (h *HappyGhast) AgeTicks() int          { return h.state().age }
func (h *HappyGhast) Health() float64        { return h.state().health.Health() }
func (h *HappyGhast) MaxHealth() float64     { return h.state().health.MaxHealth() }
func (h *HappyGhast) SetMaxHealth(v float64) { h.state().health.SetMaxHealth(v) }
func (h *HappyGhast) Dead() bool             { return h.Health() <= 0 }

// Panicking reports whether the ghastling flees from danger.
func (h *HappyGhast) Panicking() bool { return h.state().panicking() }
func (h *HappyGhast) Heal(v float64, _ world.HealingSource) float64 {
	if v <= 0 || h.Dead() {
		return 0
	}
	old := h.Health()
	h.state().health.AddHealth(v)
	return h.Health() - old
}
func (h *HappyGhast) Hurt(v float64, src world.DamageSource) (float64, bool) {
	b := h.state()
	if v < 0 || h.Dead() {
		return 0, false
	}
	var ok bool
	if v, ok = b.ai.DamageCooldown(h.tx, v); !ok {
		return 0, false
	}
	if v, ok = mobEffectDamage(b.effects, v, src); !ok {
		return 0, false
	}
	old := h.Health()
	b.health.AddHealth(-v)
	b.ai.Hurt(src)
	resetLove(h)
	onMobHurt(h.tx, h)
	if h.Dead() {
		h.viewAction(DeathAction{})
		dropAllDeathLoot(h.tx, h, src)
		_ = h.CloseIn(h.tx)
	} else {
		h.viewAction(HurtAction{})
	}
	return old - h.Health(), true
}
func (h *HappyGhast) KnockBack(src mgl64.Vec3, f, height float64) {
	knockBack(h, src, f, height)
}
func (h *HappyGhast) Speed() float64             { return h.state().speed }
func (h *HappyGhast) SetSpeed(v float64)         { h.state().speed = v }
func (h *HappyGhast) AddEffect(e effect.Effect)  { h.state().effects.Add(e, h) }
func (h *HappyGhast) RemoveEffect(t effect.Type) { h.state().effects.Remove(t, h) }
func (h *HappyGhast) Effects() []effect.Effect   { return h.state().effects.Effects() }

// SetAge sets the age of the happy ghast in ticks; negative ages are
// ghastlings growing up.
func (h *HappyGhast) SetAge(age int) { setAge(h, min(age, 0)) }

// InLove always reports false: happy ghasts do not fall in love.
func (h *HappyGhast) InLove() bool { return false }

func (h *HappyGhast) breedingState() *breeding                              { return &h.state().breeding }
func (h *HappyGhast) ageTicks() *int                                        { return &h.state().age }
func (h *HappyGhast) breedingFood(stack item.Stack) bool                    { return inItemTag(stack, "happy_ghast_food") }
func (h *HappyGhast) canFallInLove() bool                                   { return false }
func (h *HappyGhast) breedOffspring(*world.Tx, breeder) *world.EntityHandle { return nil }

func (h *HappyGhast) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}
}
func (h *HappyGhast) BodyItem() item.Stack {
	b := h.state()
	if !b.harness || b.harnessName == "" {
		return item.Stack{}
	}
	i, ok := world.ItemByName(b.harnessName, 0)
	if !ok {
		return item.Stack{}
	}
	return item.NewStack(i, 1)
}
func (h *HappyGhast) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(h.tx, h, a)
}
func (h *HappyGhast) viewArmour(tx *world.Tx) {
	world.BroadcastEntityArmour(tx, h)
}

var _ Living = (*HappyGhast)(nil)
var _ VehicleInput = (*HappyGhast)(nil)
var _ VehicleController = (*HappyGhast)(nil)
var _ PassengerDismounter = (*HappyGhast)(nil)
var _ Harnessable = (*HappyGhast)(nil)
var _ Interactable = (*HappyGhast)(nil)
var _ breeder = (*HappyGhast)(nil)

func (b *happyGhastBehaviour) effectManager() *EffectManager { return b.effects }
