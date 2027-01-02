package end

import (
	"maps"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
	"github.com/go-gl/mathgl/mgl64"
)

func (g *End) applyEndCityStructures(chunkX, chunkZ int, region *endFeatureRegion, publish bool, result *world.GenerationResult) {
	cellX, cellZ := floorDiv(chunkX, 20), floorDiv(chunkZ, 20)
	chunkMinX, chunkMinZ := chunkX<<4, chunkZ<<4
	chunkMaxX, chunkMaxZ := chunkMinX+15, chunkMinZ+15
	var (
		random      vanilla.Random
		randomReady bool
	)

	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			startX, startZ := g.endCityStartChunk(cellX+dx, cellZ+dz)
			if int64(startX)*int64(startX)+int64(startZ)*int64(startZ) <= 4096 {
				continue
			}
			s, err := g.endCityStructure(startX, startZ)
			if err != nil {
				panic(err)
			}
			if s == nil || !s.bb.intersectsXZ(chunkMinX, chunkMinZ, chunkMaxX, chunkMaxZ) {
				continue
			}
			for _, p := range s.pieces {
				if p != nil && p.bb.intersectsXZ(chunkMinX, chunkMinZ, chunkMaxX, chunkMaxZ) {
					if !randomReady {
						random = g.endCityWorldgenRandom(chunkX, chunkZ).random
						randomReady = true
					}
					g.placeEndCityPiece(chunkX, chunkZ, region, p, &random, publish, result)
				}
			}
		}
	}
}

func (g *End) placeEndCityPiece(chunkX, chunkZ int, region *endFeatureRegion, p *endCityPiece, random *vanilla.Random, publish bool, result *world.GenerationResult) {
	blockRange := region.blockRange()
	origin := [3]int32{int32(p.pos.x), int32(p.pos.y), int32(p.pos.z)}
	seed := g.seed ^ int64(p.pos.x)*341873128712 ^ int64(p.pos.z)*132897987541
	blockPlacement, err := p.template.Template.PlaceBlocks(
		0,
		origin,
		p.rot.canonical(),
		structure.NoMirror,
		structure.Bounds{
			Min: [3]int32{int32(chunkX << 4), int32(blockRange.Min()), int32(chunkZ << 4)},
			Max: [3]int32{int32((chunkX << 4) + 15), int32(blockRange.Max()), int32((chunkZ << 4) + 15)},
		},
		seed,
	)
	if err != nil {
		panic(err)
	}
	registry := region.blockRegistry()
	positions := make([]cube.Pos, 0, len(blockPlacement.Blocks))
	access := endShapeAccess{
		endFeatureOrigin: endFeatureOrigin{region: region, chunkX: chunkX, chunkZ: chunkZ},
		result:           result, random: region.sourceShapeRandom(g.seed, chunkX, chunkZ),
	}
	hasStructureBlock := false
	for _, placed := range blockPlacement.Blocks {
		if placed.Pos[0]>>4 != int32(chunkX) || placed.Pos[2]>>4 != int32(chunkZ) {
			continue
		}
		if placed.State.Name == "minecraft:structure_block" {
			hasStructureBlock = true
			continue
		}
		if !p.overwrite && placed.State.Name == "minecraft:air" {
			continue
		}
		state, err := placed.ResolveNative(registry)
		if err != nil {
			panic(err)
		}
		if region.setLayers(int(placed.Pos[0]), int(placed.Pos[1]), int(placed.Pos[2]), state) {
			pos := cube.Pos{int(placed.Pos[0]), int(placed.Pos[1]), int(placed.Pos[2])}
			positions = append(positions, pos)
			if len(region.blockActors) != 0 {
				if actor, exists := region.blockActors[pos]; exists && actor.record.State.Name != placed.State.Name {
					delete(region.blockActors, pos)
					access.removeBlockEntity(pos)
				}
			}
			structure.SeedRandomizableContainerLoot(&placed, random)
			access.recordBlockActor(placed)
			access.markPostProcessing(pos, state.CanonicalID(registry))
		}
	}
	if len(positions) != 0 {
		world.UpdateTemplateShapes(access, positions, 2)
	}
	if hasStructureBlock {
		g.placeEndCityDataMarkers(chunkX, chunkZ, region, blockPlacement.Blocks, p, random, publish, result)
	}
}

