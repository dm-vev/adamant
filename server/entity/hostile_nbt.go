package entity

import (
	"maps"
	"slices"

	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func (t hostileType) DecodeNBT(n map[string]any, d *world.EntityData) {
	behaviour := t.newBehaviour()
	b := behaviour.base()
	b.kind, b.attack, b.speed = t.id, t.attack, t.speed
	b.effects = NewEffectManager()
	d.Data = behaviour
	if n == nil {
		b.health = NewHealthManager(t.health, t.health)
		return
	}
	extra := readNativeMobExtraState(n)
	b.decodeEquipment(n, extra)
	b.attrs = decodeMobAttributes(n["attributes"])
	if b.attrs == nil {
		b.attrs = decodeMobAttributes(extra["attributes"])
	}
	if data, ok := extra["SpawnData"].(map[string]any); ok {
		b.spawnData = data
	}
	var health float64
	var healthSet, speedSet bool
	for _, attribute := range readNativeMobAttributes(n) {
		switch attribute.Name {
		case "minecraft:health":
			health = attribute.Current
			_, healthSet = attribute.Raw["Current"]
		case "minecraft:movement":
			if attribute.Current > 0 {
				b.speed, speedSet = attribute.Current, true
			}
		}
	}
	if !healthSet {
		if _, ok := n["Health"]; ok {
			health, healthSet = float64(nbtconv.Float32(n, "Health")), true
		}
	}

	maxHealth := t.health
	if a, ok := b.attrs["minecraft:max_health"]; ok {
		// A leader zombie keeps the health bonus it spawned with.
		maxHealth = a.value(1, 1024)
	}
	if !healthSet {
		health = maxHealth
	}
	b.health = NewHealthManager(health, maxHealth)
	// Skeletons and illagers resolve their own family state. Zombies
	// read drowning timers directly from the extension, even on Java saves.
	if _, zombie := behaviour.(*zombieState); zombie {
		extra = b.familyState(n, extra)
	}
	behaviour.decodeFamily(n, extra)
	if baby, ok := behaviour.(interface{ Baby() bool }); ok && baby.Baby() && !speedSet {
		b.speed *= 1.5
	}
}

func (b *hostileBase) decodeEquipment(n, extra map[string]any) {
	b.canPickupLoot = nbtBool(n, "CanPickUpLoot")
	if source, ok := n["equipment"].(map[string]any); ok {
		for slot, name := range equipmentSlotNames {
			if raw, ok := source[name].(map[string]any); ok {
				*b.equipment(slot), _ = item.StackFromStructureNBT(raw)
			}
		}
	}
	equipment := readNativeMobEquipment(n)
	if _, native := n["Mainhand"]; native {
		b.main = item.Stack{}
		if len(equipment.Mainhand) > 0 {
			b.main = item.ReadNBT(equipment.Mainhand[0].Raw)
		}
	}
	if _, native := n["Offhand"]; native {
		b.off = item.Stack{}
		if len(equipment.Offhand) > 0 {
			b.off = item.ReadNBT(equipment.Offhand[0].Raw)
		}
	}
	for i, native := range equipment.Armor {
		if i < 4 {
			*b.equipment(slotHead - i) = hostileStackFromNative(native)
		}
	}
	// Pre-1.21.5 Java lists ArmorItems from the feet up and HandItems from
	// the main hand.
	for list, slots := range map[string][]int{"ArmorItems": {slotFeet, slotLegs, slotChest, slotHead}, "HandItems": {slotMainhand, slotOffhand}} {
		if raw, ok := n[list].([]any); ok && len(raw) == len(slots) {
			for i, slot := range slots {
				if m, ok := raw[i].(map[string]any); ok && b.equipment(slot).Empty() {
					if stack, err := item.StackFromStructureNBT(m); err == nil {
						*b.equipment(slot) = stack
					}
				}
			}
		}
	}
	b.dropChances = readDropChances(n)
	if b.dropChances == nil {
		b.dropChances = readDropChances(extra)
	}
}

func (t hostileType) EncodeNBT(d *world.EntityData) map[string]any {
	behaviour := d.Data.(hostileBehaviour)
	b := behaviour.base()
	attrs := []nativeMobAttr{
		{Name: "minecraft:health", Base: t.health, Current: b.health.Health(), DefaultMin: 0, DefaultMax: t.health, Min: 0, Max: t.health},
		{Name: "minecraft:movement", Base: t.speed, Current: b.speed, DefaultMin: 0, DefaultMax: t.speed, Min: 0, Max: t.speed},
		{Name: "minecraft:attack_damage", Base: t.attack, Current: t.attack, DefaultMin: 0, DefaultMax: t.attack, Min: 0, Max: t.attack},
	}
	equipment := readNativeMobEquipment(d.NativeNBT)
	equipment.Mainhand = []nativeMobItem{nativeMobItemFromStack(b.main)}
	equipment.Offhand = []nativeMobItem{nativeMobItemFromStack(b.off)}
	armor := make([]nativeMobItem, 4)
	copy(armor, equipment.Armor)
	for i := range armor {
		if stack := *b.equipment(slotHead - i); stack.Empty() {
			armor[i] = nativeMobItemFromStack(stack)
		} else {
			armor[i] = hostileNativeStack(stack, armor[i])
		}
	}
	equipment.Armor = armor
	native := cloneNativeMobNBT(d.NativeNBT)
	if native == nil {
		native = make(map[string]any)
	}
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), attrs)

	if _, ok := native["IsBaby"]; !ok {
		native["IsBaby"] = byte(0)
	}
	if _, ok := native["CanBreakDoors"]; !ok {
		native["CanBreakDoors"] = byte(0)
	}
	native["CanPickUpLoot"] = byte(boolByte(b.canPickupLoot))
	for key, value := range encodeNativeMobEquipment(equipment) {
		native[key] = value
	}

	// Older saves include all of these keys for every species. Keep their
	// types and inactive sentinels without allocating unrelated timers.
	extra := map[string]any{
		"InWaterTime": int32(0), "DrownedConversionTime": int32(-1),
		"FreezingTime": int32(0), "StrayConversionTime": int32(-1),
		"RaidID": int64(0), "RaidWave": int32(0), "RaidLeader": false,
		"RaidBannerDrop": false, "PatrolLeader": false, "Patrolling": false,
	}
	// Keep extensions that this species does not own. Its encoder replaces
	// active fields, including completed or cancelled conversion timers.
	maps.Copy(extra, readNativeMobExtraState(d.NativeNBT))
	if len(b.dropChances) != 0 {
		extra["drop_chances"] = encodeDropChances(b.dropChances)
	} else {
		delete(extra, "drop_chances")
	}
	if len(b.attrs) != 0 {
		extra["attributes"] = b.attrs.encode()
		b.syncRetainedMaxHealth(native)
	} else {
		delete(extra, "attributes")
	}
	if b.spawnData != nil {
		extra["SpawnData"] = cloneNativeMobNBT(b.spawnData)
	}

	if _, zombie := behaviour.(*zombieState); zombie {
		b.encodeFamilyHealth(native, extra)
	}
	behaviour.encodeFamily(native, extra)
	return mergeNativeMobExtraState(native, extra)
}

