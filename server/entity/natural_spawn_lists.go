package entity

import (
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
)

// spawningCategories are MobCategory's spawning categories, in its order.
var spawningCategories = [...]naturalSpawnCategory{spawnMonster, spawnCreature, spawnAmbient, spawnAxolotls, spawnUndergroundWaterCreature, spawnWaterCreature, spawnWaterAmbient}

// maxInstancesPerChunk is MobCategory.getMaxInstancesPerChunk.
func maxInstancesPerChunk(c naturalSpawnCategory) int {
	switch c {
	case spawnMonster:
		return 70
	case spawnCreature:
		return 10
	case spawnAmbient:
		return 15
	case spawnWaterAmbient:
		return 20
	case spawnMisc:
		return -1
	}
	return 5
}

// spawnCategoryName is the name biome spawn settings give a category.
func spawnCategoryName(c naturalSpawnCategory) string {
	return [...]string{"creature", "monster", "ambient", "water_creature", "water_ambient", "underground_water_creature", "axolotls", "misc"}[c]
}

// spawnTypeInfo caches immutable natural-spawn metadata for an EntityType.
type spawnTypeInfo struct {
	id       string
	category naturalSpawnCategory
	counts   bool
	hasCost  bool
}

func (s *spawnState) typeInfo(t world.EntityType) spawnTypeInfo {
	if s.typeCache != nil {
		if info, ok := s.typeCache[t]; ok {
			return info
		}
	}
	id := world.CanonicalEntityTypeID(t.EncodeEntity())
	category, counts := mobCategories[id]
	info := spawnTypeInfo{
		id:       id,
		category: category,
		counts:   counts,
		hasCost:  counts && world.HasSpawnCost(id),
	}
	if s.typeCache != nil {
		s.typeCache[t] = info
	}
	return info
}

// countsTowardsCaps reports whether the entities of a type are mobs of a
// spawning category, which may count towards its caps.
func countsTowardsCaps(t world.EntityType) bool {
	_, ok := mobCategories[world.CanonicalEntityTypeID(t.EncodeEntity())]
	return ok
}

// randomSpawnMobAt ports NaturalSpawner.getRandomSpawnMobAt.
func (s *spawnState) randomSpawnMobAt(c naturalSpawnCategory, pos cube.Pos, r *vanilla.Random) (*world.NaturalSpawnEntry, bool) {
	if c == spawnWaterAmbient && biomeHasTag(s.tx, pos, "reduced_water_ambient_spawns") && r.NextFloat() < .98 {
		return nil, false
	}
	rows := s.mobsAt(c, pos)
	total := 0
	for _, e := range rows {
		total += e.Weight
	}
	if total <= 0 {
		return nil, false
	}
	pick := int(r.NextInt(int32(total)))
	for i := range rows {
		if pick -= rows[i].Weight; pick < 0 {
			return &rows[i], true
		}
	}
	return nil, false
}

// fortressEnemies are NetherFortressStructure.FORTRESS_ENEMIES.
var fortressEnemies = []world.NaturalSpawnEntry{
	{ID: "minecraft:blaze", Category: "monster", Weight: 10, MinCount: 2, MaxCount: 3},
	{ID: "minecraft:zombified_piglin", Category: "monster", Weight: 5, MinCount: 4, MaxCount: 4},
	{ID: "minecraft:wither_skeleton", Category: "monster", Weight: 8, MinCount: 5, MaxCount: 5},
	{ID: "minecraft:skeleton", Category: "monster", Weight: 2, MinCount: 5, MaxCount: 5},
	{ID: "minecraft:magma_cube", Category: "monster", Weight: 3, MinCount: 4, MaxCount: 4},
}

// structureSpawnOverride is a StructureSpawnOverride.
type structureSpawnOverride struct {
	pieces bool
	spawns []world.NaturalSpawnEntry
}

