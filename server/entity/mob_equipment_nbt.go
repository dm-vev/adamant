package entity

import (
	"encoding/json"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

// The equipment slots, in the order of Java's EquipmentSlot.VALUES.
const (
	slotMainhand = iota
	slotOffhand
	slotFeet
	slotLegs
	slotChest
	slotHead
	equipmentSlots
)

// defaultDropChance is the chance an item a mob spawned with drops when it
// dies.
const defaultDropChance = .085

// equipmentHolder is implemented by the states of mobs that keep Java's six
// equipment slots and their drop chances.
type equipmentHolder interface {
	// equipment returns the item in a slot.
	equipment(slot int) *item.Stack
	// dropChance returns the chance the item in a slot drops on death,
	// preserved undamaged if above 1.
	dropChance(slot int) float32
	// setDropChance changes the chance the item in a slot drops.
	setDropChance(slot int, chance float32)
}

// mobGear holds Java's six equipment slots of a mob, their drop chances and
// whether the mob may pick up loot, for mobs whose state embeds it.
type mobGear struct {
	items       [equipmentSlots]item.Stack
	dropChances map[int]float32
	pickUpLoot  bool
}

func (g *mobGear) equipment(slot int) *item.Stack { return &g.items[slot] }

func (g *mobGear) dropChance(slot int) float32 {
	if chance, ok := g.dropChances[slot]; ok {
		return chance
	}
	return defaultDropChance
}

func (g *mobGear) setDropChance(slot int, chance float32) {
	if g.dropChances == nil {
		g.dropChances = make(map[int]float32)
	}
	g.dropChances[slot] = chance
}

func (g *mobGear) canPickUpLoot() bool     { return g.pickUpLoot }
func (g *mobGear) setCanPickUpLoot(v bool) { g.pickUpLoot = v }

// heldItems returns what the mob holds in its main and off hand.
func (g *mobGear) heldItems() (item.Stack, item.Stack) {
	return g.items[slotMainhand], g.items[slotOffhand]
}

// armour returns what the mob wears, head first.
func (g *mobGear) armour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return g.items[slotHead], g.items[slotChest], g.items[slotLegs], g.items[slotFeet]
}

// wornArmour returns the armour pieces e wears.
func wornArmour(e world.Entity) []item.Stack {
	switch a := e.(type) {
	case interface{ Armour() *inventory.Armour }:
		return a.Armour().Items()
	case interface {
		EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack)
	}:
		head, chest, legs, feet := a.EquipmentArmour()
		return []item.Stack{head, chest, legs, feet}
	}
	return nil
}

// armourSlot returns the armour slot, head first, a stack is worn in.
func armourSlot(stack item.Stack) (int, bool) {
	switch stack.Item().(type) {
	case item.HelmetType:
		return 0, true
	case item.ChestplateType:
		return 1, true
	case item.LeggingsType:
		return 2, true
	case item.BootsType:
		return 3, true
	}
	return 0, false
}

// equipmentSlotNames are the names Java NBT gives the equipment slots.
var equipmentSlotNames = [equipmentSlots]string{"mainhand", "offhand", "feet", "legs", "chest", "head"}

// readDropChances reads the drop_chances Java saves of the slots whose
// chance is not the default.
func readDropChances(m map[string]any) map[int]float32 {
	raw, ok := m["drop_chances"].(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[int]float32, len(raw))
	for slot, name := range equipmentSlotNames {
		if v, ok := oceanFloat(raw[name]); ok {
			out[slot] = float32(v)
		}
	}
	return out
}

// encodeDropChances writes drop chances as Java's drop_chances.
func encodeDropChances(chances map[int]float32) map[string]any {
	out := make(map[string]any, len(chances))
	for slot, chance := range chances {
		out[equipmentSlotNames[slot]] = chance
	}
	return out
}

// decodeGear reads the equipment of a mob from Java's equipment and
// drop_chances, Bedrock's Mainhand, Offhand and Armor lists and the
// CanPickUpLoot flag.
func decodeGear(n map[string]any) mobGear {
	var g mobGear
	if source, ok := n["equipment"].(map[string]any); ok {
		for slot, name := range equipmentSlotNames {
			if raw, ok := source[name].(map[string]any); ok {
				g.items[slot], _ = item.StackFromStructureNBT(raw)
			}
		}
	}
	equipment := readNativeMobEquipment(n)
	if _, ok := n["Mainhand"]; ok && len(equipment.Mainhand) > 0 {
		g.items[slotMainhand] = hostileStackFromNative(equipment.Mainhand[0])
	}
	if _, ok := n["Offhand"]; ok && len(equipment.Offhand) > 0 {
		g.items[slotOffhand] = hostileStackFromNative(equipment.Offhand[0])
	}
	for i, native := range equipment.Armor {
		if i < 4 {
			g.items[slotHead-i] = hostileStackFromNative(native)
		}
	}
	g.dropChances = readDropChances(n)
	if extra := readNativeMobExtraState(n); extra != nil {
		if g.dropChances == nil {
			g.dropChances = readDropChances(extra)
		}
		g.pickUpLoot = nbtconv.Bool(extra, "CanPickUpLoot")
	}
	g.pickUpLoot = g.pickUpLoot || nbtconv.Bool(n, "CanPickUpLoot")
	return g
}