// A retained Java list takes precedence over the extension on load. Detach
// the list once and only copy entries whose plain base changed with SetMaxHealth.
func (b *hostileBase) syncRetainedMaxHealth(native map[string]any) {
	a := b.attrs["minecraft:max_health"]
	if a == nil || len(a.Modifiers) != 0 {
		return
	}
	list := nbtconv.Slice(native, "attributes")
	var updated []any
	for i, raw := range list {
		entry, _ := raw.(map[string]any)
		if entry["id"] != a.ID || nativeNBTNumber(entry["base"]) == a.Base {
			continue
		}
		if updated == nil {
			updated = slices.Clone(list)
			native["attributes"] = updated
		}
		entry = maps.Clone(entry)
		entry["base"] = a.Base
		updated[i] = entry
	}
}

// A conversion with zero ticks left completes on the next tick. Only a
// missing key or -1 means the conversion has not started.
func readConversionTime(extra map[string]any, key string) (int, bool) {
	if _, ok := extra[key]; ok {
		if n := nbtconv.Int32(extra, key); n != -1 {
			return int(n), true
		}
	}
	return 0, false
}

type hostileNBTConfig struct {
	id   string
	data map[string]any
}

func (c hostileNBTConfig) Apply(data *world.EntityData) {
	hostileTypeFor(c.id).DecodeNBT(c.data, data)
	data.Data.(hostileBehaviour).base().spawnData = cloneNativeMobNBT(c.data)
}

func hostileConfigFromNBT(id string, spawnData map[string]any) world.EntityConfig {
	if id == "" || hostileTypeFor(id).id != id {
		return nil
	}
	return hostileNBTConfig{id: id, data: cloneNativeMobNBT(spawnData)}
}

// newHostileWithNBT creates a hostile mob with the selected Java entity spawn-data compound.
func newHostileWithNBT(opts world.EntitySpawnOpts, id string, spawnData map[string]any) *world.EntityHandle {
	conf := hostileConfigFromNBT(id, spawnData)
	if conf == nil {
		return nil
	}
	return opts.New(hostileTypeFor(id), conf)
}
