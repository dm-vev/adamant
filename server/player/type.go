package player

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"sync/atomic"
)

// Type is a world.EntityType implementation for Player.
var Type ptype

type ptype struct{}

func (t ptype) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	pd := data.Data.(*playerData)
	p := &Player{
		tx:         tx,
		handle:     handle,
		data:       data,
		playerData: pd,
	}

	pd.offHand.SlotValidatorFunc(func(s item.Stack, _ int) bool {
		if s.Empty() || pd.allowAnyOffHand.Load() {
			return true
		}
		it, allowedInOffhand := s.Item().(item.OffHand)
		return allowedInOffhand && it.OffHand()
	})

	if pd.c != nil {
		viewInventories(tx, p)
	} else {
		pd.inv.SlotFunc(func(slot int, before, after item.Stack) {
			pd.invVersion.Add(1)
			pd.trackMapSlot(before, after)
			if slot == int(atomic.LoadUint32(p.heldSlot)) {
				p.broadcastItems(slot, before, after)
			}
		})
		pd.offHand.SlotFunc(func(slot int, before, after item.Stack) {
			pd.trackMapSlot(before, after)
			p.broadcastItems(slot, before, after)
		})
		pd.armour.Inventory().SlotFunc(func(slot int, before, after item.Stack) {
			pd.trackMapSlot(before, after)
			if slot == 0 {
				pd.refreshTurtleHelmet()
			}
			p.broadcastArmour(slot, before, after)
		})
	}
	pd.initInventoryTracking()
	return p
}

func (ptype) EncodeEntity() string { return "minecraft:player" }

// NetworkOffset returns the height of the origin of a Bedrock actor of the
// type above its feet, which the world format and the physics ported from
// BDS use.
func (ptype) NetworkOffset() float64 { return 1.62001 }
func (ptype) BBox(e world.Entity) cube.BBox {
	p := e.(*Player)
	s := p.Scale()
	_, sleeping := p.Sleeping()
	switch {
	case sleeping:
		return cube.Box(-0.1*s, 0, -0.1*s, 0.1*s, 0.2*s, 0.1*s)
	case p.Gliding(), p.Swimming(), p.Crawling():
		return cube.Box(-0.3*s, 0, -0.3*s, 0.3*s, 0.6*s, 0.3*s)
	case p.Sneaking():
		return cube.Box(-0.3*s, 0, -0.3*s, 0.3*s, 1.49*s, 0.3*s)
	default:
		return cube.Box(-0.3*s, 0, -0.3*s, 0.3*s, 1.8*s, 0.3*s)
	}
}
func (t ptype) DecodeNBT(map[string]any, *world.EntityData) {}
func (t ptype) EncodeNBT(*world.EntityData) map[string]any  { return nil }
