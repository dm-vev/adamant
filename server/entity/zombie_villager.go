package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/google/uuid"
)

var zombieVillagerType = hostileType{id: "minecraft:zombie_villager", width: .6, height: 1.95, health: 20, speed: .23, attack: 3}

type ZombieVillager struct{ *zombieMob }

func NewZombieVillager(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(zombieVillagerType, zombieVillagerType)
}

// Only a zombie villager carries the trades and reputation of the
// villager it will become when cured.
type zombieVillagerData struct {
	cureTicks                              int
	cureStarter                            string
	profession, villagerType               string
	villagerLevel, villagerXP, villagerAge int
	offers                                 []MerchantOffer
	gossips                                []villagerGossip
	lastGossipDecay                        int64
	offersGenerated                        bool
}

func (b *zombieState) decodeFamily(n, extra map[string]any) {
	b.baby, b.canBreakDoors = nbtBool(n, "IsBaby"), nbtBool(n, "CanBreakDoors")
	b.conversionTime = int(nbtconv.Int32(extra, "InWaterTime"))
	b.drownedConversionTime, b.drownedConverting = readConversionTime(extra, "DrownedConversionTime")
	if b.zombieVillagerData == nil {
		return
	}
	b.cureTicks = int(nbtconv.Int32(n, "ConversionTime"))
	b.cureStarter = nbtconv.String(extra, "ConversionPlayer")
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
	entityVillagerType.DecodeNBT(source, &data)
	b.rememberVillager(data.Data.(*villagerBehaviour))
}

