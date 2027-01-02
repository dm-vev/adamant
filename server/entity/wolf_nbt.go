package entity

import (
	"encoding/binary"
	"encoding/hex"
	"strings"

	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func (wolfType) DecodeNBT(m map[string]any, data *world.EntityData) {
	c := WolfBehaviourConfig{}
	extraState := readNativeMobExtraState(m)
	source := m
	if extraState != nil {
		source = extraState
	}
	if _, ok := source["Health"]; ok {
		c.Health, c.healthSet = float64(nbtconv.Float32(source, "Health")), true
	} else if health, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		c.Health, c.healthSet = health.Current, true
	}
	if _, ok := source["MaxHealth"]; ok {
		c.MaxHealth = float64(nbtconv.Float32(source, "MaxHealth"))
	} else if health, ok := nativeMobAttribute(m, "minecraft:health"); ok {
		c.MaxHealth = health.Base
	}
	c.Tamed = nbtconv.Bool(source, "Tame")
	if !c.Tamed {
		c.Tamed = nbtconv.Bool(m, "IsTamed")
	}
	c.Sitting = nbtconv.Bool(source, "Sitting") || nbtconv.Bool(m, "Sitting")
	c.Angry = nbtconv.Bool(source, "Angry") || nativeMobAngry(m)
	c.AgeTicks = int(nbtconv.Int32(source, "Age"))
	if owner := uuidString(source["Owner"]); owner != "" {
		c.OwnerUUID, c.Tamed = owner, true
	} else if most, ok := source["OwnerMost"].(int64); ok {
		if least, ok := source["OwnerLeast"].(int64); ok {
			c.OwnerUUID, c.Tamed = uuidFromHalves(most, least), true
		}
	}
	// Java saves a byte; earlier Adamant versions an int.
	if collar, ok := nbtconv.Integer(source, "CollarColor"); ok {
		c.CollarColor = uint8(collar)
		c.collarSet = true
	}
	if variant, ok := source["variant"].(string); ok {
		c.Variant = wolfVariant(variant)
	} else if variant, ok := nativeMobVariant(m); ok {
		c.Variant, _ = wolfVariantFromBedrock(variant)
	}
	if variant, ok := source["sound_variant"].(string); ok {
		c.SoundVariant = strings.TrimPrefix(variant, "minecraft:")
	}
	if armor, ok := source["Armor"].(map[string]any); ok && armor["id"] == "minecraft:wolf_armor" {
		if tag, ok := armor["tag"].(map[string]any); ok {
			c.BodyArmor = item.WolfArmor{}.DecodeNBT(tag).(item.WolfArmor)
		} else {
			c.BodyArmor = item.WolfArmor{}
		}
		if _, ok := armor["Damage"]; ok {
			c.ArmorDamage = int(nbtconv.Int32(armor, "Damage"))
		}
	}
	if equipment, ok := source["equipment"].(map[string]any); ok {
		body, ok := equipment["body"].(map[string]any)
		if !ok {
			body, ok = equipment["minecraft:body"].(map[string]any)
		}
		if ok {
			stack, err := item.StackFromStructureNBT(body)
			if err == nil {
				if armor, ok := stack.Item().(item.WolfArmor); ok {
					c.BodyArmor, c.bodyArmorStack = armor, stack
					c.ArmorDamage = max(0, stack.MaxDurability()-stack.Durability())
				}
			}
		}
	} else if equipment := readNativeMobEquipment(m); len(equipment.Armor) > 4 && equipment.Armor[4].Name != "" {
		armor := equipment.Armor[4]
		if stack, ok := nativeWolfArmorStack(armor); ok {
			if value, ok := stack.Item().(item.WolfArmor); ok {
				c.BodyArmor, c.bodyArmorStack = value, stack
				c.ArmorDamage = int(armor.Damage)
			}
		}
	}
	data.Data = c.newBehaviour()
	data.Data.(*wolfBehaviour).breeding.decodeNBT(source)
}
func (wolfType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*wolfBehaviour)
	maxHealth := b.health.MaxHealth()
	attributes := encodeNativeMobAttributes(readNativeMobAttributes(data.NativeNBT), []nativeMobAttr{{
		Name: "minecraft:health", Base: maxHealth, Current: b.health.Health(),
		DefaultMin: 0, DefaultMax: maxHealth, Min: 0, Max: maxHealth,
	}})
	native := map[string]any{
		"Attributes": attributes,
		"IsTamed":    boolByte(b.tamed),
		"Sitting":    boolByte(b.orderedToSit),
	}
	native = setNativeMobVariant(native, bedrockWolfVariants[b.variant])
	native = setNativeMobAngry(native, b.angry())
	ownerID, ok := nativeMobOwnerID(data.NativeNBT)
	if !ok {
		ownerID = -1
	}
	native = setNativeMobOwnerID(native, ownerID)

	equipment := readNativeMobEquipment(data.NativeNBT)
	if equipment.Armor == nil {
		equipment.Armor = make([]nativeMobItem, 5)
	}
	for len(equipment.Armor) < 5 {
		equipment.Armor = append(equipment.Armor, nativeMobItem{})
	}
	equipment.Armor[4] = nativeMobItem{Raw: equipment.Armor[4].Raw}
	if !b.bodyArmor.Empty() {
		raw := item.WriteNBT(b.bodyArmor)
		name, _ := raw["Name"].(string)
		count, _ := raw["Count"].(byte)
		damage, _ := nativeNBTInt(raw["Damage"])
		equipment.Armor[4] = nativeMobItem{
			Name: name, Count: count, Damage: int32(damage), Raw: raw,
		}
	}
	if equipment.Mainhand == nil {
		equipment.Mainhand = []nativeMobItem{{}}
	}
	if equipment.Offhand == nil {
		equipment.Offhand = []nativeMobItem{{}}
	}
	native = mergeNativeMobNBT(native, encodeNativeMobEquipment(equipment))

	extraState := mergeNativeMobNBT(readNativeMobExtraState(data.NativeNBT), b.breeding.encodeNBT(map[string]any{
		"Tame": boolByte(b.tamed), "Sitting": boolByte(b.orderedToSit), "Age": int32(b.ageTicks),
		"CollarColor": b.collarColor, "Angry": boolByte(b.angry()),
		"variant":       "minecraft:" + wolfVariantNames[b.variant],
		"sound_variant": "minecraft:" + b.soundVariant,
	}))
	if b.ownerUUID != "" {
		if owner := uuidIntArray(b.ownerUUID); owner != nil {
			extraState["Owner"] = owner
		}
	} else {
		delete(extraState, "Owner")
	}
	if !b.bodyArmor.Empty() {
		if armor, err := item.StackToStructureNBT(b.bodyArmor); err == nil {
			extraState["equipment"] = map[string]any{"body": armor}
		}
	} else {
		delete(extraState, "equipment")
	}
	return mergeNativeMobExtraState(native, extraState)
}

