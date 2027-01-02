package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// Interact ports mobInteract of the horse species.
func (m *Mount) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	if user == nil {
		return false
	}
	held, _ := user.HeldItems()
	sneaking := false
	if s, ok := user.(interface{ Sneaking() bool }); ok {
		sneaking = s.Sneaking()
	}

	if special, ok := m.Behaviour().(interface {
		interactMount(*Mount, *world.Tx, item.User, *item.UseContext, item.Stack, bool) bool
	}); ok {
		return special.interactMount(m, tx, user, ctx, held, sneaking)
	}
	return m.interactHorse(tx, user, ctx, held, sneaking)
}

func (m *Mount) interactHorse(tx *world.Tx, user item.User, ctx *item.UseContext, held item.Stack, sneaking bool) bool {
	b := m.b()
	baby := b.ageTicks < 0
	// Horse, AbstractChestedHorse and ZombieHorse.mobInteract.
	if !b.vehicle() && !(!baby && b.tamed && sneaking) && (!baby || !itemNamed(held, "minecraft:golden_dandelion")) && !held.Empty() {
		if m.breedingFood(held) {
			return m.fedFood(user, held, ctx)
		}
		if !b.tamed {
			b.makeMad(m)
			return true
		}
		if _, chest := held.Item().(block.Chest); chest && m.attachChest(tx) {
			ctx.SubtractFromCount(1)
			return true
		}
	}
	return m.interactAbstractHorse(tx, user, ctx, held, sneaking)
}

// attachChest puts a chest on a donkey, mule or llama that has none, as
// AbstractChestedHorse.mobInteract does, and reports whether it did.
func (m *Mount) attachChest(tx *world.Tx) bool {
	b := m.b()
	if b.chested || !b.species.canChest {
		return false
	}
	b.chested = true
	b.chestItems = make([]item.Stack, m.mountData().chestSize())
	b.chestInv = nil
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.horse.armor", Volume: 1, Pitch: 1})
	m.updateState()
	return true
}

// dispenserEquip equips one item of the stack that a dispenser gives the
// mount, as the dispenser behaviours of Java do. A tamed horse takes a saddle,
// horse armour or a carpet by LivingEntity.canEquipWithDispenser and
// AbstractHorse.canDispenserEquipIntoSlot, and a tamed donkey, mule or llama
// without a chest takes the chest behaviour of Items.CHEST. It reports whether
// the mount took the item.
func (m *Mount) dispenserEquip(tx *world.Tx, stack item.Stack) bool {
	if m.Dead() || !m.b().tamed {
		return false
	}
	if _, chest := stack.Item().(block.Chest); chest {
		return m.attachChest(tx)
	}
	return m.equip(tx, stack, &item.UseContext{})
}

// interactAbstractHorse ports AbstractHorse.mobInteract: a tamed adult opens
// its inventory to a sneaking player and takes a saddle or body armour, and
// otherwise the player gets on.
func (m *Mount) interactAbstractHorse(tx *world.Tx, user item.User, ctx *item.UseContext, held item.Stack, sneaking bool) bool {
	b := m.b()
	if b.vehicle() || b.ageTicks < 0 {
		return feedBreeder(m, user, ctx)
	}
	if b.tamed && sneaking {
		if opener, ok := user.(ContainerOpener); ok {
			if b.chested {
				opener.OpenEntityContainer(m, m.Inventory(), ContainerMount, tx)
			} else {
				opener.OpenEntityContainer(m, m.gearInventory(), ContainerMount, tx)
			}
			return true
		}
	}
	if !held.Empty() && m.equip(tx, held, ctx) {
		return true
	}
	return m.doPlayerRide(tx, user)
}

// fedFood ports AbstractHorse.fedFood: food the mount eats is used up.
func (m *Mount) fedFood(user item.User, held item.Stack, ctx *item.UseContext) bool {
	if !m.mountData().handleEating(m, user, held) {
		return false
	}
	if ctx != nil {
		ctx.SubtractFromCount(1)
	}
	return true
}

// doPlayerRide gets the user on the mount, unless it is a trader llama its
// trader leads.
func (m *Mount) doPlayerRide(tx *world.Tx, user item.User) bool {
	if f, ok := m.Behaviour().(interface{ ledByTrader(*Ent, *world.Tx) bool }); ok && f.ledByTrader(m.Ent, tx) {
		return false
	}
	return m.Mount(tx, user)
}

