package entity

import (
	"encoding/binary"
	"maps"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// merchantState returns an owned snapshot. Older saves may split fields
// between the root and an extended compound, including within VillagerData.
func merchantState(nbt map[string]any) map[string]any {
	root := maps.Clone(nbt)
	delete(root, "adamant:state")
	delete(root, "adamant:java")
	return mergeNativeMobNBT(root, readNativeMobExtraState(nbt))
}

// readMerchantHealth prefers native Current and Base independently. A
// missing or corrupt field falls back to the extended scalar, then the root.
func readMerchantHealth(native, state map[string]any) (health, maxHealth float64, healthSet bool) {
	attr, _ := nativeMobAttribute(native, "minecraft:health")
	// Check the raw field so a missing Current is distinguishable from zero.
	for _, value := range [...]any{attr.Raw["Current"], state["Health"], native["Health"]} {
		if h, ok := merchantHealthNumber(value); ok {
			health, healthSet = h, true
			break
		}
	}
	for _, value := range [...]any{attr.Base, state["MaxHealth"], native["MaxHealth"]} {
		if h, ok := merchantHealthNumber(value); ok && h > 0 {
			maxHealth = h
			break
		}
	}
	return
}

func merchantHealthNumber(value any) (float64, bool) {
	switch value.(type) {
	case float32, float64:
		h := nativeNBTNumber(value)
		return h, isFiniteFloat(h)
	default:
		n, ok := nativeNBTInt(value)
		return float64(n), ok
	}
}

func (villagerType) DecodeNBT(nbt map[string]any, data *world.EntityData) {
	source := merchantState(nbt)
	c := villagerBehaviourConfig{}
	c.Health, c.MaxHealth, c.healthSet = readMerchantHealth(nbt, source)
	if _, ok := source["Xp"]; ok {
		c.XP = max(0, int(nbtconv.Int32(source, "Xp")))
	}
	if _, ok := source["Age"]; ok {
		c.Age = int(nbtconv.Int32(source, "Age"))
	}
	c.Finalized = nbtconv.Bool(source, "VillagerDataFinalized")
	c.FoodLevel = int(nbtconv.Uint8(source, "FoodLevel"))
	c.LastGossip = nbtconv.Int64(source, "LastGossip")
	c.LastGossipDecay = nbtconv.Int64(source, "LastGossipDecay")
	c.LastRestock = nbtconv.Int64(source, "LastRestock")
	c.RestockCheckDay = nbtconv.Int64(source, "RestockCheckDay")
	c.RestocksToday = int(nbtconv.Int32(source, "RestocksToday"))
	c.LastSlept = nbtconv.Int64(source, "VillagerLastSlept")
	c.HasSlept = nbtconv.Bool(source, "VillagerHasSlept")
	c.GolemDetectedUntil = nbtconv.Int64(source, "VillagerGolemDetectedUntil")
	c.JobSite, c.HasJobSite = readMobPosNBT(source["VillagerJobSite"])
	c.Home, c.HasHome = readMobPosNBT(source["VillagerHome"])
	c.PotentialJobSite, c.HasPotentialJobSite = readMobPosNBT(source["VillagerPotentialJobSite"])
	c.MeetingPoint, c.HasMeetingPoint = readMobPosNBT(source["VillagerMeetingPoint"])
	for _, raw := range nbtconv.Slice(source, "Inventory") {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		stack := item.ReadNBT(row)
		slot := int(nbtconv.Uint8(row, "Slot"))
		if slot >= 0 && slot < 8 && !stack.Empty() {
			c.Inventory = append(c.Inventory, villagerInventorySlot{Slot: slot, Stack: stack})
		}
	}
	if d, ok := source["VillagerData"].(map[string]any); ok {
		c.Type = villagerString(d, "type", "minecraft:plains")
		c.Profession = villagerString(d, "profession", "minecraft:none")
		c.Level = max(1, min(5, int(nbtconv.Int32(d, "level"))))
		if _, explicit := source["VillagerDataFinalized"]; !explicit {
			_, hasType := d["type"]
			_, hasProfession := d["profession"]
			_, hasLevel := d["level"]
			c.Finalized = hasType && hasProfession && hasLevel
		}
	}
	if raw, ok := source["Gossips"]; ok {
		const maxGossips = 128
		for _, row := range nbtconv.Slice(map[string]any{"Gossips": raw}, "Gossips") {
			if len(c.Gossips) >= maxGossips {
				break
			}
			g, ok := row.(map[string]any)
			if !ok {
				continue
			}
			target := villagerUUIDString(g["Target"])
			kind := villagerString(g, "Type", "")
			value := int(nbtconv.Int32(g, "Value"))
			if _, known := villagerGossipTypes[kind]; target != "" && value >= 2 && known {
				c.Gossips = append(c.Gossips, villagerGossip{target, kind, min(value, 200)})
			}
		}
	}
	c.Offers = readMerchantOffers(source)
	if _, exists := source["OffersGenerated"]; exists {
		c.OffersGenerated = nbtconv.Bool(source, "OffersGenerated")
	} else {
		c.OffersGenerated = len(c.Offers) > 0
	}
	data.Data = c.New()
}
func (villagerType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*villagerBehaviour)
	rows := writeMerchantOffers(b.offers)
	gossips := make([]any, 0)
	inventoryRows := make([]any, 0)
	for slot, stack := range b.inventory.Slots() {
		if stack.Empty() {
			continue
		}
		row := item.WriteNBT(stack)
		row["Slot"] = uint8(slot)
		inventoryRows = append(inventoryRows, row)
	}
	for target, entries := range b.gossips {
		for kind, value := range entries {
			gossips = append(gossips, map[string]any{"Target": villagerUUIDNBT(target), "Type": kind, "Value": int32(value)})
		}
	}
	result := map[string]any{"Health": float32(b.health.Health()), "Xp": int32(b.xp), "FoodLevel": uint8(b.foodLevel),
		"Age": int32(b.age), "VillagerDataFinalized": boolByte(b.finalized), "OffersGenerated": boolByte(b.offersGenerated),
		"VillagerData": map[string]any{"type": b.villagerType, "profession": b.profession, "level": int32(b.level)},
		"Inventory":    inventoryRows, "Offers": rows, "Gossips": gossips, "LastGossip": b.lastGossip, "LastGossipDecay": b.lastGossipDecay,
		"LastRestock": b.lastRestock, "RestockCheckDay": b.restockCheckDay, "RestocksToday": int32(b.restocksToday)}
	mem := b.savedMemories()
	result["VillagerLastSlept"], result["VillagerHasSlept"], result["VillagerGolemDetectedUntil"] = mem.lastSlept, boolByte(mem.hasSlept), mem.golemDetectedUntil
	if mem.hasJobSite {
		result["VillagerJobSite"] = nbtconv.PosToInt32Slice(mem.jobSite)
	}
	if mem.hasHome {
		result["VillagerHome"] = nbtconv.PosToInt32Slice(mem.home)
	}
	if mem.hasPotentialJobSite {
		result["VillagerPotentialJobSite"] = nbtconv.PosToInt32Slice(mem.potentialJobSite)
	}
	if mem.hasMeetingPoint {
		result["VillagerMeetingPoint"] = nbtconv.PosToInt32Slice(mem.meetingPoint)
	}
	health := b.health
	maxHealth := health.MaxHealth()
	attributes := encodeNativeMobAttributes(readNativeMobAttributes(data.NativeNBT), []nativeMobAttr{
		{Name: "minecraft:health", Base: maxHealth, Current: health.Health(), DefaultMin: 0, DefaultMax: maxHealth, Min: 0, Max: maxHealth},
	})
	native := mergeNativeMobNBT(data.NativeNBT, map[string]any{"Health": float32(health.Health()), "Attributes": attributes})
	extraState := mergeNativeMobNBT(readNativeMobExtraState(data.NativeNBT), result)
	for key, has := range map[string]bool{"VillagerJobSite": mem.hasJobSite, "VillagerHome": mem.hasHome,
		"VillagerPotentialJobSite": mem.hasPotentialJobSite, "VillagerMeetingPoint": mem.hasMeetingPoint} {
		if !has {
			delete(native, key)
			delete(extraState, key)
		}
	}
	return mergeNativeMobExtraState(native, extraState)
}

