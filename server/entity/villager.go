package entity

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// VillagerType stores a Java villager's trade career and villager identity.
var entityVillagerType villagerType

type villagerType struct{}

func (villagerType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		villagerBehaviourConfig{}.Apply(data)
	}
	return &Villager{Ent: &Ent{tx: tx, handle: h, data: data}}
}
func (villagerType) EncodeEntity() string { return "minecraft:villager" }
func (villagerType) BBox(e world.Entity) cube.BBox {
	if v, ok := e.(*Villager); ok && v.behaviour().sleeping != nil {
		// Entity.SLEEPING_DIMENSIONS.
		return cube.Box(-.1, 0, -.1, .1, .2, .1)
	}
	if v, ok := e.(*Villager); ok && v.Baby() {
		return cube.Box(-.245, 0, -.245, .245, .98, .245)
	}
	return cube.Box(-.3, 0, -.3, .3, 1.95, .3)
}
func (villagerType) DecodeNBT(nbt map[string]any, data *world.EntityData) {
	source := readNativeMobExtraState(nbt)
	if source == nil {
		source = nbt
	}
	c := villagerBehaviourConfig{}
	if _, ok := source["Health"]; ok {
		if h := float64(nbtconv.Float32(source, "Health")); isFiniteFloat(h) {
			c.Health, c.healthSet = h, true
		}
	}
	if health, ok := nativeMobAttribute(nbt, "minecraft:health"); ok && isFiniteFloat(health.Current) {
		c.Health, c.healthSet = health.Current, true
	}
	if _, ok := source["Xp"]; ok {
		c.XP = max(0, int(nbtconv.Int32(source, "Xp")))
	}
	if _, ok := source["Age"]; ok {
		c.Age = int(nbtconv.Int32(source, "Age"))
	}
	c.Finalized = nbtconv.Bool(source, "VillagerDataFinalized")
	c.FoodLevel = int(nbtconv.Uint8(source, "FoodLevel"))
	c.LastGossipDecay = nbtconv.Int64(source, "LastGossipDecay")
	c.LastRestock = nbtconv.Int64(source, "LastRestock")
	c.RestocksToday = int(nbtconv.Int32(source, "RestocksToday"))
	c.LastSlept = nbtconv.Int64(source, "VillagerLastSlept")
	c.HasSlept = nbtconv.Bool(source, "VillagerHasSlept")
	c.GolemDetectedUntil = nbtconv.Int64(source, "VillagerGolemDetectedUntil")
	c.JobSite, c.HasJobSite = villagerReadPos(source["VillagerJobSite"])
	c.Home, c.HasHome = villagerReadPos(source["VillagerHome"])
	c.PotentialJobSite, c.HasPotentialJobSite = villagerReadPos(source["VillagerPotentialJobSite"])
	c.MeetingPoint, c.HasMeetingPoint = villagerReadPos(source["VillagerMeetingPoint"])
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
		if _, hasType := d["type"]; hasType {
			if _, hasProfession := d["profession"]; hasProfession {
				if _, hasLevel := d["level"]; hasLevel {
					c.Finalized = true
				}
			}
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
			if target != "" && value >= 2 && villagerGossipType(kind) {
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
		"Inventory":    inventoryRows, "Offers": rows, "Gossips": gossips, "LastGossipDecay": b.lastGossipDecay,
		"LastRestock": b.lastRestock, "RestocksToday": int32(b.restocksToday)}
	mem := b.savedMemories()
	result["VillagerLastSlept"], result["VillagerHasSlept"], result["VillagerGolemDetectedUntil"] = mem.lastSlept, boolByte(mem.hasSlept), mem.golemDetectedUntil
	if mem.hasJobSite {
		result["VillagerJobSite"] = villagerPosNBT(mem.jobSite)
	}
	if mem.hasHome {
		result["VillagerHome"] = villagerPosNBT(mem.home)
	}
	if mem.hasPotentialJobSite {
		result["VillagerPotentialJobSite"] = villagerPosNBT(mem.potentialJobSite)
	}
	if mem.hasMeetingPoint {
		result["VillagerMeetingPoint"] = villagerPosNBT(mem.meetingPoint)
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
			delete(extraState, key)
		}
	}
	return mergeNativeMobExtraState(native, extraState)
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
func villagerPosNBT(pos cube.Pos) []int32 {
	return []int32{int32(pos[0]), int32(pos[1]), int32(pos[2])}
}
func villagerReadPos(raw any) (cube.Pos, bool) {
	coordinates, ok := raw.([]int32)
	if !ok || len(coordinates) != 3 {
		return cube.Pos{}, false
	}
	return cube.Pos{int(coordinates[0]), int(coordinates[1]), int(coordinates[2])}, true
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

type villagerGossip struct {
	target, kind string
	value        int
}

func villagerGossipType(kind string) bool {
	switch kind {
	case "major_negative", "minor_negative", "minor_positive", "major_positive", "trading":
		return true
	}
	return false
}

type villagerInventorySlot struct {
	Slot  int
	Stack item.Stack
}

// VillagerBehaviourConfig stores Java villager state decoded from NBT.
type villagerBehaviourConfig struct {
	Health                                                                                                     float64
	XP, Level, FoodLevel, RestocksToday, Age                                                                   int
	Profession, Type                                                                                           string
	Offers                                                                                                     []MerchantOffer
	Inventory                                                                                                  []villagerInventorySlot
	Gossips                                                                                                    []villagerGossip
	LastGossipDecay, LastRestock                                                                               int64
	LastSlept, GolemDetectedUntil                                                                              int64
	JobSite, PotentialJobSite, Home, MeetingPoint                                                              cube.Pos
	HasJobSite, HasPotentialJobSite, HasHome, HasMeetingPoint, HasSlept, Finalized, OffersGenerated, healthSet bool
}

func (c villagerBehaviourConfig) Apply(data *world.EntityData) { data.Data = c.New() }
func (c villagerBehaviourConfig) New() *villagerBehaviour {
	if c.Level < 1 || c.Level > 5 {
		c.Level = 1
	}
	if c.Profession == "" {
		c.Profession = "minecraft:none"
	}
	if c.Type == "" {
		c.Type = "minecraft:plains"
	}
	health := c.Health
	if !c.healthSet || health <= 0 {
		health = 20
	}
	gossips := make(map[string]map[string]int)
	for _, g := range c.Gossips {
		if gossips[g.target] == nil {
			gossips[g.target] = make(map[string]int)
		}
		gossips[g.target][g.kind] = g.value
	}
	inv := inventory.New(8, nil)
	for _, row := range c.Inventory {
		if row.Slot >= 0 && row.Slot < 8 {
			_ = inv.SetItem(row.Slot, row.Stack)
		}
	}
	age, finalized := c.Age, c.Finalized
	b := &villagerBehaviour{health: NewHealthManager(health, 20), effects: NewEffectManager(),
		speed:      villagerSpeed,
		profession: c.Profession, villagerType: c.Type, level: c.Level, xp: max(0, c.XP), foodLevel: max(0, c.FoodLevel), age: age, finalized: finalized, inventory: inv,
		offers: append([]MerchantOffer(nil), c.Offers...), offersGenerated: c.OffersGenerated, gossips: gossips, lastGossipDecay: c.LastGossipDecay,
		lastRestock: c.LastRestock, restocksToday: max(0, c.RestocksToday),
	}
	b.br = newVillagerBrain(b)
	b.pending = villagerPendingMemories{jobSite: c.JobSite, home: c.Home, meetingPoint: c.MeetingPoint, potentialJobSite: c.PotentialJobSite,
		hasJobSite: c.HasJobSite, hasHome: c.HasHome, hasMeetingPoint: c.HasMeetingPoint, hasPotentialJobSite: c.HasPotentialJobSite,
		lastSlept: c.LastSlept, hasSlept: c.HasSlept, golemDetectedUntil: c.GolemDetectedUntil}
	return b
}

// villagerPendingMemories are the memories of a villager read from NBT until
// its brain starts in a world.
type villagerPendingMemories struct {
	jobSite, home, meetingPoint, potentialJobSite             cube.Pos
	hasJobSite, hasHome, hasMeetingPoint, hasPotentialJobSite bool
	lastSlept, golemDetectedUntil                             int64
	hasSlept                                                  bool
}

type villagerBehaviour struct {
	health                   *HealthManager
	effects                  *EffectManager
	ai                       MobAI
	br                       *brain
	pending                  villagerPendingMemories
	speed                    float64
	profession, villagerType string
	level, xp                int
	offers                   []MerchantOffer
	inventory                *inventory.Inventory
	gossips                  map[string]map[string]int
	lastGossipDecay          int64
	lastRestock, lastGossip  int64
	restockCheckDay          int64
	age, foodLevel           int
	restocksToday            int
	finalized                bool
	offersGenerated, dead    bool
	trading                  tradingPlayer
	// sleeping is the bed the villager sleeps in.
	sleeping *cube.Pos
	// sleepFacing is the direction from the foot of that bed to its head.
	sleepFacing cube.Direction
	// held is the item the villager shows in its hand.
	held item.Stack
	// lastTick is the tick the villager last ticked at.
	lastTick int64
}

func (b *villagerBehaviour) Baby() bool { return b.age < 0 }

type Villager struct{ *Ent }

func (v *Villager) behaviour() *villagerBehaviour { return v.Behaviour().(*villagerBehaviour) }
func (v *Villager) Tick(tx *world.Tx, current int64) {
	b := v.behaviour()
	b.effects.Tick(v, tx)
	v.Ent.Tick(tx, current)
	if b.dead || v.tx == nil {
		return
	}
	// Villager.tick.
	b.lastTick = current
	b.tickGossip(current)
	wasBaby := b.age < 0
	if b.age < 0 {
		b.age = min(0, b.age+1)
	} else if b.age > 0 {
		b.age = max(0, b.age-1)
	}
	if wasBaby != (b.age < 0) && b.ai.started {
		// Villager.ageBoundaryReached.
		b.refreshBrain(b.ai.Mob(v.Ent, v))
		v.updateState()
	}
}

// StartTrading claims the villager for a trading player.
func (v *Villager) StartTrading(user *world.EntityHandle) bool {
	b := v.behaviour()
	if b.sleeping != nil || v.Dead() || b.cannotTrade() {
		return false
	}
	if err := v.ensureVillagerOffers(); err != nil || len(b.offers) == 0 {
		return false
	}
	return b.trading.start(user)
}

func (b *villagerBehaviour) cannotTrade() bool {
	return b.profession == "" || b.profession == "minecraft:none" || b.profession == "minecraft:nitwit"
}

// StopTrading ends a trade with user.
func (v *Villager) StopTrading(user *world.EntityHandle) { v.behaviour().trading.stop(user) }

func (b *villagerBehaviour) mobAI() *MobAI { return &b.ai }
func (b *villagerBehaviour) brain() *brain { return b.br }

// Tick runs the MobAI of the villager with its brain.
func (b *villagerBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	v, ok := e.living().(*Villager)
	if !ok {
		v = &Villager{Ent: e}
	}
	b.ai.MovementSpeed = b.speed
	if b.ai.started {
		return b.ai.Tick(e, v, nil)
	}
	return b.ai.Tick(e, v, func(m *Mob) {
		m.AI.nav.SetCanOpenDoors(true)
		m.AI.nav.SetCanFloat(true)
		m.AI.nav.SetRequiredPathLength(m, 48)
		b.applyPendingMemories(m)
		b.br.start(m)
		b.updateActivityFromSchedule(m)
	})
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

// customServerAiStep ports Villager.customServerAiStep: a villager without
// offers stops trading.
func (b *villagerBehaviour) customServerAiStep(m *Mob) {
	b.br.tick(m)
	if len(b.offers) == 0 && b.offersGenerated && b.trading.user != nil {
		b.trading.user = nil
	}
	if _, ok := b.trading.tick(m.tx, m.data.Pos); !ok {
		b.trading.user = nil
	}
}

// afterAiStep ports Mob.aiStep picking up items for a villager.
func (b *villagerBehaviour) afterAiStep(m *Mob) { b.pickUpItems(m) }

// HeldItems returns the item the villager shows in its hand.
func (v *Villager) HeldItems() (item.Stack, item.Stack) { return v.behaviour().held, item.Stack{} }

// SetHeldItems changes the item the villager holds and shows its viewers. The
// villager has no off hand to fill.
func (v *Villager) SetHeldItems(main, _ item.Stack) {
	b := v.behaviour()
	b.setHeld(b.ai.Mob(v.Ent, v), main)
}

// Sleeping returns the bed the villager sleeps in.
func (v *Villager) Sleeping() (cube.Pos, bool) {
	if s := v.behaviour().sleeping; s != nil {
		return *s, true
	}
	return cube.Pos{}, false
}

// SleepFacing returns the direction from the foot of the bed the villager
// sleeps in to its head, which it lies along with its head to the pillow.
func (v *Villager) SleepFacing() cube.Direction { return v.behaviour().sleepFacing }

// HearBell ports BellBlockEntity.updateEntities: the villager remembers when
// it heard a bell.
func (v *Villager) HearBell(time int64) { v.behaviour().br.set(memHeardBellTime, time) }

func (v *Villager) Health() float64        { return v.behaviour().health.Health() }
func (v *Villager) MaxHealth() float64     { return v.behaviour().health.MaxHealth() }
func (v *Villager) SetMaxHealth(h float64) { v.behaviour().health.SetMaxHealth(h) }
func (v *Villager) Dead() bool             { return v.behaviour().dead || v.Health() <= 0 }

// releasePOIs ports Villager.releaseAllPois.
func (v *Villager) releasePOIs(tx *world.Tx) {
	b := v.behaviour()
	if tx == nil || !b.ai.started {
		return
	}
	m := b.ai.Mob(v.Ent, v)
	for _, mem := range []memoryType{memHome, memJobSite, memPotentialJobSite, memMeetingPoint} {
		b.releasePoi(m, mem)
	}
}

// Hurt ports Villager.setLastHurtByMob and die: villagers near hear when a
// villager is hurt or killed, and think worse of the culprit.
func (v *Villager) Hurt(d float64, src world.DamageSource) (float64, bool) {
	b := v.behaviour()
	if v.Dead() || d < 0 {
		return 0, false
	}
	if _, bolt := src.(LightningDamageSource); bolt && v.tx.World().Difficulty() != world.DifficultyPeaceful {
		// Villager.thunderHit: lightning turns a villager into a witch
		// that stays.
		v.releasePOIs(v.tx)
		opts := world.EntitySpawnOpts{Position: v.Position(), Rotation: v.Rotation(), SpawnReason: "conversion"}
		witch := convertMob(v.tx, v, opts.New(entityWitchType, witchConfig{}), conversion{})
		if p, ok := witch.(interface{ SetPersistenceRequired(bool) }); ok {
			p.SetPersistenceRequired(true)
		}
		b.dead = true
		return 0, true
	}
	var ok bool
	if d, ok = b.ai.DamageCooldown(v.tx, d); !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(b.effects, d, src); !ok {
		return 0, false
	}
	b.health.AddHealth(-d)
	b.ai.Hurt(src)
	killer := mobKiller(src)
	if _, living := killer.(Living); living {
		v.OnReputationEventFrom("villager_hurt", killer)
	}
	if b.sleeping != nil && b.ai.started {
		b.stopSleeping(b.ai.Mob(v.Ent, v))
	}
	v.viewAction(HurtAction{})
	onMobHurt(v.tx, v)
	if v.Dead() {
		b.dead = true
		if killer != nil && b.ai.started {
			// Villager.tellWitnessesThatIWasMurdered.
			m := b.ai.Mob(v.Ent, v)
			if seen := visibleLiving(m); seen != nil {
				for _, e := range seen.findAll(m, isVillagerMob) {
					e.(*Villager).OnReputationEventFrom("villager_killed", killer)
				}
			}
		}
		v.releasePOIs(v.tx)
		v.viewAction(DeathAction{})
		dropAllDeathLoot(v.tx, v, src)
		_ = v.CloseIn(v.tx)
	}
	return d, true
}
func (v *Villager) Heal(h float64, _ world.HealingSource) float64 {
	if v.Dead() || h <= 0 {
		return 0
	}
	old := v.Health()
	v.behaviour().health.AddHealth(h)
	return v.Health() - old
}
func (v *Villager) Baby() bool     { return v.behaviour().age < 0 }
func (v *Villager) Age() int       { return v.behaviour().age }
func (v *Villager) SetAge(age int) { v.behaviour().age = age }

// CanBreed ports Villager.canBreed: a grown, awake villager with enough
// food.
func (v *Villager) CanBreed() bool {
	b := v.behaviour()
	return b.age == 0 && b.sleeping == nil && b.foodLevel+b.foodPoints() >= 12
}
func (v *Villager) FoodLevel() int { return v.behaviour().foodLevel }
func (v *Villager) AddFood(points int) {
	if points > 0 {
		v.behaviour().foodLevel = min(24, v.behaviour().foodLevel+points)
	}
}

// MarkSlept records the LAST_SLEPT memory, which golem summoning needs.
func (v *Villager) MarkSlept(tick int64) { v.behaviour().br.set(memLastSlept, tick) }

// MarkGolemDetected records the GOLEM_DETECTED_RECENTLY memory, as
// GolemSensor.golemDetected.
func (v *Villager) MarkGolemDetected(int64) {
	v.behaviour().br.setWithExpiry(memGolemDetectedRecently, true, 599)
}

// WantsToSpawnGolem ports Villager.wantsToSpawnGolem: a villager that slept
// within a day and saw no golem recently.
func (v *Villager) WantsToSpawnGolem(tick int64) bool {
	br := v.behaviour().br
	slept, ok := br.get(memLastSlept)
	return ok && tick-slept.(int64) < 24000 && !br.has(memGolemDetectedRecently)
}

// BreedWith creates a child with Java's 50/25/25 biome/parent variant selection.
func (v *Villager) BreedWith(tx *world.Tx, partner *Villager, random *vanilla.Random) *world.EntityHandle {
	if partner == nil || partner == v || random == nil || !v.CanBreed() || !partner.CanBreed() {
		return nil
	}
	v.behaviour().age = 6000
	partner.behaviour().age = 6000
	variant := villagerTypeForBiome(world.CanonicalBiomeName(tx.Biome(cube.PosFromVec3(v.Position()))))
	roll := random.NextDouble()
	if roll >= .5 {
		variant = v.Variant()
	}
	if roll >= .75 {
		variant = partner.Variant()
	}
	conf := villagerBehaviourConfig{Profession: "minecraft:none", Type: variant, Level: 1, Age: -24000, Finalized: true}
	return world.EntitySpawnOpts{Position: v.Position()}.New(entityVillagerType, conf)
}

// FinalizeSpawn applies Java's one-time villager variant/profession finalization.
func (v *Villager) FinalizeSpawn(reason string, _ *vanilla.Random) {
	b := v.behaviour()
	if b.finalized {
		return
	}
	if reason == "breeding" {
		b.profession = "minecraft:none"
		b.level = 1
		b.xp = 0
		b.offers = nil
	}
	b.villagerType = villagerTypeForBiome(world.CanonicalBiomeName(v.tx.Biome(cube.PosFromVec3(v.Position()))))
	b.finalized = true
}
func villagerTypeForBiome(name string) string {
	name = strings.TrimPrefix(name, "minecraft:")
	switch name {
	case "badlands", "desert", "eroded_badlands", "wooded_badlands":
		return "minecraft:desert"
	case "bamboo_jungle", "jungle", "sparse_jungle":
		return "minecraft:jungle"
	case "savanna_plateau", "savanna", "windswept_savanna":
		return "minecraft:savanna"
	case "deep_frozen_ocean", "frozen_ocean", "frozen_river", "ice_spikes", "snowy_beach", "snowy_taiga", "snowy_plains", "grove", "snowy_slopes", "frozen_peaks", "jagged_peaks":
		return "minecraft:snow"
	case "swamp", "mangrove_swamp":
		return "minecraft:swamp"
	case "old_growth_spruce_taiga", "old_growth_pine_taiga", "windswept_gravelly_hills", "windswept_hills", "taiga", "windswept_forest":
		return "minecraft:taiga"
	default:
		return "minecraft:plains"
	}
}
func (v *Villager) Inventory() *inventory.Inventory { return v.behaviour().inventory }
func (v *Villager) Collect(stack item.Stack) (int, bool) {
	if stack.Empty() || !villagerWantsItem(stack, v.Profession()) {
		return 0, false
	}
	count, _ := v.behaviour().inventory.AddItem(stack)
	return count, true
}
func villagerWantsItem(stack item.Stack, profession string) bool {
	if villagerFoodPoints(stack) > 0 {
		return true
	}
	id, _ := stack.Item().EncodeItem()
	return profession == "minecraft:farmer" && (id == "minecraft:wheat_seeds" || id == "minecraft:beetroot_seeds" || id == "minecraft:bone_meal")
}
func villagerFoodPoints(stack item.Stack) int {
	id, _ := stack.Item().EncodeItem()
	switch id {
	case "minecraft:wheat", "minecraft:carrot", "minecraft:potato", "minecraft:beetroot":
		return 4 * stack.Count()
	case "minecraft:bread":
		return 12 * stack.Count()
	}
	return 0
}
func (b *villagerBehaviour) foodPoints() int {
	points := 0
	for _, stack := range b.inventory.Items() {
		points += villagerFoodPoints(stack)
	}
	return points
}
func (v *Villager) HasExcessFood() bool { return v.behaviour().foodPoints() >= 24 }
func (v *Villager) WantsMoreFood() bool { return v.behaviour().foodPoints() < 12 }
func (v *Villager) EatAndDigestFood() {
	b := v.behaviour()
	if b.foodLevel < 12 {
		for slot, stack := range b.inventory.Slots() {
			if stack.Empty() {
				continue
			}
			pointsPerItem := villagerFoodPoints(item.NewStack(stack.Item(), 1))
			if pointsPerItem <= 0 {
				continue
			}
			for stack.Count() > 0 && b.foodLevel < 12 {
				stack = stack.Grow(-1)
				b.foodLevel += pointsPerItem
			}
			_ = b.inventory.SetItem(slot, stack)
			if b.foodLevel >= 12 {
				break
			}
		}
	}
	b.foodLevel = max(0, b.foodLevel-12)
}
func (v *Villager) SetProfession(profession string) {
	b := v.behaviour()
	if b.profession == profession {
		return
	}
	b.profession = profession
	b.offers = nil
	b.offersGenerated = false
	if v.tx != nil {
		v.updateState()
	}
}
func (v *Villager) SetOffers(offers []MerchantOffer) {
	b := v.behaviour()
	b.offers = append([]MerchantOffer(nil), offers...)
	b.offersGenerated = true
}
func (v *Villager) Profession() string { return v.behaviour().profession }
func (v *Villager) Variant() string    { return v.behaviour().villagerType }
func (v *Villager) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(v, src, force, height)
}
func (v *Villager) AddEffect(e effect.Effect)  { v.behaviour().effects.Add(e, v) }
func (v *Villager) RemoveEffect(t effect.Type) { v.behaviour().effects.Remove(t, v) }
func (v *Villager) Effects() []effect.Effect   { return v.behaviour().effects.Effects() }
func (v *Villager) Speed() float64             { return v.behaviour().speed }
func (v *Villager) SetSpeed(speed float64)     { v.behaviour().speed = speed }

// MerchantName returns the Bedrock trade screen title of the profession.
func (v *Villager) MerchantName() string {
	name := strings.TrimPrefix(v.behaviour().profession, "minecraft:")
	switch name {
	case "armorer":
		name = "armor"
	case "leatherworker":
		name = "leather"
	case "toolsmith":
		name = "tool"
	case "weaponsmith":
		name = "weapon"
	}
	return "entity.villager." + name
}
func (v *Villager) MerchantProfession() string { return v.behaviour().profession }
func (v *Villager) MerchantLevel() int         { return v.behaviour().level }

// MerchantXP returns the villager's current trading experience.
func (v *Villager) MerchantXP() int { return v.behaviour().xp }

// ShowTradeProgress reports whether the trade screen shows a level progress bar.
func (v *Villager) ShowTradeProgress() bool { return true }
func (v *Villager) MerchantOffers() ([]MerchantOffer, error) {
	if err := v.ensureVillagerOffers(); err != nil {
		return nil, err
	}
	return append([]MerchantOffer(nil), v.behaviour().offers...), nil
}
func (v *Villager) MerchantOffersFor(user world.Entity) ([]MerchantOffer, error) {
	if err := v.ensureVillagerOffers(); err != nil {
		return nil, err
	}
	b := v.behaviour()
	offers := append([]MerchantOffer(nil), b.offers...)
	if user == nil {
		return offers, nil
	}
	reputation := b.reputation(user.H().UUID().String())
	for i := range offers {
		delta := math.Floor(float64(reputation) * float64(offers[i].PriceMultiplier))
		if !isFiniteFloat(delta) {
			continue
		}
		delta = max(-1e6, min(1e6, delta))
		offers[i].SpecialPrice -= int(delta)
	}
	return offers, nil
}
func (v *Villager) CompleteMerchantTrade(tx *world.Tx, user world.Entity, index int) (bool, error) {
	if tx != nil {
		v.bindTx(tx)
	}
	if err := v.ensureVillagerOffers(); err != nil {
		return false, err
	}
	b := v.behaviour()
	if index < 0 || index >= len(b.offers) {
		return false, nil
	}
	o := b.offers[index]
	if o.Input.Empty() || o.Output.Empty() || o.MaxUses <= 0 || o.Uses >= o.MaxUses {
		return false, nil
	}
	oldLevel, oldXP, oldOffers := b.level, b.xp, len(b.offers)
	gain := max(0, o.XP)
	newXP := b.xp
	if newXP > math.MaxInt-gain {
		newXP = math.MaxInt
	} else {
		newXP += gain
	}
	thresholds := [5]int{0, 10, 70, 150, 250}
	newLevel := max(1, min(5, b.level))
	for newLevel < 5 && newXP >= thresholds[newLevel] {
		newLevel++
	}
	if tx == nil && b.offersGenerated && newLevel > oldLevel {
		return false, fmt.Errorf("villager promotion requires an active world transaction")
	}
	if b.offersGenerated {
		b.level = newLevel
		for tier := oldLevel + 1; tier <= newLevel; tier++ {
			if err := v.addVillagerTradeLevel(tier); err != nil {
				b.level = oldLevel
				b.offers = b.offers[:oldOffers]
				b.xp = oldXP
				return false, err
			}
		}
	}
	b.level, b.xp = newLevel, newXP
	b.offers[index].Uses++
	if newLevel != oldLevel {
		v.updateState()
	}
	if user != nil {
		b.addGossip(user.H().UUID().String(), "trading", 2)
	}
	if tx != nil && o.RewardXP {
		// Villager.rewardTradeXp: 3-6 experience, 5 more on promotion.
		amount := 3 + randInt(randomOf(tx, v), 4)
		if newLevel != oldLevel {
			amount += 5
		}
		spawnTradeXP(tx, v.Position(), amount)
	}
	return true, nil
}

// spawnTradeXP drops trade experience half a block above the merchant.
func spawnTradeXP(tx *world.Tx, pos mgl64.Vec3, amount int) {
	for _, orb := range NewExperienceOrbs(tx, pos.Add(mgl64.Vec3{0, .5}), amount) {
		tx.AddEntity(orb)
	}
}
func (b *villagerBehaviour) reputation(target string) int {
	values := b.gossips[target]
	return -5*values["major_negative"] - values["minor_negative"] + values["minor_positive"] + 5*values["major_positive"] + values["trading"]
}
func (v *Villager) Reputation(user world.Entity) int {
	if user == nil {
		return 0
	}
	return v.behaviour().reputation(user.H().UUID().String())
}
func (v *Villager) OnReputationEventFrom(kind string, source world.Entity) {
	if source == nil {
		return
	}
	b := v.behaviour()
	switch kind {
	case "zombie_villager_cured":
		b.addGossip(source.H().UUID().String(), "major_positive", 20)
		b.addGossip(source.H().UUID().String(), "minor_positive", 25)
	case "trade":
		b.addGossip(source.H().UUID().String(), "trading", 2)
	case "villager_hurt":
		b.addGossip(source.H().UUID().String(), "minor_negative", 25)
	case "villager_killed":
		b.addGossip(source.H().UUID().String(), "major_negative", 25)
	}
}
func (b *villagerBehaviour) addGossip(target, kind string, amount int) {
	if target == "" || !villagerGossipType(kind) || amount == 0 {
		return
	}
	if b.gossips[target] == nil {
		b.gossips[target] = make(map[string]int)
	}
	maximum := map[string]int{"major_negative": 100, "minor_negative": 200, "minor_positive": 25, "major_positive": 20, "trading": 25}[kind]
	value := b.gossips[target][kind] + amount
	if value < 2 {
		delete(b.gossips[target], kind)
	} else {
		b.gossips[target][kind] = min(value, maximum)
	}
	if len(b.gossips[target]) == 0 {
		delete(b.gossips, target)
	}
}
func (b *villagerBehaviour) tickGossip(current int64) {
	if b.lastGossipDecay == 0 {
		b.lastGossipDecay = current
		return
	}
	if current-b.lastGossipDecay < 24000 {
		return
	}
	for target, entries := range b.gossips {
		for kind, value := range entries {
			decay := map[string]int{"major_negative": 10, "minor_negative": 20, "minor_positive": 1, "major_positive": 0, "trading": 2}[kind]
			value -= decay
			if value < 2 {
				delete(entries, kind)
			} else {
				entries[kind] = value
			}
		}
		if len(entries) == 0 {
			delete(b.gossips, target)
		}
	}
	b.lastGossipDecay = current
}
func villagerProfessionForWorkstation(poi string) string {
	switch poi {
	case "minecraft:blast_furnace":
		return "minecraft:armorer"
	case "minecraft:smoker":
		return "minecraft:butcher"
	case "minecraft:cartography_table":
		return "minecraft:cartographer"
	case "minecraft:brewing_stand":
		return "minecraft:cleric"
	case "minecraft:composter":
		return "minecraft:farmer"
	case "minecraft:barrel":
		return "minecraft:fisherman"
	case "minecraft:fletching_table":
		return "minecraft:fletcher"
	case "minecraft:cauldron":
		return "minecraft:leatherworker"
	case "minecraft:lectern":
		return "minecraft:librarian"
	case "minecraft:stonecutter":
		return "minecraft:mason"
	case "minecraft:loom":
		return "minecraft:shepherd"
	case "minecraft:smithing_table":
		return "minecraft:toolsmith"
	case "minecraft:grindstone":
		return "minecraft:weaponsmith"
	default:
		return ""
	}
}

// shouldRestock ports Villager.shouldRestock: a villager restocks twice a
// day at most, two minutes apart, when a trade was used.
func (v *Villager) shouldRestock(tx *world.Tx) bool {
	b := v.behaviour()
	now := tx.CurrentTick()
	newDay := now > b.lastRestock+12000
	day := int64(tx.World().Time() / 24000)
	newDay = newDay || b.restockCheckDay > 0 && day > b.restockCheckDay
	b.restockCheckDay = day
	if newDay {
		b.lastRestock = now
		b.restocksToday = 0
	}
	allowed := b.restocksToday == 0 || b.restocksToday < 2 && now > b.lastRestock+2400
	if !allowed {
		return false
	}
	for _, o := range b.offers {
		if o.Uses > 0 {
			return true
		}
	}
	return false
}

// restock ports Villager.restock: the demand of every trade updates and its
// uses reset.
func (v *Villager) restock() {
	b := v.behaviour()
	for i := range b.offers {
		o := &b.offers[i]
		o.Demand = max(0, o.Demand+o.Uses-(o.MaxUses-o.Uses))
		o.Uses = 0
	}
	if v.tx != nil {
		b.lastRestock = v.tx.CurrentTick()
	}
	b.restocksToday++
}

// Interact ports Villager.mobInteract: a player trades with a grown villager
// that is awake and trades with nobody else.
func (v *Villager) Interact(tx *world.Tx, user item.User, _ *item.UseContext) bool {
	b := v.behaviour()
	if v.Dead() || b.sleeping != nil || b.trading.user != nil && b.trading.user != user.H() {
		return false
	}
	if v.Baby() || b.cannotTrade() {
		// Villager.setUnhappy.
		tx.PlaySound(v.Position(), sound.Custom{Name: "entity.villager.no", Volume: 1, Pitch: 1})
		return true
	}
	v.bindTx(tx)
	if err := v.ensureVillagerOffers(); err != nil || len(b.offers) == 0 {
		tx.PlaySound(v.Position(), sound.Custom{Name: "entity.villager.no", Volume: 1, Pitch: 1})
		return true
	}
	opener, ok := user.(interface {
		OpenMerchant(world.Entity, Merchant, *world.Tx)
	})
	if !ok {
		return false
	}
	opener.OpenMerchant(v, v, tx)
	return true
}
func (v *Villager) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(v.tx, v, a)
}
func NewVillager(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityVillagerType, villagerBehaviourConfig{})
}

var _ world.EntityType = villagerType{}
var _ Living = (*Villager)(nil)
var _ Merchant = (*Villager)(nil)
var _ Interactable = (*Villager)(nil)
var _ Collector = (*Villager)(nil)

func (b *villagerBehaviour) effectManager() *EffectManager { return b.effects }