// equip ports the saddle and body armour Equippable components: a tamed
// adult takes a saddle, a horse or zombie horse horse armour and a llama a
// carpet.
func (m *Mount) equip(tx *world.Tx, held item.Stack, ctx *item.UseContext) bool {
	b := m.b()
	if !b.tamed || b.ageTicks < 0 {
		return false
	}
	if _, saddle := held.Item().(item.Saddle); saddle {
		if b.saddled || !b.species.canSaddle {
			return false
		}
		b.saddled = true
		if b.gearInv != nil {
			_ = b.gearInv.SetItem(0, item.NewStack(item.Saddle{}, 1))
		}
		ctx.SubtractFromCount(1)
		tx.PlaySound(m.Position(), sound.Event{Name: "saddle", Entity: m.H().Type().EncodeEntity()})
		m.updateState()
		return true
	}
	if !b.bodyItem().Empty() || !m.mountData().wearable(held) {
		return false
	}
	b.setBodyItem(held.Grow(1 - held.Count()))
	if b.gearInv != nil {
		_ = b.gearInv.SetItem(1, b.bodyItem())
	}
	ctx.SubtractFromCount(1)
	tx.PlaySound(m.Position(), sound.Event{Name: "armor", Entity: m.H().Type().EncodeEntity()})
	m.viewArmour(tx)
	return true
}

func (m *Mount) breedingFood(stack item.Stack) bool {
	return m.mountData().breedingFood(stack)
}

// InLove reports whether the mount is in love, looking for a partner.
func (m *Mount) InLove() bool             { return m.b().breeding.InLove() }
func (m *Mount) currentTx() *world.Tx     { return m.tx }
func (m *Mount) breedingState() *breeding { return &m.b().breeding }
func (m *Mount) ageTicks() *int           { return &m.b().ageTicks }

func (b *mountBase) bodyItem() item.Stack {
	if b.body == nil {
		return item.Stack{}
	}
	return *b.body
}

func (b *mountBase) setBodyItem(s item.Stack) {
	if b.body == nil {
		// Preserve body equipment read from native data even on mounts
		// that do not normally accept any.
		if s.Empty() {
			return
		}
		b.body = new(item.Stack)
	}
	*b.body = s
}

func (m *Mount) Armor() item.Stack { return m.b().bodyItem() }
func (m *Mount) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}
}

// BodyItem returns the horse armour or llama carpet the mount wears.
func (m *Mount) BodyItem() item.Stack { return m.b().bodyItem() }
func (m *Mount) viewArmour(tx *world.Tx) {
	world.BroadcastEntityArmour(tx, m)
}

func (m *Mount) Inventory() *inventory.Inventory {
	family := m.mountData()
	return family.base().chestInventory(family.chestSize())
}
func (m *Mount) InventorySize() int { return len(m.b().chestItems) }
func (m *Mount) InventoryItem(slot int) (item.Stack, bool) {
	b := m.b()
	if slot < 0 || slot >= len(b.chestItems) {
		return item.Stack{}, false
	}
	return b.chestItems[slot], true
}

func (m *Mount) SetInventoryItem(slot int, s item.Stack) bool {
	b := m.b()
	if slot < 0 || slot >= len(b.chestItems) {
		return false
	}
	return m.Inventory().SetItem(slot, s) == nil
}

func (m *Mount) gearInventory() *inventory.Inventory {
	b := m.b()
	if b.gearInv == nil {
		family := m.mountData()
		b.gearInv = inventory.New(2, func(slot int, _, after item.Stack) {
			switch slot {
			case 0:
				b.saddled = !after.Empty()
			case 1:
				b.setBodyItem(after)
			}
		})
		b.gearInv.SlotValidatorFunc(func(s item.Stack, slot int) bool {
			if s.Empty() {
				return true
			}
			if slot == 0 {
				_, ok := s.Item().(item.Saddle)
				return ok && b.species.canSaddle
			}
			return family.wearable(s)
		})
		if b.saddled {
			_ = b.gearInv.SetItem(0, item.NewStack(item.Saddle{}, 1))
		}
		if body := b.bodyItem(); !body.Empty() {
			_ = b.gearInv.SetItem(1, body)
		}
	}
	return b.gearInv
}

