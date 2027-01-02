package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type llama struct{ *Mount }
type TraderLlama struct{ *Mount }

var (
	llamaType       = llamaSpecies("llama", func(m *Mount) world.Entity { return &llama{m} })
	traderLlamaType = llamaSpecies("trader_llama", func(m *Mount) world.Entity { return &TraderLlama{m} })
)

func llamaSpecies(name string, wrap func(*Mount) world.Entity) *mountType {
	return &mountType{native: name, width: .9, height: 1.87, babyScale: .5, health: 53, speed: .175, jump: .5,
		stepHeight: 1, containerSize: 16, maxTemper: 30, canChest: true,
		newBehaviour: newLlamaBehaviour, wrap: wrap}
}

func NewLlama(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountLlama).spawn(o)
}

func NewTraderLlama(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountTraderLlama).spawn(o)
}

type llamaBehaviour struct {
	mountBase
	seats         [1]*world.EntityHandle
	carpet        item.Stack
	traderDespawn int
	// Each llama follows its head and leads its tail.
	caravanHead, caravanTail *world.EntityHandle
	didSpit                  bool
	strength                 int32
}

func newLlamaBehaviour(t *mountType, c mountConfig) mountData {
	b := &llamaBehaviour{strength: int32(max(1, min(c.Strength, 5)))}
	b.init(t, c, b.seats[:], &b.carpet)
	return b
}

func (b *llamaBehaviour) readMountState(state map[string]any) {
	if _, ok := state["DespawnDelay"]; ok {
		b.traderDespawn = int(nbtconv.Int32(state, "DespawnDelay"))
	}
}

func (b *llamaBehaviour) writeMountState(state map[string]any) {
	state["Strength"] = b.strength
	if b.species == traderLlamaType {
		state["DespawnDelay"] = int32(b.traderDespawn)
	}
}

func (b *llamaBehaviour) fillMountState(s *MountState) {
	s.Strength, s.MaxStrength = b.strength, 5
}

func (m *Mount) Strength() int {
	if b, ok := m.Behaviour().(*llamaBehaviour); ok {
		return int(b.strength)
	}
	return 1
}

func (b *llamaBehaviour) chestSize() int { return int(b.strength) * 3 }
func (*llamaBehaviour) wearable(s item.Stack) bool {
	_, carpet := s.Item().(block.Carpet)
	return carpet
}

func (*llamaBehaviour) passengerOffset(int) mgl64.Vec3        { return mgl64.Vec3{0, 1.55, 0} }
func (*llamaBehaviour) riderPosition(world.Entity) mgl64.Vec3 { return mgl64.Vec3{0, 1.17, -.3} }

func (b *llamaBehaviour) tickMount(m *Mount, tx *world.Tx) bool {
	b.effects.Tick(m, tx)
	return b.species != traderLlamaType || !b.traderLlamaDespawn(m.Ent, tx)
}

func (b *llamaBehaviour) ledByTrader(e *Ent, tx *world.Tx) bool {
	if b.species != traderLlamaType {
		return false
	}
	_, led := leashedTrader(e, tx)
	return led
}

// leashedTrader returns the wandering trader whose lead holds the mob.
func leashedTrader(e *Ent, tx *world.Tx) (world.Entity, bool) {
	if e == nil || e.H() == nil || tx == nil {
		return nil, false
	}
	id := e.HolderLeashID()
	if id == 0 {
		return nil, false
	}
	candidate, ok := tx.EntityByUniqueID(id)
	if !ok {
		return nil, false
	}
	trader, ok := DefaultRegistry.Lookup("minecraft:wandering_trader")
	if !ok || candidate.H().Type() != trader {
		return nil, false
	}
	return candidate, true
}