func (g *End) placeEndCityDataMarkers(chunkX, chunkZ int, region *endFeatureRegion, blocks []structure.Block, p *endCityPiece, random *vanilla.Random, publish bool, result *world.GenerationResult) {
	blockRange := region.blockRange()
	registry := region.blockRegistry()
	for _, marker := range blocks {
		if marker.State.Name != "minecraft:structure_block" || marker.NBT == nil {
			continue
		}
		mode, _ := marker.NBT["mode"].(string)
		if !strings.EqualFold(mode, "DATA") {
			continue
		}
		metadata, _ := marker.NBT["metadata"].(string)
		switch {
		case strings.HasPrefix(metadata, "Chest"):
			chestPos := [3]int32{marker.Pos[0], marker.Pos[1] - 1, marker.Pos[2]}
			if !endCityPosInChunk(chestPos, chunkX, chunkZ, blockRange) {
				continue
			}
			pos := cube.Pos{int(chestPos[0]), int(chestPos[1]), int(chestPos[2])}
			actor, exists := region.blockActors[pos]
			if !exists || actor.record.State.Name != "minecraft:chest" && actor.record.State.Name != "minecraft:trapped_chest" {
				continue
			}
			nbt := make(map[string]any, len(actor.record.NBT)+2)
			maps.Copy(nbt, actor.record.NBT)
			nbt["LootTable"] = "minecraft:chests/end_city_treasure"
			nbt["LootTableSeed"] = random.NextLong()
			actor.record.NBT = nbt
			access := endShapeAccess{
				endFeatureOrigin: endFeatureOrigin{region: region, chunkX: chunkX, chunkZ: chunkZ},
				result:           result,
			}
			access.recordBlockActor(actor.record)
		case strings.HasPrefix(metadata, "Sentry"):
			if !endCityPosInChunk(marker.Pos, chunkX, chunkZ, blockRange) {
				continue
			}
			if !publish {
				continue
			}
			// LivingEntity's constructor draws an unseeded Entity.random yaw in
			// radians; sentries skip finalizeSpawn, so the value is retained.
			result.Entities = append(result.Entities, entity.NewShulker(world.EntitySpawnOpts{
				Position: mgl64.Vec3{float64(marker.Pos[0]) + 0.5, float64(marker.Pos[1]), float64(marker.Pos[2]) + 0.5},
				Rotation: cube.Rotation{float64(rand.Float32() * float32(2*math.Pi)), 0},
			}, entity.ShulkerBehaviourConfig{}))
		case strings.HasPrefix(metadata, "Elytra"):
			if !endCityPosInChunk(marker.Pos, chunkX, chunkZ, blockRange) {
				continue
			}
			outward := structure.TransformPosition([3]int32{0, 0, 1}, structure.NoMirror, p.rot.canonical())
			var facing cube.Face
			switch {
			case outward[0] > 0:
				facing = cube.FaceEast
			case outward[0] < 0:
				facing = cube.FaceWest
			case outward[2] > 0:
				facing = cube.FaceSouth
			default:
				facing = cube.FaceNorth
			}
			frame := block.ItemFrame{
				Facing:     facing.Opposite(),
				Item:       item.NewStack(item.Elytra{}, 1),
				DropChance: 1,
			}
			pos := cube.Pos{int(marker.Pos[0]), int(marker.Pos[1]), int(marker.Pos[2])}
			logicalState := region.nativeState(pos[0], pos[1], pos[2])
			rid := world.BlockRuntimeID(frame)
			if region.setLayers(pos[0], pos[1], pos[2], world.NativeState{Block: rid, Liquid: registry.AirRuntimeID()}) {
				if region.logicalStates == nil {
					region.logicalStates = make(map[cube.Pos]world.NativeState)
				}
				region.logicalStates[pos] = logicalState
			}
			if !publish {
				continue
			}
			data := frame.EncodeNBT()
			data["x"], data["y"], data["z"] = marker.Pos[0], marker.Pos[1], marker.Pos[2]
			result.BlockEntities = append(result.BlockEntities, chunk.BlockEntity{
				Pos:  cube.Pos{int(marker.Pos[0]), int(marker.Pos[1]), int(marker.Pos[2])},
				Data: data,
			})
		}
	}
}

func endCityPosInChunk(pos [3]int32, chunkX, chunkZ int, r cube.Range) bool {
	return pos[0]>>4 == int32(chunkX) && pos[2]>>4 == int32(chunkZ) &&
		pos[1] >= int32(r.Min()) && pos[1] <= int32(r.Max())
}