func (m *Mount) CanEquipHarness(world.Entity) bool                                 { return false }
func (m *Mount) EquipHarness(_ *world.Tx, _ world.Entity, harness world.Item) bool { return false }
func (m *Mount) Tamed() bool                                                       { return m.b().tamed }
func (m *Mount) Saddled() bool                                                     { return m.b().saddled }
func (m *Mount) Chested() bool                                                     { return m.b().chested }

// Temper returns how used to riders an untamed horse is.
func (m *Mount) Temper() int { return m.b().temper }

// Variant returns the colour of a horse or llama by Bedrock's number, which
// the world format saves in the low byte of the variant and Bedrock clients
// are sent.
func (m *Mount) Variant() int32 { return int32(m.b().variant & 0xff) }

func (m *Mount) AgeTicks() int { return m.b().ageTicks }

// updateState shows viewers the mount's flags and inventory.
func (m *Mount) updateState() {
	world.BroadcastEntityState(m.tx, m)
}

// MountState is the state clients show of a mount.
type MountState struct {
	Saddled, Tamed, Chested, Sitting bool
	// Controlled is set on a saddled mount a player can steer, which can
	// then power jump, or dash for camels.
	Controlled, PowerJump, Dash bool
	// Rearing is set for the species that rear and eat grass. Eating and
	// Standing tell if such a mount eats or stands on its hind legs, the
	// flags Java keeps in AbstractHorse.
	Rearing, Eating, Standing bool
	// ContainerSize is the size of the horse inventory of a tamed mount.
	ContainerSize int32
	// Strength and MaxStrength are the strength of a llama. MaxStrength is
	// 0 for the other species.
	Strength, MaxStrength int32
}

// MountState returns the flags and inventory dimensions shown to clients.
func (m *Mount) MountState() MountState {
	b := m.b()
	s := MountState{
		Saddled: b.saddled, Tamed: b.tamed, Chested: b.chested, Controlled: b.saddled,
		PowerJump: b.saddled, Rearing: b.species.rears, Eating: b.eating, Standing: b.standCounter > 0,
	}
	if b.tamed {
		s.ContainerSize = b.species.containerSize
	}
	if f, ok := m.Behaviour().(interface{ fillMountState(*MountState) }); ok {
		f.fillMountState(&s)
	}
	return s
}

func (b *mountBase) chestInventory(slots int) *inventory.Inventory {
	if b.chestInv == nil && b.chested {
		size := max(slots, len(b.chestItems), 1)
		if len(b.chestItems) < size {
			b.chestItems = append(b.chestItems, make([]item.Stack, size-len(b.chestItems))...)
		}
		b.chestInv = inventory.New(size, func(slot int, _, after item.Stack) {
			if slot >= 0 && slot < len(b.chestItems) {
				b.chestItems[slot] = after
			}
		})
		for slot, s := range b.chestItems {
			_ = b.chestInv.SetItem(slot, s)
		}
	}
	return b.chestInv
}

// Donkeys and mules carry five columns of three. Llamas override this.
func (*mountBase) chestSize() int { return 15 }

// dropCustomDeathLoot drops the saddle and body armour or carpet, which the
// player equipped and Java therefore always drops.
func (m *Mount) dropCustomDeathLoot(bool, int) {
	b := m.b()
	saddled, armor := b.saddled, b.bodyItem()
	b.saddled = false
	b.setBodyItem(item.Stack{})
	if b.gearInv != nil {
		b.gearInv.Clear()
	}
	if saddled {
		dropMobEquipment(m.tx, m, item.NewStack(item.Saddle{}, 1), 2, false, 0)
	}
	dropMobEquipment(m.tx, m, armor, 2, false, 0)
}

// dropEquipment ports AbstractChestedHorse.dropEquipment: the chest and its
// contents drop.
func (m *Mount) dropEquipment() {
	b := m.b()
	if !b.chested {
		return
	}
	b.chested = false
	var items []item.Stack
	if b.chestInv != nil {
		items = b.chestInv.Clear()
	} else {
		items = append([]item.Stack(nil), b.chestItems...)
		clear(b.chestItems)
	}
	for _, stack := range items {
		if !stack.Empty() {
			m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, stack))
		}
	}
	m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, item.NewStack(block.Chest{}, 1)))
}