// villagerPendingMemories are the memories of a villager read from NBT until
// its brain starts in a world.
type villagerPendingMemories struct {
	jobSite, home, meetingPoint, potentialJobSite             cube.Pos
	hasJobSite, hasHome, hasMeetingPoint, hasPotentialJobSite bool
	lastSlept, golemDetectedUntil                             int64
	hasSlept                                                  bool
}

// savedMemories returns the memories of the villager to save: those of its
// brain once it started, or those read from NBT.
func (b *villagerBehaviour) savedMemories() villagerPendingMemories {
	if !b.ai.started {
		return b.pending
	}
	var p villagerPendingMemories
	get := func(mem memoryType) (cube.Pos, bool) {
		v, ok := b.br.get(mem)
		if !ok {
			return cube.Pos{}, false
		}
		return v.(globalPos).pos, true
	}
	p.jobSite, p.hasJobSite = get(memJobSite)
	p.home, p.hasHome = get(memHome)
	p.meetingPoint, p.hasMeetingPoint = get(memMeetingPoint)
	p.potentialJobSite, p.hasPotentialJobSite = get(memPotentialJobSite)
	if v, ok := b.br.get(memLastSlept); ok {
		p.lastSlept, p.hasSlept = v.(int64), true
	}
	if b.br.has(memGolemDetectedRecently) {
		p.golemDetectedUntil = b.lastTick + b.br.timeUntilExpiry(memGolemDetectedRecently)
	}
	return p
}

