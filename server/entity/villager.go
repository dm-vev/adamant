package entity

import (
	"fmt"
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// VillagerType stores a Java villager's trade career and villager identity.
var entityVillagerType villagerType

type villagerType struct{}

func init() {
	conversionVillagers = entityVillagerType
}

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

// VillagerBehaviourConfig stores Java villager state decoded from NBT.
type villagerBehaviourConfig struct {
	Health, MaxHealth                                                                                          float64
	XP, Level, FoodLevel, RestocksToday, Age                                                                   int
	Profession, Type                                                                                           string
	Offers                                                                                                     []MerchantOffer
	Inventory                                                                                                  []villagerInventorySlot
	Gossips                                                                                                    []villagerGossip
	LastGossip, LastGossipDecay, LastRestock, RestockCheckDay                                                  int64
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
	if c.MaxHealth <= 0 || !isFiniteFloat(c.MaxHealth) {
		c.MaxHealth = 20
	}
	health := c.Health
	if !c.healthSet || !isFiniteFloat(health) || health <= 0 {
		health = c.MaxHealth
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
	b := &villagerBehaviour{health: NewHealthManager(health, c.MaxHealth), effects: NewEffectManager(),
		speed:      villagerSpeed,
		profession: c.Profession, villagerType: c.Type, level: c.Level, xp: max(0, c.XP), foodLevel: max(0, c.FoodLevel), age: age, finalized: finalized, inventory: inv,
		offers: append([]MerchantOffer(nil), c.Offers...), offersGenerated: c.OffersGenerated, gossips: gossips, lastGossipDecay: c.LastGossipDecay,
		lastGossip: c.LastGossip, lastRestock: c.LastRestock, restockCheckDay: c.RestockCheckDay, restocksToday: max(0, c.RestocksToday),
	}
	b.br = newVillagerBrain(b)
	b.pending = villagerPendingMemories{jobSite: c.JobSite, home: c.Home, meetingPoint: c.MeetingPoint, potentialJobSite: c.PotentialJobSite,
		hasJobSite: c.HasJobSite, hasHome: c.HasHome, hasMeetingPoint: c.HasMeetingPoint, hasPotentialJobSite: c.HasPotentialJobSite,
		lastSlept: c.LastSlept, hasSlept: c.HasSlept, golemDetectedUntil: c.GolemDetectedUntil}
	return b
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

func NewVillager(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityVillagerType, villagerBehaviourConfig{})
}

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

func (b *villagerBehaviour) effectManager() *EffectManager { return b.effects }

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

func (v *Villager) Baby() bool     { return v.behaviour().age < 0 }
func (v *Villager) Age() int       { return v.behaviour().age }
func (v *Villager) SetAge(age int) { v.behaviour().age = age }

// CanBreed ports Villager.canBreed: a grown, awake villager with enough
// food.
func (v *Villager) CanBreed() bool {
	b := v.behaviour()
	return b.age == 0 && b.sleeping == nil && b.hasFoodPoints(12-b.foodLevel)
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

// setHeld sets the item the villager shows in its hand.
func (b *villagerBehaviour) setHeld(m *Mob, s item.Stack) {
	b.held = s
	world.BroadcastEntityItems(m.tx, m.Self)
}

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
		witch := convertMob(v.tx, v, NewWitch(opts), conversion{})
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

func (v *Villager) KnockBack(src mgl64.Vec3, force, height float64) {
	knockBack(v, src, force, height)
}
func (v *Villager) AddEffect(e effect.Effect)  { v.behaviour().effects.Add(e, v) }
func (v *Villager) RemoveEffect(t effect.Type) { v.behaviour().effects.Remove(t, v) }
func (v *Villager) Effects() []effect.Effect   { return v.behaviour().effects.Effects() }
func (v *Villager) Speed() float64             { return v.behaviour().speed }
func (v *Villager) SetSpeed(speed float64)     { v.behaviour().speed = speed }

func (v *Villager) Inventory() *inventory.Inventory { return v.behaviour().inventory }
func (v *Villager) Collect(stack item.Stack) (int, bool) {
	if stack.Empty() || !villagerWantsItem(stack, v.Profession()) {
		return 0, false
	}
	count, _ := v.behaviour().inventory.AddItem(stack)
	return count, true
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

var _ world.EntityType = villagerType{}
var _ Living = (*Villager)(nil)
var _ Merchant = (*Villager)(nil)
var _ Interactable = (*Villager)(nil)
var _ Collector = (*Villager)(nil)

// eggOffspring ports Villager.getBreedOffspring with itself as the partner:
// the baby takes the biome's type half of the time, otherwise the parent's.
func (v *Villager) eggOffspring(tx *world.Tx) *world.EntityHandle {
	biome := world.CanonicalBiomeName(tx.Biome(cube.PosFromVec3(v.Position())))
	variant := villagerTypeForBiome(biome)
	if tx.RegionRandom().NextDouble() >= 0.5 {
		variant = v.Variant()
	}
	conf := villagerBehaviourConfig{Profession: "minecraft:none", Type: variant, Level: 1, Age: newbornAge, Finalized: true}
	return world.EntitySpawnOpts{Position: v.Position()}.New(v.H().Type(), conf)
}
