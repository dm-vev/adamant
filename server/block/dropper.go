package block

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Dropper is a redstone component that moves or ejects one random stored item when powered.
type Dropper struct {
	solid
	bass

	// Facing is the direction the dropper dispenses towards.
	Facing cube.Face
	// Triggered is whether the dropper has a dispense tick pending.
	Triggered bool
	// CustomName is displayed when the dropper is opened.
	CustomName string

	inventory *inventory.Inventory
	viewerMu  *sync.RWMutex
	viewers   map[ContainerViewer]struct{}
}

// NewDropper creates an initialised dropper with a nine-slot inventory.
func NewDropper() Dropper {
	m := new(sync.RWMutex)
	v := make(map[ContainerViewer]struct{}, 1)
	return Dropper{
		inventory: inventory.New(9, func(slot int, _, after item.Stack) {
			m.RLock()
			defer m.RUnlock()
			for viewer := range v {
				viewer.ViewSlotChange(slot, after)
			}
		}),
		viewerMu: m,
		viewers:  v,
	}
}

// ContainerSize returns the nine slots exposed by the native dropper.
func (Dropper) ContainerSize() int { return 9 }

// Inventory returns the dropper's nine-slot inventory.
func (d Dropper) Inventory(*world.Tx, cube.Pos) *inventory.Inventory { return d.inventory }

// WithName returns the dropper with the custom name passed.
func (d Dropper) WithName(a ...any) world.Item {
	d.CustomName = strings.TrimSuffix(fmt.Sprintln(a...), "\n")
	return d
}

// AddViewer adds a viewer to the dropper.
func (d Dropper) AddViewer(v ContainerViewer, _ *world.Tx, _ cube.Pos) {
	if d.viewerMu == nil {
		return
	}
	d.viewerMu.Lock()
	defer d.viewerMu.Unlock()
	d.viewers[v] = struct{}{}
}

// RemoveViewer removes a viewer from the dropper.
func (d Dropper) RemoveViewer(v ContainerViewer, _ *world.Tx, _ cube.Pos) {
	if d.viewerMu == nil {
		return
	}
	d.viewerMu.Lock()
	defer d.viewerMu.Unlock()
	delete(d.viewers, v)
}

// Activate opens the dropper's inventory.
func (Dropper) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User, _ *item.UseContext) bool {
	if opener, ok := u.(ContainerOpener); ok {
		opener.OpenBlockContainer(pos, tx)
		return true
	}
	return false
}

// UseOnBlock places the dropper facing away from the clicked face.
func (d Dropper) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, d)
	if !used {
		return false
	}
	d = NewDropper()
	d.Facing = placerFacing(user, pos)
	place(tx, pos, d, user, ctx)
	return placed(ctx)
}

// BreakInfo returns the dropper's breaking properties and drops its contents when broken.
func (d Dropper) BreakInfo() BreakInfo {
	return newBreakInfo(3.5, pickaxeHarvestable, pickaxeEffective, oneOf(Dropper{})).withBlastResistance(3.5).withBreakHandler(func(pos cube.Pos, tx *world.Tx, _ item.User) {
		if inv := d.Inventory(tx, pos); inv != nil {
			for _, stack := range inv.Clear() {
				dropItem(tx, stack, pos.Vec3())
			}
		}
	})
}

// RedstonePowerUpdate records rising and falling input edges.
func (d Dropper) RedstonePowerUpdate(_ cube.Pos, _ *world.Tx, power int) (world.Block, bool) {
	powered := power > 0
	if powered == d.Triggered {
		return d, false
	}
	d.Triggered = powered
	return d, true
}

// RedstonePowerPostUpdate schedules dispensing after an uncancelled rising edge.
func (d Dropper) RedstonePowerPostUpdate(pos cube.Pos, tx *world.Tx, _, after world.Block, oldPower, newPower int) {
	if oldPower == 0 && newPower > 0 {
		tx.ScheduleBlockUpdate(pos, after, gameTicks(4))
	}
}