// applyPendingMemories puts the memories read from NBT into the brain.
func (b *villagerBehaviour) applyPendingMemories(m *Mob) {
	p, dim := b.pending, m.tx.World().Dimension()
	set := func(has bool, mem memoryType, pos cube.Pos) {
		if has {
			b.br.set(mem, globalPos{dim: dim, pos: pos})
		}
	}
	set(p.hasJobSite, memJobSite, p.jobSite)
	set(p.hasHome, memHome, p.home)
	set(p.hasMeetingPoint, memMeetingPoint, p.meetingPoint)
	set(p.hasPotentialJobSite, memPotentialJobSite, p.potentialJobSite)
	if p.hasSlept {
		b.br.set(memLastSlept, p.lastSlept)
	}
	if ttl := p.golemDetectedUntil - m.tx.CurrentTick(); ttl > 0 {
		b.br.setWithExpiry(memGolemDetectedRecently, true, ttl)
	}
}

// readMerchantOffers decodes AbstractVillager's Offers compound. The tier is
// Bedrock's zero-based trade UI tier, which Java does not store.
func readMerchantOffers(source map[string]any) []MerchantOffer {
	o, ok := source["Offers"].(map[string]any)
	if !ok {
		return nil
	}
	const maxMerchantOffers = 64
	var offers []MerchantOffer
	for _, raw := range nbtconv.Slice(o, "Recipes") {
		if len(offers) >= maxMerchantOffers {
			break
		}
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		a, err := villagerStack(m["buy"])
		if err != nil || a.Empty() {
			continue
		}
		b, err := villagerStack(m["sell"])
		if err != nil || b.Empty() {
			continue
		}
		var second item.Stack
		if rawSecond, exists := m["buyB"]; exists {
			second, _ = villagerStack(rawSecond)
		}
		pm := nbtconv.Float32(m, "priceMultiplier")
		if !isFiniteFloat(float64(pm)) {
			pm = 0
		}
		offers = append(offers, MerchantOffer{Input: a, SecondaryInput: second, Output: b,
			Uses: int(nbtconv.Int32(m, "uses")), MaxUses: int(nbtconv.Int32(m, "maxUses")),
			XP: int(nbtconv.Int32(m, "xp")), RewardXP: nbtconv.Bool(m, "rewardExp"),
			Demand: int(nbtconv.Int32(m, "demand")), SpecialPrice: int(nbtconv.Int32(m, "specialPrice")),
			PriceMultiplier: pm, Tier: int(nbtconv.Int32(m, "tier"))})
	}
	return offers
}

// writeMerchantOffers encodes offers as AbstractVillager's Offers compound.
func writeMerchantOffers(offers []MerchantOffer) map[string]any {
	rows := make([]any, 0, len(offers))
	for _, offer := range offers {
		row := map[string]any{"buy": villagerWriteStack(offer.Input), "sell": villagerWriteStack(offer.Output),
			"uses": int32(offer.Uses), "maxUses": int32(offer.MaxUses), "xp": int32(offer.XP),
			"rewardExp": boolByte(offer.RewardXP), "demand": int32(offer.Demand), "specialPrice": int32(offer.SpecialPrice),
			"priceMultiplier": offer.PriceMultiplier, "tier": int32(offer.Tier)}
		if !offer.SecondaryInput.Empty() {
			row["buyB"] = villagerWriteStack(offer.SecondaryInput)
		}
		rows = append(rows, row)
	}
	return map[string]any{"Recipes": rows}
}
func villagerUUIDNBT(target string) []int32 {
	id, err := uuid.Parse(target)
	if err != nil {
		return nil
	}
	bytes := id[:]
	return []int32{int32(binary.BigEndian.Uint32(bytes[0:4])), int32(binary.BigEndian.Uint32(bytes[4:8])), int32(binary.BigEndian.Uint32(bytes[8:12])), int32(binary.BigEndian.Uint32(bytes[12:16]))}
}