func (b *zombieVillagerData) rememberVillager(v *villagerBehaviour) {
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

func (b *zombieState) encodeFamily(native, extra map[string]any) {
	native["IsBaby"], native["CanBreakDoors"] = byte(boolByte(b.baby)), byte(boolByte(b.canBreakDoors))
	extra["InWaterTime"] = int32(b.conversionTime)
	extra["DrownedConversionTime"] = int32(-1)
	if b.drownedConverting {
		extra["DrownedConversionTime"] = int32(b.drownedConversionTime)
	}
	if b.zombieVillagerData == nil {
		return
	}
	native["ConversionTime"] = int32(b.cureTicks)
	if b.cureStarter != "" {
		extra["ConversionPlayer"] = b.cureStarter
	} else {
		delete(extra, "ConversionPlayer")
	}
	// A newly spawned zombie villager has no prior villager to save.
	if b.villagerLevel == 0 {
		return
	}
	extra["VillagerData"] = map[string]any{"type": b.villagerType, "profession": b.profession, "level": int32(b.villagerLevel)}
	extra["Xp"], extra["Age"] = int32(b.villagerXP), int32(b.villagerAge)
	extra["Offers"], extra["OffersGenerated"] = writeMerchantOffers(b.offers), boolByte(b.offersGenerated || len(b.offers) > 0)
	rows := make([]any, 0, len(b.gossips))
	for _, g := range b.gossips {
		rows = append(rows, map[string]any{"Target": villagerUUIDNBT(g.target), "Type": g.kind, "Value": int32(g.value)})
	}
	extra["Gossips"], extra["LastGossipDecay"] = rows, b.lastGossipDecay
}

func (m *zombieMob) Shaking() bool {
	b := m.state()
	return b.drownedConverting || b.zombieVillagerData != nil && b.cureTicks > 0
}

// VillagerData returns the profession and biome type a zombie villager keeps
// from the villager it was.
func (m *zombieMob) VillagerData() (profession, villagerType string) {
	b := m.state()
	if b.zombieVillagerData == nil {
		return "", ""
	}
	return b.profession, b.villagerType
}

func (m *zombieMob) AcceptItem(from world.Entity, tx *world.Tx, ctx *item.UseContext) bool {
	b := m.state()
	if b.kind != "minecraft:zombie_villager" || b.cureTicks > 0 || !m.hasEffect(effect.Weakness) {
		return false
	}
	u, ok := from.(item.User)
	if !ok {
		return false
	}
	main, _ := u.HeldItems()
	if main.Empty() {
		return false
	}
	if _, ok := main.Item().(item.GoldenApple); !ok {
		return false
	}
	ctx.SubtractFromCount(1)
	// ZombieVillager.startConverting: the cure takes three to five minutes,
	// during which the zombie villager is strong.
	b.cureTicks = 3600 + int(b.random.NextInt(2401))
	b.cureStarter = from.H().UUID().String()
	m.RemoveEffect(effect.Weakness)
	m.AddEffect(effect.New(effect.Strength, 1, time.Duration(b.cureTicks)*time.Second/20))
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.zombie_villager.cure", Volume: 1 + float64(b.random.NextFloat()), Pitch: float64(b.random.NextFloat())*.7 + .3})
	m.updateState()
	return true
}
func (m *zombieMob) Interact(tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	return m.AcceptItem(u, tx, ctx)
}

// tickCure ports ZombieVillager.tick while it converts: the cure goes
// faster near beds and iron bars, and turns the zombie villager into the
// villager it was.
func (m *zombieMob) tickCure(tx *world.Tx) bool {
	b := m.state()
	if b.kind != "minecraft:zombie_villager" || b.cureTicks <= 0 || m.Dead() {
		return false
	}
	if b.cureTicks -= m.cureProgress(tx); b.cureTicks > 0 {
		return false
	}
	m.finishCure(tx)
	return true
}

// cureProgress ports ZombieVillager.getConversionProgress: now and then each
// of up to 14 blocks near that speed curing up speeds it up.
func (m *zombieMob) cureProgress(tx *world.Tx) int {
	b, amount := m.state(), 1
	if b.random.NextFloat() >= .01 {
		return amount
	}
	p, special := m.Position(), 0
	for x := int(p[0]) - 4; x < int(p[0])+4 && special < 14; x++ {
		for y := int(p[1]) - 4; y < int(p[1])+4 && special < 14; y++ {
			for z := int(p[2]) - 4; z < int(p[2])+4 && special < 14; z++ {
				if blockInTag(tx.Block(cube.Pos{x, y, z}), "speeds_up_zombie_villager_curing") {
					if b.random.NextFloat() < .3 {
						amount++
					}
					special++
				}
			}
		}
	}
	return amount
}

// finishCure ports ZombieVillager.finishConversion: the villager keeps the
// data, trades and experience of the zombie villager, drops only the items
// it picked up, and the player who cured it gains its favour.
func (m *zombieMob) finishCure(tx *world.Tx) {
	b := m.state()
	for slot := range equipmentSlots {
		if stack := *b.equipment(slot); !stack.Empty() && b.dropChance(slot) > 1 {
			tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.Position()}, stack))
		}
		*b.equipment(slot) = item.Stack{}
	}
	config := villagerBehaviourConfig{XP: b.villagerXP, Level: b.villagerLevel, Age: b.villagerAge, Profession: b.profession, Type: b.villagerType, Offers: append([]MerchantOffer(nil), b.offers...), Finalized: true, OffersGenerated: b.offersGenerated || len(b.offers) > 0, Gossips: b.gossips, LastGossipDecay: b.lastGossipDecay}
	opts := world.EntitySpawnOpts{Position: m.Position(), Rotation: m.Rotation(), SpawnReason: "conversion"}
	converted := convertMob(tx, m, opts.New(entityVillagerType, config), conversion{})
	villager, ok := converted.(*Villager)
	if !ok {
		return
	}
	if id, err := uuid.Parse(b.cureStarter); err == nil {
		if p, ok := tx.EntityByUUID(id); ok && isPlayerEntity(p) {
			villager.OnReputationEventFrom("zombie_villager_cured", p)
		}
	}
	villager.AddEffect(effect.New(effect.Nausea, 1, 10*time.Second))
	tx.PlaySound(m.Position(), sound.Custom{Name: "entity.zombie_villager.converted", Volume: 1, Pitch: 1})
}