// structureSpawnOverrides are the spawn_overrides of the structures that have
// them.
var structureSpawnOverrides = map[string]map[naturalSpawnCategory]structureSpawnOverride{
	"minecraft:ancient_city":   allCategoriesEmpty(false),
	"minecraft:trial_chambers": allCategoriesEmpty(true),
	"minecraft:fortress":       {spawnMonster: {pieces: true, spawns: fortressEnemies}},
	"minecraft:monument": {
		spawnAxolotls: {}, spawnUndergroundWaterCreature: {},
		spawnMonster: {spawns: []world.NaturalSpawnEntry{{ID: "minecraft:guardian", Category: "monster", Weight: 1, MinCount: 2, MaxCount: 4}}},
	},
	"minecraft:pillager_outpost": {spawnMonster: {spawns: []world.NaturalSpawnEntry{{ID: "minecraft:pillager", Category: "monster", Weight: 1, MinCount: 1, MaxCount: 1}}}},
	"minecraft:swamp_hut": {
		spawnCreature: {pieces: true, spawns: []world.NaturalSpawnEntry{{ID: "minecraft:cat", Category: "creature", Weight: 1, MinCount: 1, MaxCount: 1}}},
		spawnMonster:  {pieces: true, spawns: []world.NaturalSpawnEntry{{ID: "minecraft:witch", Category: "monster", Weight: 1, MinCount: 1, MaxCount: 1}}},
	},
}

func allCategoriesEmpty(pieces bool) map[naturalSpawnCategory]structureSpawnOverride {
	m := map[naturalSpawnCategory]structureSpawnOverride{}
	for _, c := range spawningCategories {
		m[c] = structureSpawnOverride{pieces: pieces}
	}
	return m
}

// mobsAt ports NaturalSpawner.mobsAt and ChunkGenerator.getMobsAt: the
// spawns of a fortress or another structure the position is in, or else of
// its biome.
func (s *spawnState) mobsAt(c naturalSpawnCategory, pos cube.Pos) []world.NaturalSpawnEntry {
	tx := s.tx
	areas := tx.World().SpawnStructures(world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)})
	if c == spawnMonster {
		if _, bricks := tx.Block(pos.Side(cube.FaceDown)).(block.NetherBricks); bricks {
			for _, a := range areas {
				if a.ID == "minecraft:fortress" && a.Contains(pos, false) {
					return fortressEnemies
				}
			}
		}
	}
	for _, a := range areas {
		override, ok := structureSpawnOverrides[a.ID][c]
		if ok && a.Contains(pos, override.pieces) {
			return override.spawns
		}
	}
	return biomeSpawnsOf(tx.Biome(pos)).spawns[c]
}

// biomeSpawns holds the natural spawns of a biome by category and its spawn
// costs by entity type.
type biomeSpawns struct {
	spawns [8][]world.NaturalSpawnEntry
	costs  map[string]world.NaturalSpawnCost
}

// biomeSpawnCache holds the biomeSpawns of the biomes by their IDs, as the
// spawns of a biome are asked of positions in every chunk every tick.
var biomeSpawnCache [512]atomic.Pointer[biomeSpawns]

// biomeSpawnsOf returns the natural spawns and spawn costs of the biome
// passed. The spawns returned must not be changed.
func biomeSpawnsOf(b world.Biome) *biomeSpawns {
	id := b.EncodeBiome()
	cached := id >= 0 && id < len(biomeSpawnCache)
	if cached {
		if spawns := biomeSpawnCache[id].Load(); spawns != nil {
			return spawns
		}
	}
	name := world.CanonicalBiomeName(b)
	spawns := &biomeSpawns{costs: world.BiomeSpawnCosts(name)}
	if rows, err := world.BiomeNaturalSpawns(name); err == nil {
		for c := range spawns.spawns {
			category := spawnCategoryName(naturalSpawnCategory(c))
			for _, e := range rows {
				if e.Category == category {
					spawns.spawns[c] = append(spawns.spawns[c], e)
				}
			}
		}
	}
	if cached {
		biomeSpawnCache[id].Store(spawns)
	}
	return spawns
}

