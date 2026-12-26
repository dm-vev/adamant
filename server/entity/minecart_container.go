package entity

import (
	"log/slog"
	"sync"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// MinecartContainerBehaviourConfig configures a container minecart.
type minecartContainerBehaviourConfig struct {
	Minecart minecartBehaviourConfig
	Size     int
	// Kind is the kind of container the minecart is:
	// ContainerMinecartHopper for a hopper minecart, ContainerMinecartChest,
	// which any other kind is taken as, for a chest minecart.
	Kind ContainerKind
}

// Apply applies the configuration to the entity data.
func (conf minecartContainerBehaviourConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new container minecart behaviour.
func (conf minecartContainerBehaviourConfig) New() *minecartContainerBehaviour {
	base := conf.Minecart.New()
	b := &minecartContainerBehaviour{
		minecartBehaviour: base,
		kind:              conf.Kind,
		containerSize:     int32(conf.Size),
		viewerMu:          new(sync.RWMutex),
		viewers:           make(map[block.ContainerViewer]struct{}, 1),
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

// MinecartContainerBehaviour implements the behaviour for minecart containers.
type minecartContainerBehaviour struct {
	*minecartBehaviour

	inv *inventory.Inventory

	viewerMu *sync.RWMutex
	viewers  map[block.ContainerViewer]struct{}

	kind          ContainerKind
	containerSize int32
	lootTable     string
	lootSeed      int64
	destroyed     bool
}

// Base returns the base minecart behaviour.
func (b *minecartContainerBehaviour) Base() *minecartBehaviour {
	return b.minecartBehaviour
}

// ContainerKind returns the kind of container the minecart is:
// ContainerMinecartHopper for the kind of a hopper minecart,
// ContainerMinecartChest otherwise.
func (b *minecartContainerBehaviour) ContainerKind() ContainerKind {
	if b.kind == ContainerMinecartHopper {
		return ContainerMinecartHopper
	}
	return ContainerMinecartChest
}

// ContainerSize returns the container size for metadata.
func (b *minecartContainerBehaviour) ContainerSize() int32 {
	return b.containerSize
}

// ContainerStrengthModifier returns the strength modifier for metadata.
func (b *minecartContainerBehaviour) ContainerStrengthModifier() int32 {
	return 0
}

// Inventory returns the inventory of the minecart.
func (b *minecartContainerBehaviour) Inventory() *inventory.Inventory {
	return b.inv
}

// AddViewer adds a viewer to the minecart container.
func (b *minecartContainerBehaviour) AddViewer(v block.ContainerViewer) {
	b.viewerMu.Lock()
	defer b.viewerMu.Unlock()
	b.viewers[v] = struct{}{}
}

// RemoveViewer removes a viewer from the minecart container.
func (b *minecartContainerBehaviour) RemoveViewer(v block.ContainerViewer) {
	b.viewerMu.Lock()
	defer b.viewerMu.Unlock()
	delete(b.viewers, v)
}

// MinecartContainer is a minecart with a container inventory.
type minecartContainer struct {
	*minecart
}

func (m *minecartContainer) container() *minecartContainerBehaviour {
	switch b := m.Behaviour().(type) {
	case *minecartContainerBehaviour:
		return b
	case *hopperMinecartBehaviour:
		return b.minecartContainerBehaviour
	}
	return nil
}

// Interact opens the container inventory.
func (m *minecartContainer) Interact(tx *world.Tx, user item.User, _ *item.UseContext) bool {
	b := m.container()
	if b == nil {
		return false
	}
	if b.lootTable != "" {
		if mode, ok := user.(interface{ GameMode() world.GameMode }); ok && mode.GameMode() == world.GameModeSpectator {
			return false
		}
		if _, ok := user.(ContainerOpener); !ok {
			return false
		}
		m.generateLoot(tx, user)
	}
	if opener, ok := user.(ContainerOpener); ok {
		opener.OpenEntityContainer(m, b.Inventory(), b.ContainerKind(), tx)
		return true
	}
	return false
}

// Inventory returns the minecart inventory, resolving pending loot on access.
func (m *minecartContainer) Inventory() *inventory.Inventory {
	b := m.container()
	if b == nil {
		return nil
	}
	m.generateLoot(m.Ent.tx, nil)
	return b.inv
}

func (m *minecartContainer) generateLoot(tx *world.Tx, user item.User) {
	b := m.container()
	if b == nil || b.lootTable == "" {
		return
	}
	sequence, err := loot.RandomSequence(b.lootTable)
	if err != nil {
		if tx.World().Log() != nil {
			tx.World().Log().Error("resolve minecart loot sequence", slog.String("table", b.lootTable), slog.Any("error", err))
		}
		b.lootTable, b.lootSeed = "", 0
		delete(m.Ent.data.NativeNBT, "LootTable")
		delete(m.Ent.data.NativeNBT, "LootTableSeed")
		delete(m.Ent.data.NativeNBT, "Items")
		return
	}
	random := tx.LootRandomSequence(sequence, b.lootSeed)
	ctx := loot.Context{Random: random, RandomSequence: tx.LootRandomSequence, Origin: m.Position(), Biome: world.CanonicalBiomeName(tx.Biome(cube.PosFromVec3(m.Position())))}
	if entity, ok := user.(world.Entity); ok {
		ctx.ThisEntity, ctx.Player = entity, entity
		if luck, ok := user.(interface{ Luck() float64 }); ok {
			ctx.Luck = luck.Luck()
		}
	}
	stacks, err := loot.Generate(b.lootTable, b.lootSeed, ctx)
	if err != nil {
		if tx.World().Log() != nil {
			tx.World().Log().Error("generate minecart loot", slog.String("table", b.lootTable), slog.Any("error", err))
		}
		stacks = nil
	}
	fillMinecartInventory(tx.World().Log(), b.inv, stacks, random)
	b.lootTable, b.lootSeed = "", 0
	delete(m.Ent.data.NativeNBT, "LootTable")
	delete(m.Ent.data.NativeNBT, "LootTableSeed")
	delete(m.Ent.data.NativeNBT, "Items")
}

func fillMinecartInventory(log *slog.Logger, inv *inventory.Inventory, stacks []item.Stack, random *vanilla.Random) {
	free := make([]int, 0, inv.Size())
	for slot, stack := range inv.Slots() {
		if stack.Empty() {
			free = append(free, slot)
		}
	}
	shuffleMinecartLoot(free, random)
	var items, split []item.Stack
	for _, stack := range stacks {
		for !stack.Empty() {
			count := min(stack.Count(), stack.MaxCount())
			part := stack.Grow(count - stack.Count())
			stack = stack.Grow(-count)
			if part.Count() > 1 {
				split = append(split, part)
			} else {
				items = append(items, part)
			}
		}
	}
	for len(free)-len(items)-len(split) > 0 && len(split) > 0 {
		i := 0
		if len(split) > 1 {
			i = int(random.NextInt(int32(len(split))))
		}
		stack := split[i]
		split = append(split[:i], split[i+1:]...)
		count := 1
		if half := stack.Count() / 2; half > 1 {
			count += int(random.NextInt(int32(half)))
		}
		part := stack.Grow(-stack.Count() + count)
		stack = stack.Grow(-count)
		if stack.Count() > 1 && random.NextBoolean() {
			split = append(split, stack)
		} else {
			items = append(items, stack)
		}
		if part.Count() > 1 && random.NextBoolean() {
			split = append(split, part)
		} else {
			items = append(items, part)
		}
	}
	items = append(items, split...)
	shuffleMinecartLoot(items, random)
	for i, stack := range items {
		if i >= len(free) {
			log.Warn("loot table tried to over-fill a minecart container")
			return
		}
		_ = inv.SetItem(free[len(free)-i-1], stack)
	}
}

func shuffleMinecartLoot[T any](items []T, random *vanilla.Random) {
	for i := len(items) - 1; i > 0; i-- {
		j := int(random.NextInt(int32(i + 1)))
		items[i], items[j] = items[j], items[i]
	}
}

// Destroy destroys the minecart and drops its contents.
func (m *minecartContainer) Destroy(tx *world.Tx, src world.DamageSource, causer world.Entity) bool {
	b := m.container()
	if b == nil {
		_ = m.CloseIn(tx)
		return true
	}
	if b.destroyed || m.H().Closed() {
		return true
	}
	destroy := b.Hurt(minecartDamageFromSource(src, causer))
	if destroy {
		b.destroyed = true
		m.generateLoot(tx, nil)
		for _, stack := range b.inv.Clear() {
			if stack.Empty() {
				continue
			}
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, stack))
		}
		if canDropMinecart(causer, tx.World()) {
			drop := item.Stack{}
			switch b.ContainerKind() {
			case ContainerMinecartChest:
				drop = item.NewStack(item.MinecartChest{}, 1)
			case ContainerMinecartHopper:
				drop = item.NewStack(item.MinecartHopper{}, 1)
			}
			if !drop.Empty() {
				tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, drop))
			}
		}
		b.DismountAll(m.Ent, tx)
		_ = m.CloseIn(tx)
		return true
	}
	b.broadcastState(m.Ent, tx)
	return true
}

