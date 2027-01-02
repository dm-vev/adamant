package entity

import (
	"encoding/binary"
	"encoding/hex"
	"maps"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

const (
	// newbornAge is the twenty minutes of growth remaining at birth, in ticks.
	newbornAge = -24000
	// loveDuration is how long an animal stays in love after being fed.
	loveDuration = 600
)

// newbornAt skips natural spawn initialisation and starts the offspring
// at its parent's feet with zero rotation.
func newbornAt(parent world.Entity) world.EntitySpawnOpts {
	return world.EntitySpawnOpts{Position: parent.Position(), SpawnReason: "BREEDING", SpawnFinalized: true}
}

// setMobAge only needs the species' age field and the transaction in which
// viewers see the change between baby and adult.
func setMobAge(m interface {
	world.Entity
	ageTicks() *int
	currentTx() *world.Tx
}, ticks int) {
	age := m.ageTicks()
	wasBaby := *age < 0
	*age = ticks
	if wasBaby != (ticks < 0) {
		world.BroadcastEntityState(m.currentTx(), m)
	}
}

// readMobGrowth restores the state stored alongside Age. Each species
// decides how to interpret legacy IsBaby tags.
func readMobGrowth(tags map[string]any, state interface {
	decodeNBT(map[string]any)
}) int {
	state.decodeNBT(tags)
	return int(nbtconv.Int32(tags, "Age"))
}

// writeMobGrowth adds the species age and growth state to its extra tags.
func writeMobGrowth(tags map[string]any, age int, state interface {
	encodeNBT(map[string]any) map[string]any
}) map[string]any {
	if tags == nil {
		tags = make(map[string]any)
	}
	tags["Age"] = int32(age)
	return state.encodeNBT(tags)
}

// feedBreeder ports Animal.mobInteract and AgeableMob.mobInteract: food puts
// an adult that can fall in love in love when a player feeds it and lets a
// growing baby grow up a tenth of its remaining time faster, and a golden
// dandelion pauses or resumes the growth of a baby. The item is used up.
func feedBreeder(a breeder, user item.User, ctx *item.UseContext) bool {
	held, _ := user.HeldItems()
	if ctx == nil || held.Empty() {
		return false
	}
	b, age := a.breedingState(), a.ageTicks()
	if a.breedingFood(held) {
		player, isPlayer := user.(interface{ UUID() uuid.UUID })
		isPlayer = isPlayer && user.H() != nil && user.H().Type().EncodeEntity() == "minecraft:player"
		switch {
		case *age == 0 && b.inLove <= 0 && isPlayer && fallsInLove(a):
			ctx.SubtractFromCount(1)
			b.inLove, b.loveCause = loveDuration, player.UUID()
			viewBreederAction(a, LoveHeartsAction{})
			viewBreederState(a)
			return true
		case *age < 0 && !b.ageLocked:
			ctx.SubtractFromCount(1)
			ageUp(a, int(float32(-*age/20)*0.1), true)
			return true
		}
	}
	if itemNamed(held, "minecraft:golden_dandelion") && *age < 0 && b.ageLockTimer == 0 {
		// AgeableMob.setAgeLockedData: the baby starts growing anew.
		b.ageLocked, b.ageLockTimer = !b.ageLocked, 40
		setAge(a, newbornAge)
		ctx.SubtractFromCount(1)
		a.currentTx().PlaySound(a.Position(), sound.MobGrowth{Paused: b.ageLocked})
		return true
	}
	return false
}

// fallsInLove ports Animal.canFallInLove beyond not being in love yet, which
// species like hoglins restrict further.
func fallsInLove(a breeder) bool {
	c, ok := a.(interface{ canFallInLove() bool })
	return !ok || c.canFallInLove()
}

// mobStateWithFallback returns a read-only view for decoding. A save may have
// only a few tags in adamant:state and the rest at the root. Explicit zeros
// and false flags in the state take precedence.
func mobStateWithFallback(m map[string]any, aliases ...[2]string) map[string]any {
	state := readNativeMobExtraState(m)
	if state == nil {
		return m
	}
	out := maps.Clone(m)
	// Resolve the source of a field before choosing between its spellings.
	for _, pair := range aliases {
		if state[pair[0]] != nil || state[pair[1]] != nil {
			delete(out, pair[0])
			delete(out, pair[1])
		}
	}
	maps.Copy(out, state)
	return out
}

// animalHealth reads the health attribute and falls back to flat tags for
// missing fields. Cats and parrots also write those tags on every save,
// so their Health and MaxHealth take precedence over the attribute.
func animalHealth(state map[string]any, preferTags bool) (health, maximum float64, set bool) {
	a, _ := nativeMobAttribute(state, "minecraft:health")
	health, maximum = a.Current, a.Base
	_, set = a.Raw["Current"]
	_, hasBase := a.Raw["Base"]
	if h, ok := state["Health"].(float32); ok && (preferTags || !set) {
		health, set = float64(h), true
	}
	if h, ok := state["MaxHealth"].(float32); ok && (preferTags || !hasBase) {
		maximum = float64(h)
	}
	if !isFiniteFloat(maximum) {
		maximum = 0
	}
	if !isFiniteFloat(health) {
		health, set = 0, false
	}
	return health, maximum, set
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

// Golems and endermen accept textual UUIDs and four-int slices for
// anger targets. Other mob tags use the more permissive array decoder.
func golemUUIDNBT(raw string) []int32 {
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return []int32{int32(binary.BigEndian.Uint32(id[0:4])), int32(binary.BigEndian.Uint32(id[4:8])), int32(binary.BigEndian.Uint32(id[8:12])), int32(binary.BigEndian.Uint32(id[12:16]))}
}

func golemUUIDString(raw any) string {
	parts, ok := raw.([]int32)
	if !ok || len(parts) != 4 {
		if text, ok := raw.(string); ok {
			id, err := uuid.Parse(text)
			if err == nil {
				return id.String()
			}
		}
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

type zombieSpawnGroupData struct {
	baby                  bool
	canSpawnJockey        bool
	triedToSpawnCamelHusk bool
}

// chickenJockey is how Zombie.finalizeSpawn makes a baby zombie a chicken
// jockey.
type chickenJockey int

const (
	noChickenJockey chickenJockey = iota
	// nearbyChickenJockey rides a chicken near that nothing rides.
	nearbyChickenJockey
	// newChickenJockey rides a chicken that spawns with it.
	newChickenJockey
)

// finalizeZombieSpawn ports what Zombie.finalizeSpawn decides for all
// zombies. populate fills in the equipment of the kind, as its
// populateDefaultEquipmentSlots does, before its spawn equipment may be
// enchanted and, on Halloween, a pumpkin put on its head.
func finalizeZombieSpawn(reason string, difficulty world.LocalDifficulty, r *vanilla.Random, group *world.EntitySpawnGroup, h equipmentHolder, populate func()) (baby, canBreakDoors, canPickupLoot bool, jockey chickenJockey) {
	if r == nil {
		return
	}
	if reason != "conversion" {
		canPickupLoot = float64(r.NextFloat()) < .55*float64(difficulty.SpecialMultiplier())
	}
	data := (*zombieSpawnGroupData)(nil)
	if group != nil {
		data, _ = group.Data.(*zombieSpawnGroupData)
	}
	if data == nil {
		data = &zombieSpawnGroupData{baby: r.NextFloat() < .05, canSpawnJockey: true}
		if group != nil {
			group.Data = data
		}
	}
	baby = data.baby
	if baby && data.canSpawnJockey {
		if r.NextFloat() < .05 {
			jockey = nearbyChickenJockey
		} else if r.NextFloat() < .05 {
			jockey = newChickenJockey
		}
	}
	canBreakDoors = float64(r.NextFloat()) < float64(difficulty.SpecialMultiplier())*.1
	if reason != "conversion" {
		populate()
		populateDefaultEnchantments(h, r, difficulty.SpecialMultiplier())
	}
	halloweenHead(h, r)
	return
}

// rideChickenJockey makes a baby zombie a chicken jockey as
// Zombie.finalizeSpawn does: it gets on the first chicken near that nothing
// rides, or on one that spawns with it.
func rideChickenJockey(tx *world.Tx, rider world.Entity, jockey chickenJockey) {
	var chicken interface {
		world.Entity
		markChickenJockey()
	}
	switch jockey {
	case nearbyChickenJockey:
		box := rider.H().Type().BBox(rider).Translate(rider.Position()).GrowVec3(mgl64.Vec3{5, 3, 5})
		for e := range tx.EntitiesWithin(box) {
			if c, ok := e.(*Chicken); ok && !c.Dead() && len(passengersOf(tx, c)) == 0 {
				chicken = c
				break
			}
		}
	case newChickenJockey:
		opts := world.EntitySpawnOpts{Position: rider.Position(), Rotation: cube.Rotation{rider.Rotation().Yaw(), 0}, SpawnReason: "jockey"}
		if c, ok := tx.AddEntity(NewChicken(opts, ChickenBehaviourConfig{})).(*Chicken); ok {
			chicken = c
		}
	}
	if chicken == nil {
		return
	}
	chicken.markChickenJockey()
	mobStartRiding(tx, rider, chicken, false)
}

// The spawn family binds the reinforcement placement test at startup.
// It owns the spawn predicates and the order in which they consume random draws.
var canSpawnReinforcement func(*world.Tx, world.EntityType, string, cube.Pos, *vanilla.Random) bool