// spawnPredicate is a spawn predicate of SpawnPlacements: what Java registers for an entity type with
// SpawnPlacements.register, mostly a static check* method of the entity's class.
type spawnPredicate uint8

const (
	// spawnOnBlock: the block below is in the tag of the rule (Axolotl.checkAxolotlSpawnRules).
	spawnOnBlock spawnPredicate = iota + 1
	// spawnSurfaceWater: WaterAnimal.checkSurfaceWaterAnimalSpawnRules, with the depth and ceiling of the rule.
	spawnSurfaceWater
	// spawnTropicalFish: TropicalFish.checkTropicalFishSpawnRules.
	spawnTropicalFish
	// spawnGlowSquid: GlowSquid.checkGlowSquidSpawnRules.
	spawnGlowSquid
	// spawnDrowned: Drowned.checkDrownedSpawnRules.
	spawnDrowned
	// spawnGuardian: Guardian.checkGuardianSpawnRules.
	spawnGuardian
	// spawnAnimal: Animal.checkAnimalSpawnRules, on the block tag of the rule.
	spawnAnimal
	// spawnBat: Bat.checkBatSpawnRules.
	spawnBat
	// spawnAsMob: Mob.checkMobSpawnRules.
	spawnAsMob
	// spawnMonsterUnderSky: Monster.checkMonsterSpawnRules where the sky is seen (Husk, Parched, CamelHusk).
	spawnMonsterUnderSky
	// spawnAwayFromPlayers: Mob.checkMobSpawnRules with no player within 5 blocks (Endermite, Silverfish).
	spawnAwayFromPlayers
	// spawnGhast: Ghast.checkGhastSpawnRules.
	spawnGhast
	// spawnNotPeaceful: MagmaCube.checkMagmaCubeSpawnRules.
	spawnNotPeaceful
	// spawnAlways: a predicate that always passes (SulfurCube).
	spawnAlways
	// spawnOcelot: Ocelot.checkOcelotSpawnRules.
	spawnOcelot
	// spawnNotOnWart: Hoglin.checkHoglinSpawnRules and Piglin.checkPiglinSpawnRules.
	spawnNotOnWart
	// spawnZombifiedPiglin: ZombifiedPiglin.checkZombifiedPiglinSpawnRules.
	spawnZombifiedPiglin
	// spawnPillager: PatrollingMonster.checkPatrollingMonsterSpawnRules.
	spawnPillager
	// spawnPolarBear: PolarBear.checkPolarBearSpawnRules.
	spawnPolarBear
	// spawnSlime: Slime.checkSlimeSpawnRules.
	spawnSlime
	// spawnStray: Stray.checkStraySpawnRules.
	spawnStray
	// spawnStrider: Strider.checkStriderSpawnRules.
	spawnStrider
	// spawnTurtle: Turtle.checkTurtleSpawnRules.
	spawnTurtle
)

// spawnRule is the spawn predicate of an entity type with its arguments.
type spawnRule struct {
	predicate spawnPredicate
	// tag is the block tag of spawnOnBlock and spawnAnimal.
	tag string
	// depth and ceiling are those of spawnSurfaceWater.
	depth, ceiling int
}