// encodeGear writes the equipment of a mob into the native NBT out, keeping
// what the previous native NBT knew of its items, and returns the Java state
// to keep with it.
func (g *mobGear) encodeGear(previous, out map[string]any) map[string]any {
	equipment := readNativeMobEquipment(previous)
	native := func(stack item.Stack, prev nativeMobItem) nativeMobItem {
		if stack.Empty() {
			return nativeMobItemFromStack(stack)
		}
		return hostileNativeStack(stack, prev)
	}
	// Write the fixed-size lists directly into out to avoid a temporary
	// equipment compound. Only the optional chest can be absent.
	writeHand := func(key string, stack item.Stack, hand []nativeMobItem) {
		var prev nativeMobItem
		if len(hand) > 0 {
			prev = hand[0]
		}
		out[key] = encodeNativeMobItems([]nativeMobItem{native(stack, prev)}, key)
	}
	writeHand("Mainhand", g.items[slotMainhand], equipment.Mainhand)
	writeHand("Offhand", g.items[slotOffhand], equipment.Offhand)
	var armor [4]nativeMobItem
	copy(armor[:], equipment.Armor)
	for i := range armor {
		armor[i] = native(g.items[slotHead-i], armor[i])
	}
	out["Armor"] = encodeNativeMobItems(armor[:], "Armor")
	if equipment.ChestItems != nil {
		out["ChestItems"] = encodeNativeMobItems(equipment.ChestItems, "ChestItems")
	}
	out["CanPickUpLoot"] = byte(boolByte(g.pickUpLoot))
	extra := map[string]any{}
	if len(g.dropChances) != 0 {
		extra["drop_chances"] = encodeDropChances(g.dropChances)
	}
	return extra
}

func oceanStackEnchantmentLevel(main item.Stack, nativeName, sourceID string) int {
	if main.Empty() {
		return 0
	}
	level := 0
	for _, enchantment := range main.Enchantments() {
		if enchantment.Type().Name() == nativeName && enchantment.Level() > level {
			level = enchantment.Level()
		}
	}
	if raw, ok := main.Value("java_components_json"); ok {
		if encoded, ok := raw.(string); ok {
			var components map[string]any
			if json.Unmarshal([]byte(encoded), &components) == nil {
				if enchantments, ok := components["minecraft:enchantments"].(map[string]any); ok {
					levels, _ := enchantments["levels"].(map[string]any)
					if levels == nil {
						levels = enchantments
					}
					if rawLevel, ok := levels[sourceID]; ok {
						if n, ok := oceanFloat(rawLevel); ok && int(n) > level {
							level = int(n)
						}
					}
				}
			}
		}
	}
	return level
}

func hostileNativeStack(s item.Stack, previous nativeMobItem) nativeMobItem {
	entry := mountNativeStack(s, previous)
	if banner, ok := s.Item().(block.Banner); ok {
		if entry.Raw == nil {
			entry.Raw = make(map[string]any)
		}
		for key, value := range banner.EncodeNBT() {
			if key != "id" {
				entry.Raw[key] = value
			}
		}
	}
	return entry
}

func hostileStackFromNative(native nativeMobItem) item.Stack {
	if native.Name == "" || native.Count == 0 {
		return item.Stack{}
	}
	it, ok := world.ItemByName(native.Name, int16(native.Damage))
	if !ok {
		return item.Stack{}
	}
	if banner, ok := it.(block.Banner); ok {
		raw := native.Raw
		if tag, ok := native.Raw["tag"].(map[string]any); ok {
			raw = tag
		}
		if _, patterns := raw["Patterns"]; patterns {
			if decoded, ok := banner.DecodeNBT(raw).(block.Banner); ok {
				banner = decoded
			}
		}
		it = banner
	}
	return item.NewStack(it, int(native.Count))
}

func mountNativeStack(s item.Stack, previous nativeMobItem) nativeMobItem {
	out := nativeMobItem{Raw: previous.Raw, Slot: previous.Slot}
	if s.Empty() {
		return out
	}
	name, damage := s.Item().EncodeItem()
	out.Name = name
	out.Count = byte(s.Count())
	out.Damage = int32(damage)
	if s.MaxDurability() > 0 {
		out.Damage = int32(s.MaxDurability() - s.Durability())
	}
	return out
}