// Links returns the active links for the minecart.
func (m *minecartContainer) Links() []Link {
	return m.minecart.Links()
}

// AddViewer adds a container viewer to the minecart inventory.
func (m *minecartContainer) AddViewer(v block.ContainerViewer) {
	if b := m.container(); b != nil {
		b.AddViewer(v)
	}
}

// RemoveViewer removes a container viewer from the minecart inventory.
func (m *minecartContainer) RemoveViewer(v block.ContainerViewer) {
	if b := m.container(); b != nil {
		b.RemoveViewer(v)
	}
}

// ChestMinecartType is a world.EntityType implementation for chest minecarts.
var entityChestMinecartType chestMinecartType

type chestMinecartType struct{}

func (chestMinecartType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &minecartContainer{minecart: &minecart{Ent: &Ent{tx: tx, handle: handle, data: data}}}
}

func (chestMinecartType) EncodeEntity() string { return "minecraft:chest_minecart" }

func (chestMinecartType) BBox(e world.Entity) cube.BBox { return minecartBBox(e) }
func (chestMinecartType) NetworkOffset() float64        { return minecartNetworkOffset }

func (chestMinecartType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := chestMinecartConf
	beh := conf.New()
	readMinecartDisplayNBT(beh.minecartBehaviour, m)
	beh.lootTable = loot.TableKey(nbtconv.String(m, "LootTable"))
	beh.lootSeed = nbtconv.Int64(m, "LootTableSeed")
	if beh.lootTable == "" {
		nbtconv.InvFromNBT(beh.inv, nbtconv.Slice(m, "Items"), m)
	} else {
		delete(data.NativeNBT, "Items")
	}
	data.Data = beh
}

func (chestMinecartType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*minecartContainerBehaviour)
	m := make(map[string]any)
	if b.lootTable != "" {
		m["LootTable"] = loot.BedrockTablePath(b.lootTable)
		if b.lootSeed != 0 {
			m["LootTableSeed"] = b.lootSeed
		}
	} else if items := nbtconv.InvToNBT(b.inv); items != nil {
		m["Items"] = items
	} else {
		m["Items"] = []map[string]any{}
	}
	writeMinecartDisplayNBT(b.minecartBehaviour, m)
	return m
}

var chestMinecartConf = minecartContainerBehaviourConfig{
	Minecart: minecartBehaviourConfig{
		DisplayBlock:  block.Chest{},
		DisplayOffset: minecartDisplayOffset,
		Rideable:      false,
	},
	Size: 27,
	Kind: ContainerMinecartChest,
}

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
	return m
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
		behaviour := itemEntity.Behaviour().(*ItemBehaviour)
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
