package entity

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// HopperMinecartType is a world.EntityType implementation for hopper minecarts.
var entityHopperMinecartType hopperMinecartType

type hopperMinecartType struct{}

func (hopperMinecartType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &minecartContainer{minecart: &minecart{Ent: &Ent{tx: tx, handle: handle, data: data}}}
}

func (hopperMinecartType) EncodeEntity() string { return "minecraft:hopper_minecart" }

func (hopperMinecartType) BBox(e world.Entity) cube.BBox { return minecartBBox(e) }
func (hopperMinecartType) NetworkOffset() float64        { return minecartNetworkOffset }

func (hopperMinecartType) DecodeNBT(m map[string]any, data *world.EntityData) {
	m = vehicleNBTFields(m)
	beh := hopperMinecartConf.New()
	readMinecartDisplayNBT(beh.minecartBehaviour, m)
	nbtconv.InvFromNBT(beh.inv, nbtconv.Slice(m, "Items"), m)
	beh.transferCooldown = readNBTInt(m["TransferCooldown"])
	if enabled, ok := m["Enabled"]; ok {
		beh.enabled = readNBTBool(enabled)
	}
	data.Data = beh
}

func (hopperMinecartType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*hopperMinecartBehaviour)
	items := nbtconv.InvToNBT(b.inv)
	if items == nil {
		items = []map[string]any{}
	}
	m := map[string]any{"Items": items, "TransferCooldown": b.transferCooldown, "Enabled": b.enabled}
	writeMinecartDisplayNBT(b.minecartBehaviour, m)
	return vehicleNBTWithState(data, m)
}

type hopperMinecartBehaviourConfig struct {
	minecartContainerBehaviourConfig
}

func (conf hopperMinecartBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

func (conf hopperMinecartBehaviourConfig) New() *hopperMinecartBehaviour {
	return &hopperMinecartBehaviour{minecartContainerBehaviour: conf.minecartContainerBehaviourConfig.New(), enabled: true}
}

// HopperMinecartBehaviour adds item transfer behaviour to a container minecart.
type hopperMinecartBehaviour struct {
	*minecartContainerBehaviour
	transferCooldown int32
	enabled          bool
}

// Tick moves the minecart and transfers items when its cooldown permits.
func (b *hopperMinecartBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	movement := b.minecartBehaviour.Tick(e, tx)
	if b.transferCooldown > 0 {
		b.transferCooldown--
		return movement
	}
	if !b.enabled {
		return movement
	}
	pos := cube.PosFromVec3(e.Position())
	// The native cart collects from above/world items; it does not push into
	// a container beneath it. A separate hopper can extract its inventory.
	if b.pull(pos.Side(cube.FaceUp), tx) || b.collectItem(e, tx) {
		b.transferCooldown = 1
	}
	return movement
}

func (b *hopperMinecartBehaviour) Activate(_ *Ent, _ *world.Tx, powered bool) { b.enabled = !powered }

func (b *hopperMinecartBehaviour) pull(pos cube.Pos, tx *world.Tx) bool {
	origin := tx.Block(pos)
	if extractable, ok := origin.(block.HopperExtractable); ok {
		tmp := block.NewHopper()
		tmpInv := tmp.Inventory(tx, pos)
		orig := b.inv.Slots()
		for slot, stack := range orig {
			if slot < tmpInv.Size() && !stack.Empty() {
				_ = tmpInv.SetItem(slot, stack)
			}
		}
		if !extractable.ExtractItem(tmp, pos, tx) {
			return false
		}
		for slot, updated := range tmpInv.Slots() {
			if slot < len(orig) && (updated.Count() != orig[slot].Count() || !updated.Equal(orig[slot])) {
				_ = b.inv.SetItem(slot, updated)
			}
		}
		return true
	}
	source, ok := origin.(block.Container)
	if !ok {
		return false
	}
	for slot, stack := range source.Inventory(tx, pos).Slots() {
		if stack.Empty() {
			continue
		}
		one := stack.Grow(1 - stack.Count())
		if added, _ := b.inv.AddItem(one); added != 1 {
			continue
		}
		_ = source.Inventory(tx, pos).SetItem(slot, stack.Grow(-1))
		block.NotifyComparatorUpdate(pos, tx)
		return true
	}
	return false
}

func (b *hopperMinecartBehaviour) collectItem(e *Ent, tx *world.Tx) bool {
	box := e.H().Type().BBox(e).Translate(e.Position()).GrowVec3(mgl64.Vec3{0.25, 0.25, 0.25})
	for candidate := range tx.EntitiesWithin(box) {
		itemEntity, ok := candidate.(*Ent)
		if !ok || itemEntity.H().Type() != ItemType {
			continue
		}
		behaviour, ok := itemEntity.Behaviour().(mutableItemStack)
		if !ok {
			continue
		}
		stack := behaviour.Item()
		added, _ := b.inv.AddItem(stack)
		if added == 0 {
			continue
		}
		if added == stack.Count() {
			_ = itemEntity.CloseIn(tx)
		} else {
			behaviour.setCount(itemEntity, stack.Count()-added, tx)
		}
		return true
	}
	return false
}

var hopperMinecartConf = hopperMinecartBehaviourConfig{minecartContainerBehaviourConfig{
	Minecart: minecartBehaviourConfig{
		DisplayBlock:  block.Hopper{Facing: cube.FaceDown},
		DisplayOffset: minecartDisplayOffset,
		Rideable:      false,
	},
	Size: 5,
	Kind: ContainerMinecartHopper,
}}