func villagerString(data map[string]any, key, fallback string) string {
	if s, ok := data[key].(string); ok && s != "" {
		return s
	}
	return fallback
}
func villagerStack(raw any) (item.Stack, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return item.Stack{}, nil
	}
	stack := item.ReadNBT(m)
	if mapItem, ok := stack.Item().(item.FilledMap); ok {
		raw, exists := stack.Value("adamant:map_variant")
		if !exists {
			raw, exists = stack.Value("adamant:java_map_variant")
		}
		if exists {
			switch variant := raw.(type) {
			case int32:
				mapItem.Variant = item.FilledMapVariant(variant)
			case int:
				mapItem.Variant = item.FilledMapVariant(variant)
			}
			if mapItem.Variant.Valid() {
				stack = stack.WithItem(mapItem)
			}
		}
	}
	return stack, nil
}
func villagerWriteStack(s item.Stack) map[string]any {
	if mapItem, ok := s.Item().(item.FilledMap); ok {
		s = s.WithValue("adamant:map_variant", int32(mapItem.Variant))
	}
	return item.WriteNBT(s)
}
func villagerUUIDString(raw any) string {
	if id, ok := raw.(string); ok {
		parsed, err := uuid.Parse(id)
		if err == nil {
			return parsed.String()
		}
		return ""
	}
	parts, ok := raw.([]int32)
	if !ok || len(parts) != 4 {
		return ""
	}
	var bytes [16]byte
	for i, part := range parts {
		binary.BigEndian.PutUint32(bytes[i*4:], uint32(part))
	}
	id, err := uuid.FromBytes(bytes[:])
	if err != nil {
		return ""
	}
	return id.String()
}

type villagerInventorySlot struct {
	Slot  int
	Stack item.Stack
}

// readVillagerMemory decodes the same fields and defaults as a live villager.
func (t villagerType) readVillagerMemory(n, extra map[string]any, b *villagerMemory) {
	// Java templates may keep the villager fields at the root even
	// when the conversion player is stored in the native extension.
	source := make(map[string]any)
	for _, key := range []string{"VillagerData", "Xp", "Age", "Offers", "OffersGenerated", "Gossips", "LastGossipDecay"} {
		if value, ok := extra[key]; ok {
			source[key] = value
		} else if value, ok := n[key]; ok {
			source[key] = value
		}
	}
	var data world.EntityData
	t.DecodeNBT(source, &data)
	data.Data.(*villagerBehaviour).rememberVillager(b)
}

// memorySource only accepts a native villager, even if another entity
// advertises the same identifier or embeds the villager's methods.
func (villagerType) memorySource(e world.Entity) villagerMemorySource {
	v, ok := e.(*Villager)
	if !ok {
		return nil
	}
	return v.behaviour()
}

func (v *villagerBehaviour) rememberVillager(b *villagerMemory) {
	b.profession, b.villagerType = v.profession, v.villagerType
	b.villagerLevel, b.villagerXP, b.villagerAge = v.level, v.xp, v.age
	b.offers = append([]MerchantOffer(nil), v.offers...)
	b.offersGenerated, b.lastGossipDecay = v.offersGenerated, v.lastGossipDecay
	for target, entries := range v.gossips {
		for kind, value := range entries {
			b.gossips = append(b.gossips, villagerGossip{target, kind, value})
		}
	}
}

func (villagerType) writeVillagerMemory(extra map[string]any, b *villagerMemory) {
	extra["VillagerData"] = map[string]any{"type": b.villagerType, "profession": b.profession, "level": int32(b.villagerLevel)}
	extra["Xp"], extra["Age"] = int32(b.villagerXP), int32(b.villagerAge)
	extra["Offers"], extra["OffersGenerated"] = writeMerchantOffers(b.offers), boolByte(b.offersGenerated || len(b.offers) > 0)
	rows := make([]any, 0, len(b.gossips))
	for _, g := range b.gossips {
		rows = append(rows, map[string]any{"Target": villagerUUIDNBT(g.target), "Type": g.kind, "Value": int32(g.value)})
	}
	extra["Gossips"], extra["LastGossipDecay"] = rows, b.lastGossipDecay
}

func (t villagerType) newCuredVillager(opts world.EntitySpawnOpts, b *villagerMemory) *world.EntityHandle {
	return opts.New(t, villagerBehaviourConfig{
		XP: b.villagerXP, Level: b.villagerLevel, Age: b.villagerAge,
		Profession: b.profession, Type: b.villagerType, Finalized: true,
		Offers: append([]MerchantOffer(nil), b.offers...), OffersGenerated: b.offersGenerated || len(b.offers) > 0,
		Gossips: b.gossips, LastGossipDecay: b.lastGossipDecay,
	})
}