// traderLlamaDespawn ports TraderLlama.maybeDespawn: an untamed, unnamed
// trader llama that no player rides and that is free or on its trader's
// lead leaves together with its trader, or 47999 ticks after it lost it.
func (b *llamaBehaviour) traderLlamaDespawn(e *Ent, tx *world.Tx) bool {
	trader, leashedToTrader := leashedTrader(e, tx)
	if b.tamed || e.data.Name != "" || e.HolderLeashID() != 0 && !leashedToTrader || b.riddenByPlayer() {
		return false
	}
	if b.traderDespawn == 0 {
		b.traderDespawn = 47999
	}
	if holder, ok := trader.(interface{ DespawnDelay() int }); ok {
		b.traderDespawn = holder.DespawnDelay() - 1
	} else {
		b.traderDespawn--
	}
	if b.traderDespawn > 0 {
		return false
	}
	e.DetachLeash(tx, false)
	_ = e.CloseIn(tx)
	return true
}

func (*llamaBehaviour) breedingFood(stack item.Stack) bool {
	return itemNamed(stack, "minecraft:wheat", "minecraft:hay_block")
}

func (b *llamaBehaviour) handleEating(m *Mount, user item.User, stack item.Stack) bool {
	name, _ := stack.Item().EncodeItem()
	heal, grow, temper, love := 0.0, 0, 0, false
	switch name {
	case "minecraft:wheat":
		heal, grow, temper = 2, 10, 3
	case "minecraft:hay_block":
		heal, grow, temper, love = 10, 90, 6, true
	}

	return b.feed(m, user, heal, grow, temper, love)
}

func (*llamaBehaviour) canMate(other *Mount) bool {
	_, ok := other.Behaviour().(*llamaBehaviour)
	return ok
}

func (b *llamaBehaviour) offspring(m, other *Mount, r *vanilla.Random) mountConfig {
	// The young of trader llamas are ordinary llamas too.
	c := inheritedMountConfig(mountLlama, m, other, r)
	ob := other.Behaviour().(*llamaBehaviour)
	strength := randInt(r, int(max(b.strength, ob.strength))) + 1
	if r.NextFloat() < .03 {
		strength++
	}
	c.Strength = min(strength, 5)
	c.Variant = randomParent(r, b.variant, ob.variant)

	return c
}

func (b *llamaBehaviour) finalizeMount(_ *Mount, _ string, random *vanilla.Random, data *mountSpawnGroup, grouped bool) (float32, bool) {
	// Llama.setRandomStrength and the shared colour of LlamaGroupData,
	// which keeps the default chance of babies.
	strengths := int32(3)
	if random.NextFloat() < .04 {
		strengths = 5
	}
	b.strength = 1 + random.NextInt(strengths)
	if grouped {
		b.variant = data.variant
	} else {
		b.variant = int(random.NextInt(4))
	}

	data.variant = b.variant
	b.health.SetMaxHealth(horseMaxHealth(random))
	return .05, b.species != traderLlamaType || grouped
}

type llamaSpitType struct{}

var entityLlamaSpitType llamaSpitType

func NewLlamaSpit(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	conf := ProjectileBehaviourConfig{Gravity: .03, Drag: .01, Damage: 1}
	if owner != nil {
		conf.Owner = owner.H()
	}
	return opts.New(entityLlamaSpitType, conf)
}

func (llamaSpitType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		d.Data = ProjectileBehaviourConfig{Gravity: .03, Drag: .01, Damage: 1}.New()
	}
	return &Ent{tx: tx, handle: h, data: d}
}

func (llamaSpitType) EncodeEntity() string { return "minecraft:llama_spit" }
func (llamaSpitType) BBox(world.Entity) cube.BBox {
	return cube.Box(-.125, -.125, -.125, .125, .125, .125)
}

func (llamaSpitType) DecodeNBT(_ map[string]any, d *world.EntityData) {
	d.Data = ProjectileBehaviourConfig{Gravity: .03, Drag: .01, Damage: 1}.New()
}

func (llamaSpitType) EncodeNBT(*world.EntityData) map[string]any { return nil }