func (b *zombieState) removeWhenFarAway(*Mob, float64) bool {
	return b.zombieVillagerData == nil || b.cureTicks <= 0 && b.villagerXP == 0
}

// zombifyVillager is shared by zombie and frostbite attacks.
func zombifyVillager(tx *world.Tx, target world.Entity, r *vanilla.Random) {
	if target.H().Type().EncodeEntity() != "minecraft:villager" {
		return
	}
	difficulty := tx.LocalDifficulty(cube.PosFromVec3(target.Position())).Base
	if difficulty != world.DifficultyNormal && difficulty != world.DifficultyHard {
		return
	}
	if difficulty == world.DifficultyNormal && !r.NextBoolean() {
		return
	}
	villager, ok := target.(*Villager)
	if !ok {
		return
	}
	v := villager.behaviour()
	// Zombie.convertVillagerToZombieVillager finalizes the spawn of the
	// zombie villager as a conversion that is no baby of its own accord.
	opts := world.EntitySpawnOpts{Position: target.Position(), Rotation: target.Rotation(), SpawnReason: "conversion",
		SpawnGroup: &world.EntitySpawnGroup{Data: &zombieSpawnGroupData{canSpawnJockey: true}}}
	config := zombieConversion{baby: v.age < 0, villager: v}
	convertMob(tx, target, opts.New(zombieVillagerType, config), conversion{keepEquipment: true, preserveCanPickUpLoot: true})
}

type zombieConversion struct {
	baby     bool
	villager *villagerBehaviour
}

func (c zombieConversion) Apply(d *world.EntityData) {
	t := zombieType
	if c.villager != nil {
		t = zombieVillagerType
	}
	t.Apply(d)
	b := d.Data.(*zombieState)
	b.baby = c.baby
	if b.baby {
		b.speed *= 1.5
	}
	if c.villager != nil {
		b.rememberVillager(c.villager)
	}
}

func convertedZombie(opts world.EntitySpawnOpts, baby bool) *world.EntityHandle {
	return opts.New(zombieType, zombieConversion{baby: baby})
}

// tickDrowning ports the drowning ConversionTracker of Zombie: after 600
// ticks with its eyes under water a zombie shakes for 300 ticks and then
// becomes a drowned, or a husk a zombie, keeping its equipment. It reports
// whether the zombie converted.
func (b *zombieState) tickDrowning(e *Ent, tx *world.Tx) bool {
	if b.ai.NoAI || b.dead || !b.ai.started {
		return false
	}
	self := hostileSelf(e, b.kind)
	m := b.ai.Mob(e, self)
	if !eyeInWater(m) {
		b.conversionTime = -1
		if b.drownedConverting {
			b.drownedConverting = false
			e.updateState()
		}
		return false
	}
	if !b.drownedConverting {
		if b.conversionTime++; b.conversionTime >= 600 {
			b.drownedConversionTime, b.drownedConverting = 300, true
			e.updateState()
		}
		return false
	}
	if b.drownedConversionTime--; b.drownedConversionTime >= 0 {
		return false
	}
	opts := world.EntitySpawnOpts{Position: e.Position(), Rotation: e.Rotation(), SpawnReason: "conversion", SpawnFinalized: true}
	c := conversion{keepEquipment: true, preserveCanPickUpLoot: true}
	if b.kind == "minecraft:husk" {
		convertMob(tx, self, convertedZombie(opts, b.baby), c)
		tx.PlaySound(e.Position(), sound.Event{Name: "mob.husk.convert_to_zombie"})
		return true
	}
	convertMob(tx, self, opts.New(entityDrownedType, oceanConfig{kind: oceanDrowned, baby: b.baby}), c)
	tx.PlaySound(e.Position(), sound.Event{Name: "convert_to_drowned"})
	return true
}