// spawnRules holds the spawn predicate of each entity type that registers one, by Java identifier. A monster
// without one checks Monster.checkMonsterSpawnRules, and any other type always passes.
var spawnRules = map[string]spawnRule{
	"minecraft:axolotl":          {predicate: spawnOnBlock, tag: "axolotls_spawnable_on"},
	"minecraft:cod":              {predicate: spawnSurfaceWater, depth: 13},
	"minecraft:pufferfish":       {predicate: spawnSurfaceWater, depth: 13},
	"minecraft:salmon":           {predicate: spawnSurfaceWater, depth: 13},
	"minecraft:dolphin":          {predicate: spawnSurfaceWater, depth: 13},
	"minecraft:squid":            {predicate: spawnSurfaceWater, depth: 13},
	"minecraft:tropical_fish":    {predicate: spawnTropicalFish},
	"minecraft:nautilus":         {predicate: spawnSurfaceWater, depth: 25, ceiling: 5},
	"minecraft:glow_squid":       {predicate: spawnGlowSquid},
	"minecraft:drowned":          {predicate: spawnDrowned},
	"minecraft:guardian":         {predicate: spawnGuardian},
	"minecraft:elder_guardian":   {predicate: spawnGuardian},
	"minecraft:armadillo":        {predicate: spawnAnimal, tag: "armadillo_spawnable_on"},
	"minecraft:bat":              {predicate: spawnBat},
	"minecraft:blaze":            {predicate: spawnAsMob},
	"minecraft:breeze":           {predicate: spawnAsMob},
	"minecraft:zoglin":           {predicate: spawnAsMob},
	"minecraft:camel":            {predicate: spawnAnimal, tag: "camels_spawnable_on"},
	"minecraft:camel_husk":       {predicate: spawnMonsterUnderSky},
	"minecraft:husk":             {predicate: spawnMonsterUnderSky},
	"minecraft:parched":          {predicate: spawnMonsterUnderSky},
	"minecraft:chicken":          {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:cow":              {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:donkey":           {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:happy_ghast":      {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:horse":            {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:llama":            {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:mule":             {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:pig":              {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:sheep":            {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:cat":              {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:panda":            {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:trader_llama":     {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:skeleton_horse":   {predicate: spawnAnimal, tag: "animals_spawnable_on"},
	"minecraft:endermite":        {predicate: spawnAwayFromPlayers},
	"minecraft:silverfish":       {predicate: spawnAwayFromPlayers},
	"minecraft:ender_dragon":     {predicate: spawnAsMob},
	"minecraft:iron_golem":       {predicate: spawnAsMob},
	"minecraft:snow_golem":       {predicate: spawnAsMob},
	"minecraft:villager":         {predicate: spawnAsMob},
	"minecraft:phantom":          {predicate: spawnAsMob},
	"minecraft:shulker":          {predicate: spawnAsMob},
	"minecraft:wandering_trader": {predicate: spawnAsMob},
	"minecraft:frog":             {predicate: spawnAnimal, tag: "frogs_spawnable_on"},
	"minecraft:ghast":            {predicate: spawnGhast},
	"minecraft:goat":             {predicate: spawnAnimal, tag: "goats_spawnable_on"},
	"minecraft:magma_cube":       {predicate: spawnNotPeaceful},
	"minecraft:sulfur_cube":      {predicate: spawnAlways},
	"minecraft:mooshroom":        {predicate: spawnAnimal, tag: "mooshrooms_spawnable_on"},
	"minecraft:ocelot":           {predicate: spawnOcelot},
	"minecraft:parrot":           {predicate: spawnAnimal, tag: "parrots_spawnable_on"},
	"minecraft:hoglin":           {predicate: spawnNotOnWart},
	"minecraft:piglin":           {predicate: spawnNotOnWart},
	"minecraft:zombified_piglin": {predicate: spawnZombifiedPiglin},
	"minecraft:pillager":         {predicate: spawnPillager},
	"minecraft:polar_bear":       {predicate: spawnPolarBear},
	"minecraft:rabbit":           {predicate: spawnAnimal, tag: "rabbits_spawnable_on"},
	"minecraft:slime":            {predicate: spawnSlime},
	"minecraft:stray":            {predicate: spawnStray},
	"minecraft:strider":          {predicate: spawnStrider},
	"minecraft:turtle":           {predicate: spawnTurtle},
	"minecraft:wolf":             {predicate: spawnAnimal, tag: "wolves_spawnable_on"},
	"minecraft:fox":              {predicate: spawnAnimal, tag: "foxes_spawnable_on"},
}
