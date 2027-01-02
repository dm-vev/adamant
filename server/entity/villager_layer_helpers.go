package entity

import (
	"maps"
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// nativeMobStateAndHealth reads the flat scalar fields of a mob whose saved
// state may be split between the root and the extended compound. The returned
// view is read-only. A saved zero health is distinct from an absent value.
func nativeMobStateAndHealth(n map[string]any) (state map[string]any, health, maximum float64, set bool) {
	state = n
	extra := readNativeMobExtraState(n)
	if extra != nil {
		state = maps.Clone(n)
		maps.Copy(state, extra)
	}

	scalars := state
	if attr, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		health, maximum, set = attr.Current, attr.Base, true
		// Saves with extended state can have stale scalars at the root.
		// Only explicit scalars in that state override the attribute.
		if extra != nil {
			scalars = extra
		}
	}
	if v, ok := scalars["Health"].(float32); ok {
		health, set = float64(v), true
	}
	if v, ok := scalars["MaxHealth"].(float32); ok {
		maximum = float64(v)
	}
	return
}

// isMobEntity reports if an entity is a mob, as Java's Mob class: a living
// entity other than a player or armour stand.
func isMobEntity(e world.Entity) bool {
	_, living := e.(Living)
	switch e.H().Type().EncodeEntity() {
	case "minecraft:player", "minecraft:armor_stand":
		return false
	}
	return living
}

// raiderState is the state Java's PatrollingMonster and Raider keep: the
// patrol of the raider and whether it celebrates a won raid.
type raiderState struct {
	raidID                                    int64
	raidWave                                  int
	raidLeader                                bool
	patrolLeader, patrolling, hasPatrolTarget bool
	celebrating                               bool
	patrolTarget                              cube.Pos
}

type raiderBehaviour interface {
	raider() *raiderState
}

func (r *raiderState) raider() *raiderState { return r }

// hostileRaidMob identifies the illagers and ravagers eligible for raid
// spawning and automatic recruitment. Witches only join by assignment.
func hostileRaidMob(kind string) bool {
	switch kind {
	case "minecraft:evoker", "minecraft:vindicator", "minecraft:pillager", "minecraft:ravager":
		return true
	}
	return false
}

// patrolCaptain lets the spawner select a leader before the first world tick.
type patrolCaptain interface {
	leadPatrol(cube.Pos)
}

// MerchantOffer is one durable villager trade. Input and SecondaryInput are
// the required item stacks, Output is the result, Uses and MaxUses control
// exhaustion, and Demand/SpecialPrice carry Java's price modifiers.
type MerchantOffer struct {
	Input           item.Stack
	SecondaryInput  item.Stack
	Output          item.Stack
	Uses            int
	MaxUses         int
	XP              int
	RewardXP        bool
	Demand          int
	SpecialPrice    int
	Tier            int
	PriceMultiplier float32
}

// CostA returns the first input of the offer with its price applied, as
// Java's MerchantOffer.getCostA: the base count, plus the demand times the
// price multiplier rounded down if positive, plus the special price, kept
// between 1 and the item's stack size.
func (offer MerchantOffer) CostA() item.Stack {
	base := offer.Input.Count()
	demand := int(math.Floor(float64(float32(int32(base)*int32(offer.Demand)) * offer.PriceMultiplier)))
	price := min(max(base+max(0, demand)+offer.SpecialPrice, 1), offer.Input.MaxCount())
	return offer.Input.Grow(price - base)
}

type villagerGossip struct {
	target, kind string
	value        int
}

// villagerMemory holds only the identity, career and reputation that
// survive zombification. It owns its offers and flattened gossip entries.
type villagerMemory struct {
	profession, villagerType               string
	villagerLevel, villagerXP, villagerAge int
	offers                                 []MerchantOffer
	gossips                                []villagerGossip
	lastGossipDecay                        int64
	offersGenerated                        bool
}

// A villager supplies its current trades without generating new ones.
type villagerMemorySource interface {
	Baby() bool
	rememberVillager(*villagerMemory)
}

// villagerConversion keeps the villager's save format and spawn defaults
// on the villager side of a zombie conversion.
type villagerConversion interface {
	memorySource(world.Entity) villagerMemorySource
	readVillagerMemory(n, extra map[string]any, memory *villagerMemory)
	writeVillagerMemory(map[string]any, *villagerMemory)
	newCuredVillager(world.EntitySpawnOpts, *villagerMemory) *world.EntityHandle
}

// The villager family binds its built-in codec once at package initialisation.
// Zombie saves and cures must work independently of any world or registry.
var conversionVillagers villagerConversion

// The villager family supplies the patrol spawner. Natural spawning
// schedules it between phantoms and cats on the same random stream.
var patrolSpawnTick func(*world.Tx, *vanilla.Random)