func nativeWolfArmorStack(armor nativeMobItem) (item.Stack, bool) {
	if armor.Name != "minecraft:wolf_armor" || armor.Count == 0 {
		return item.Stack{}, false
	}
	if armor.Raw != nil {
		stack := item.ReadNBT(armor.Raw)
		if !stack.Empty() {
			return stack, true
		}
	}
	itemType, ok := world.ItemByName(armor.Name, 0)
	if !ok {
		return item.Stack{}, false
	}
	stack := item.NewStack(itemType, int(armor.Count))
	if maximum := stack.MaxDurability(); maximum > 0 {
		stack = stack.WithDurability(maximum - int(armor.Damage))
	}
	return stack, true
}

// wolfVariantNames lists the Java wolf variants by the index Adamant keeps;
// bedrockWolfVariants holds the Bedrock variant of each.
var (
	wolfVariantNames    = [...]string{"pale", "spotted", "snowy", "black", "ashen", "rusty", "woods", "chestnut", "striped"}
	bedrockWolfVariants = [...]int32{0, 6, 5, 2, 1, 4, 8, 3, 7}
)

func wolfVariant(s string) int {
	name := strings.TrimPrefix(s, "minecraft:")
	if name == "ash" {
		// Earlier Adamant versions saved ashen wolves as ash.
		name = "ashen"
	}
	for i, n := range wolfVariantNames {
		if n == name {
			return i
		}
	}
	return 0
}

// wolfVariantFromBedrock returns the variant index of a Bedrock wolf variant.
func wolfVariantFromBedrock(v int32) (int, bool) {
	for i, bedrock := range bedrockWolfVariants {
		if bedrock == v {
			return i, true
		}
	}
	return 0, false
}
func uuidString(value any) string {
	var parts []int32
	switch uuid := value.(type) {
	case []int32:
		parts = uuid
	case [4]int32:
		parts = uuid[:]
	case []any:
		if len(uuid) != 4 {
			return ""
		}
		parts = make([]int32, 4)
		for i, part := range uuid {
			switch n := part.(type) {
			case int32:
				parts[i] = n
			case int:
				parts[i] = int32(n)
			case int64:
				parts[i] = int32(n)
			default:
				return ""
			}
		}
	default:
		return ""
	}
	if len(parts) != 4 {
		return ""
	}
	raw := make([]byte, 16)
	for i, part := range parts {
		binary.BigEndian.PutUint32(raw[i*4:], uint32(part))
	}
	encoded := hex.EncodeToString(raw)
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:]
}

func uuidFromHalves(most, least int64) string {
	return uuidString([]int32{int32(uint64(most) >> 32), int32(most), int32(uint64(least) >> 32), int32(least)})
}

func uuidIntArray(uuid string) []int32 {
	raw, err := hex.DecodeString(strings.ReplaceAll(uuid, "-", ""))
	if err != nil || len(raw) != 16 {
		return nil
	}
	parts := make([]int32, 4)
	for i := range parts {
		parts[i] = int32(binary.BigEndian.Uint32(raw[i*4:]))
	}
	return parts
}