func (d Dropper) ScheduledTick(pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	// The scheduled dispense is retained even if the signal falls before it
	// runs, matching the source block's rising-edge scheduling.
	slot := randomContainerSlot(d.inventory, tx.RandomUint32)
	if slot < 0 {
		playContainerSound(pos.Vec3(), tx, "block.click.fail")
		return
	}
	stack, _ := d.inventory.Item(slot)
	one := stack.Grow(1 - stack.Count())
	frontPos := pos.Side(d.Facing)
	front := tx.Block(frontPos)
	if container, ok := front.(Container); ok {
		// Native dispenseFrom selects once before pushOutItems; the latter
		// performs its own reservoir walk when it finds a container. The
		// outer candidate is used only by the world-ejection fallback.
		slot = randomContainerSlot(d.inventory, tx.RandomUint32)
		stack, _ = d.inventory.Item(slot)
		one = stack.Grow(1 - stack.Count())
		accepted := false
		if receiver, ok := front.(HopperInsertable); ok {
			// Use the destination's sided slot rules, with only the randomly
			// selected source item available. Do not let it choose another slot
			// from the dropper if that item cannot be accepted.
			transfer := Hopper{Facing: d.Facing, inventory: inventory.New(1, nil)}
			_ = transfer.inventory.SetItem(0, one)
			accepted = receiver.InsertItem(transfer, frontPos, tx)
		} else if inv := container.Inventory(tx, frontPos); inv != nil {
			_, err := inv.AddItemInSlotOrder(one)
			accepted = err == nil
		}
		if accepted {
			_ = d.inventory.SetItem(slot, stack.Grow(-1))
			notifyComparatorUpdate(pos, tx)
			notifyComparatorUpdate(frontPos, tx)
		}
		// A container that is full or rejects the item retains it in the
		// dropper. Only a missing container takes the world-ejection path.
		return
	}
	ejectContainerItem(pos, d.Facing, tx, one)
	playItemEjectionEffects(pos, d.Facing, tx)
	playContainerSound(pos.Vec3(), tx, "block.click")
	_ = d.inventory.SetItem(slot, stack.Grow(-1))
	notifyComparatorUpdate(pos, tx)
}

// EncodeItem ...
func (Dropper) EncodeItem() (name string, meta int16) { return "minecraft:dropper", 0 }

// EncodeBlock ...
func (d Dropper) EncodeBlock() (string, map[string]any) {
	return "minecraft:dropper", map[string]any{"facing_direction": int32(d.Facing), "triggered_bit": boolByte(d.Triggered)}
}

// EncodeNBT ...
func (d Dropper) EncodeNBT() map[string]any {
	if d.inventory == nil {
		facing, triggered, customName := d.Facing, d.Triggered, d.CustomName
		d = NewDropper()
		d.Facing, d.Triggered, d.CustomName = facing, triggered, customName
	}
	m := map[string]any{"id": "Dropper", "Items": nbtconv.InvToNBT(d.inventory)}
	if d.CustomName != "" {
		m["CustomName"] = d.CustomName
	}
	return m
}

// DecodeNBT ...
func (d Dropper) DecodeNBT(data map[string]any) any {
	facing, triggered := d.Facing, d.Triggered
	d = NewDropper()
	d.Facing, d.Triggered = facing, triggered
	d.CustomName = nbtconv.String(data, "CustomName")
	nbtconv.InvFromNBT(d.inventory, nbtconv.Slice(data, "Items"), data)
	return d
}

// allDroppers returns every dropper block state.
func allDroppers() (droppers []world.Block) {
	for _, face := range cube.Faces() {
		droppers = append(droppers, Dropper{Facing: face}, Dropper{Facing: face, Triggered: true})
	}
	return
}

// ContainerSize returns the nine slots of a dropper.
