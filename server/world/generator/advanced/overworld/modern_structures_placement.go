package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type modernStructureContext struct {
	seed           int64
	starts         []modernStructureStart
	structureSteps map[int][]modernStructureStepEntry
	beardifier     *structure.Beardifier
	pieceStates    *modernStructureStateStore
}

// PlaceStep emits the starts belonging to one Java decoration step in registry order.
func (c *modernStructureContext) PlaceStep(pos world.ChunkPos, bounds cube.Range, step int, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	if emit == nil {
		panic("overworld: nil structure placement emitter")
	}
	minX, minZ := int32(pos[0])*16, int32(pos[1])*16
	clip := structure.Bounds{
		Min: [3]int32{minX, int32(bounds[0]), minZ},
		Max: [3]int32{minX + 15, int32(bounds[1]), minZ + 15},
	}
	env.WorldSeed = c.seed
	env.SkipEntities = false
	env.SourceDimension = "minecraft:overworld"
	env.CatsSpawnAsBlackAt = c.catsSpawnAsBlackAt
	for _, entry := range c.structureSteps[step] {
		random := vanilla.NewWorldgenRandom(c.seed)
		decorationSeed := random.SetDecorationSeed(c.seed, minX, minZ)
		random.SetFeatureSeed(decorationSeed, entry.index, int32(step))
		env.Random = &random
		for _, start := range c.starts {
			if start.name != entry.name || start.step != step {
				continue
			}
			c.placeStart(start, clip, env, emit)
		}
	}
}

func (c *modernStructureContext) catsSpawnAsBlackAt(x, y, z int32) bool {
	for _, start := range c.starts {
		if start.name != "minecraft:swamp_hut" {
			continue
		}
		state := c.pieceStates.lookup(start.key)
		if state != nil {
			state.mu.Lock()
			if err := state.prepare(start); err != nil {
				state.mu.Unlock()
				panic(err)
			}
		}
		found := false
		for index, piece := range start.pieces {
			var flags *structure.StructurePieceState
			if state != nil {
				flags = &state.pieces[index]
			}
			box := mutableStructurePieceBounds(piece, flags)
			if x >= box.Min[0] && x <= box.Max[0] && y >= box.Min[1] && y <= box.Max[1] && z >= box.Min[2] && z <= box.Max[2] {
				found = true
				break
			}
		}
		if state != nil {
			state.mu.Unlock()
		}
		if found {
			return true
		}
	}
	return false
}

func (c *modernStructureContext) placeStart(start modernStructureStart, clip structure.Bounds, env structure.ProcessorEnvironment, emit func(structure.Placement)) {
	if len(start.pieces) == 0 {
		return
	}
	var state *modernStructureStartState
	if start.mutablePieces {
		if env.TransientStructureState {
			state = c.pieceStates.lookup(start.key)
		} else {
			state = c.pieceStates.forStart(start)
		}
		if state != nil {
			state.mu.Lock()
			defer state.mu.Unlock()
			if err := state.prepare(start); err != nil {
				panic(err)
			}
		}
	}
	var referenceFlags *structure.StructurePieceState
	if state != nil {
		referenceFlags = &state.pieces[0]
	}
	reference := mutableStructurePieceBounds(start.pieces[0], referenceFlags)
	env.StartPos = [3]int32{
		reference.Min[0] + (reference.Max[0]-reference.Min[0]+1)/2,
		reference.Min[1],
		reference.Min[2] + (reference.Max[2]-reference.Min[2]+1)/2,
	}
	var unusedState structure.StructurePieceState
	for index, piece := range start.pieces {
		unusedState = structure.StructurePieceState{}
		env.PieceState = &unusedState
		if state != nil {
			if env.TransientStructureState {
				unusedState = state.pieces[index]
			} else {
				env.PieceState = &state.pieces[index]
			}
		}
		box := mutableStructurePieceBounds(piece, env.PieceState)
		if box.Min[0] > clip.Max[0] || box.Max[0] < clip.Min[0] ||
			box.Min[1] > clip.Max[1] || box.Max[1] < clip.Min[1] ||
			box.Min[2] > clip.Max[2] || box.Max[2] < clip.Min[2] {
			continue
		}
		placement, err := piece.Place(clip, env)
		if err != nil {
			panic(err)
		}
		placement.StructurePieceWrites = structurePieceUsesSetBlock(piece)
		if _, template := piece.(modernJigsawPiece); template {
			placement.TemplateUpdateFlags, placement.TemplateKnownShape = 18, true
		} else if isTemplateStructurePiece(piece) {
			placement.TemplateUpdateFlags, placement.TemplateKnownShape = 2, false
		}
		emit(placement)
		if template, ok := piece.(interface {
			AfterTemplatePlacement(structure.Bounds, structure.ProcessorEnvironment, func(structure.Placement)) error
		}); ok {
			if err := template.AfterTemplatePlacement(clip, env, func(after structure.Placement) {
				after.StructurePieceWrites = true
				emit(after)
			}); err != nil {
				panic(err)
			}
		}
	}
	if pyramid, ok := start.pieces[0].(modernDesertPyramid); ok {
		after, err := pyramid.AfterPlace(clip, env, mutableStructurePieceBounds(pyramid, env.PieceState))
		if err != nil {
			panic(err)
		}
		after.StructurePieceWrites = true
		emit(after)
	}
}

func isTemplateStructurePiece(piece modernStructurePiece) bool {
	switch piece.(type) {
	case modernIglooPiece, modernMansionPiece, modernOceanRuinPiece, modernRuinedPortal, modernShipwreckPiece, *modernShipwreckPiece:
		return true
	default:
		return false
	}
}

func structurePieceUsesSetBlock(piece modernStructurePiece) bool {
	switch piece.(type) {
	case modernSwampHutPiece, modernJungleTemple, minePiece, modernOceanMonumentPiece, modernDesertPyramid, strongholdPiece, modernBuriedTreasurePiece:
		return true
	default:
		return false
	}
}

func (c *modernStructureContext) AdjustDensity(x, y, z int32) float32 {
	return c.beardifier.AdjustDensity(x, y, z)
}
