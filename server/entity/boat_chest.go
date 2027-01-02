package entity

import (
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

// NewChestBoat creates a new chest boat entity with the variant passed.
func NewChestBoat(opts world.EntitySpawnOpts, variant int) *world.EntityHandle {
	conf := chestBoatConf
	conf.Boat.Variant = variant
	return opts.New(entityChestBoatType, conf)
}

// ChestBoatBehaviourConfig configures chest boat behaviour.
type chestBoatBehaviourConfig struct {
	Boat boatBehaviourConfig
	Size int
}

// Apply applies the configuration to the entity data.
func (conf chestBoatBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new chest boat behaviour.
func (conf chestBoatBehaviourConfig) New() *ChestBoatBehaviour {
	if conf.Size <= 0 {
		conf.Size = 27
	}
	conf.Boat.MaxPassengers = 1
	base := conf.Boat.New()
	b := &ChestBoatBehaviour{
		boatBehaviour: base,
		containerSize: int32(conf.Size),
		viewerMu:      new(sync.RWMutex),
		viewers:       make(map[block.ContainerViewer]struct{}, 1),
	}
	b.inv = inventory.New(conf.Size, func(slot int, _, after item.Stack) {
		b.viewerMu.RLock()
		defer b.viewerMu.RUnlock()
		for viewer := range b.viewers {
			viewer.ViewSlotChange(slot, after)
		}
	})
	return b
}

// ChestBoatBehaviour implements behaviour for chest boats.
type ChestBoatBehaviour struct {
	*boatBehaviour

	inv *inventory.Inventory

	viewerMu *sync.RWMutex
	viewers  map[block.ContainerViewer]struct{}

	containerSize int32
}

// Base returns the base boat behaviour.
func (b *ChestBoatBehaviour) base() *boatBehaviour {
	return b.boatBehaviour
}

// Inventory returns the chest boat inventory.
func (b *ChestBoatBehaviour) Inventory() *inventory.Inventory {
	return b.inv
}

// ContainerKind returns ContainerChestBoat, the kind of container the chest
// of a chest boat is.
func (b *ChestBoatBehaviour) ContainerKind() ContainerKind {
	return ContainerChestBoat
}

// ContainerSize returns the container size metadata value.
func (b *ChestBoatBehaviour) ContainerSize() int32 {
	return b.containerSize
}

// ContainerStrengthModifier returns the container strength metadata value.
func (b *ChestBoatBehaviour) ContainerStrengthModifier() int32 {
	return 0
}

// AddViewer adds an inventory viewer.
func (b *ChestBoatBehaviour) AddViewer(v block.ContainerViewer) {
	b.viewerMu.Lock()
	b.viewers[v] = struct{}{}
	b.viewerMu.Unlock()
}

// RemoveViewer removes an inventory viewer.
func (b *ChestBoatBehaviour) RemoveViewer(v block.ContainerViewer) {
	b.viewerMu.Lock()
	delete(b.viewers, v)
	b.viewerMu.Unlock()
}

// ChestBoat is a chest boat entity.
type ChestBoat struct {
	*Boat
}

func (b *ChestBoat) chest() *ChestBoatBehaviour {
	if beh, ok := b.Behaviour().(*ChestBoatBehaviour); ok {
		return beh
	}
	return nil
}

// JavaEntityID returns the Java entity type of the chest boat, which names its
// wood like the chest boat item does.
func (b *ChestBoat) CanonicalEntityID() string {
	id, _ := item.ChestBoat{Variant: item.BoatVariantFromInt(int(b.base().Variant()))}.EncodeItem()
	return id
}

// Interact handles interaction with a chest boat.
func (b *ChestBoat) Interact(tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	beh := b.chest()
	if beh == nil {
		return false
	}
	if sneaking, ok := user.(interface{ Sneaking() bool }); ok && sneaking.Sneaking() {
		if opener, ok := user.(ContainerOpener); ok {
			opener.OpenEntityContainer(b, beh.Inventory(), beh.ContainerKind(), tx)
			return true
		}
		return false
	}
	return b.Boat.Interact(tx, user, ctx)
}

// Destroy destroys the chest boat.
func (b *ChestBoat) Destroy(tx *world.Tx, src world.DamageSource, causer world.Entity) bool {
	beh := b.chest()
	if beh == nil {
		_ = b.CloseIn(tx)
		return true
	}
	damage := minecartDamageFromSource(src, causer)
	if damage >= 40 || beh.Hurt(damage) {
		for _, stack := range beh.inv.Clear() {
			if stack.Empty() {
				continue
			}
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: b.Position()}, stack))
		}
		beh.DismountAll(b.Ent, tx)
		if canDropMinecart(causer, tx.World()) {
			stack := item.NewStack(item.ChestBoat{Variant: item.BoatVariantFromInt(int(beh.variant))}, 1)
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: b.Position()}, stack))
		}
		_ = b.CloseIn(tx)
		return true
	}
	beh.broadcastState(b.Ent, tx)
	return true
}

// AddViewer adds an inventory viewer for the chest boat.
func (b *ChestBoat) AddViewer(v block.ContainerViewer) {
	if beh := b.chest(); beh != nil {
		beh.AddViewer(v)
	}
}

// RemoveViewer removes an inventory viewer for the chest boat.
func (b *ChestBoat) RemoveViewer(v block.ContainerViewer) {
	if beh := b.chest(); beh != nil {
		beh.RemoveViewer(v)
	}
}

// ChestBoatType is a world.EntityType implementation for chest boats.
var entityChestBoatType chestBoatType

type chestBoatType struct{}

func (chestBoatType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &ChestBoat{Boat: &Boat{Ent: &Ent{tx: tx, handle: handle, data: data}}}
}

func (chestBoatType) EncodeEntity() string   { return "minecraft:chest_boat" }
func (chestBoatType) NetworkOffset() float64 { return boatNetworkOffset }
func (chestBoatType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.7, 0, -0.7, 0.7, 0.455, 0.7)
}

func (chestBoatType) DecodeNBT(m map[string]any, data *world.EntityData) {
	m = vehicleNBTFields(m)
	conf := chestBoatConf
	beh := conf.New()
	if v, ok := m["Variant"]; ok {
		beh.variant = readNBTInt(v)
	}
	nbtconv.InvFromNBT(beh.inv, nbtconv.Slice(m, "Items"), m)
	data.Data = beh
}

func (chestBoatType) EncodeNBT(data *world.EntityData) map[string]any {
	beh, ok := data.Data.(*ChestBoatBehaviour)
	if !ok {
		return map[string]any{}
	}
	return vehicleNBTWithState(data, map[string]any{
		"Variant": beh.variant,
		"Items":   nbtconv.InvToNBT(beh.inv),
	})
}

var chestBoatConf = chestBoatBehaviourConfig{
	Boat: boatBehaviourConfig{MaxPassengers: 1},
	Size: 27,
}
